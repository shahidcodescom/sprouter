package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"sprouter/internal/config"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

func TestEndToEndAuthRateLimitOpenAIAndFailover(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var p1Down atomic.Bool
	p1Down.Store(true)

	// Upstream 1: OpenAI mock (initially returning 502 with raw JSON body, supports /v1/models)
	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-4o","owned_by":"openai"},{"id":"gpt-4o-mini","owned_by":"openai"}]}`))
			return
		}
		if p1Down.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"bad gateway from upstream 1","code":"upstream_502"}}`))
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"primary-stream-ok\"}}]}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"primary-ok"},"finish_reason":"stop"}]}`))
	}))
	defer up1.Close()

	// Upstream 2: Gemini mock (healthy, supports /v1beta/models, generateContent, and streamGenerateContent)
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-flash","displayName":"Gemini 2.5 Flash","supportedGenerationMethods":["generateContent"]},{"name":"models/embedding-001","supportedGenerationMethods":["embedContent"]}]}`))
			return
		}
		if strings.Contains(r.URL.Path, "streamGenerateContent") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"gemini-stream-\"}]},\"finishReason\":\"\"}]}\n\n")
			_, _ = fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]}\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"gemini-ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer up2.Close()

	cfg := config.Load()
	cfg.AuthRateLimitMax = 3
	cfg.AuthRateLimitWindowS = 60
	_, _ = database.UpdateSettings(db.RouterSettings{
		RoutingMode:            "priority",
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      10,
		RequestTimeoutSec:      15,
		StreamingEnabled:       true,
		AuthRateLimitMax:       3,
		AuthRateLimitWindowSec: 60,
	})

	reg := providers.NewRegistry(10 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	webFS := fstest.MapFS{"index.html": {Data: []byte("<html><body>ok</body></html>")}}

	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// 1. Signup
	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Alice","email":"alice@example.com","password":"Password123!"}`))
	if err != nil {
		t.Fatalf("signup err: %v", err)
	}
	if signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 signup, got %d", signupRes.StatusCode)
	}
	_ = signupRes.Body.Close()

	// 1b. Verify /api/dashboard returns empty JSON arrays [] (never null) on fresh DB
	dashRes, err := client.Get(ts.URL + "/api/dashboard")
	if err != nil {
		t.Fatalf("dashboard get err: %v", err)
	}
	dashBytes, _ := io.ReadAll(dashRes.Body)
	_ = dashRes.Body.Close()
	if dashRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 dashboard, got %d", dashRes.StatusCode)
	}
	var dashMap map[string]any
	if err := json.Unmarshal(dashBytes, &dashMap); err != nil {
		t.Fatalf("invalid dashboard JSON: %v", err)
	}
	for _, field := range []string{"routes", "providers", "alerts", "health_events"} {
		if _, ok := dashMap[field].([]any); !ok {
			t.Fatalf("expected %s to be a JSON array [], got %T (%v)", field, dashMap[field], dashMap[field])
		}
	}

	// 2. Test auth rate limit on login (limit is 3)
	for i := 0; i < 3; i++ {
		lr, _ := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"email":"alice@example.com","password":"wrong"}`))
		_ = lr.Body.Close()
		if lr.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d expected 401, got %d", i+1, lr.StatusCode)
		}
	}
	limitedRes, _ := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"email":"alice@example.com","password":"wrong"}`))
	_ = limitedRes.Body.Close()
	if limitedRes.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("4th login attempt expected 429 Too Many Requests, got %d", limitedRes.StatusCode)
	}

	// 3. Configure providers & routes via admin API
	createProv := func(name, ptype, url string) int64 {
		body, _ := json.Marshal(map[string]any{"name": name, "type": ptype, "base_url": url, "api_key": "secret", "enabled": true})
		r, err := client.Post(ts.URL+"/api/providers", "application/json", bytes.NewReader(body))
		if err != nil || r.StatusCode != http.StatusCreated {
			t.Fatalf("create provider failed: err=%v status=%v", err, r)
		}
		var out struct {
			Provider db.Provider `json:"provider"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Provider.ID
	}

	prov1 := createProv("OpenAI Mock", "openai", up1.URL+"/v1")
	prov2 := createProv("Gemini Mock", "gemini", up2.URL+"/v1beta")

	// 3b. Verify live model discovery from provider APIs
	mRes1, err := client.Get(fmt.Sprintf("%s/api/providers/%d/models", ts.URL, prov1))
	if err != nil || mRes1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for openai models, got err=%v res=%v", err, mRes1)
	}
	var mOut1 struct {
		Models []providers.ModelInfo `json:"models"`
	}
	_ = json.NewDecoder(mRes1.Body).Decode(&mOut1)
	_ = mRes1.Body.Close()
	if len(mOut1.Models) != 2 || mOut1.Models[0].ID != "gpt-4o" {
		t.Fatalf("unexpected openai discovered models: %+v", mOut1.Models)
	}

	mRes2, err := client.Get(fmt.Sprintf("%s/api/providers/%d/models", ts.URL, prov2))
	if err != nil || mRes2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for gemini models, got err=%v res=%v", err, mRes2)
	}
	var mOut2 struct {
		Models []providers.ModelInfo `json:"models"`
	}
	_ = json.NewDecoder(mRes2.Body).Decode(&mOut2)
	_ = mRes2.Body.Close()
	if len(mOut2.Models) != 1 || mOut2.Models[0].ID != "gemini-2.5-flash" {
		t.Fatalf("expected only generateContent gemini-2.5-flash, got: %+v", mOut2.Models)
	}

	createRoute := func(pid int64, model string, prio int) {
		body, _ := json.Marshal(map[string]any{"provider_id": pid, "model_name": model, "display_name": model, "priority": prio, "enabled": true})
		r, err := client.Post(ts.URL+"/api/routes", "application/json", bytes.NewReader(body))
		if err != nil || r.StatusCode != http.StatusCreated {
			t.Fatalf("create route failed: err=%v status=%v", err, r)
		}
		_ = r.Body.Close()
	}
	createRoute(prov1, "gpt-4o", 1)
	createRoute(prov2, "gemini-2.5-flash", 2)

	// 4. Generate Router API Key
	kr, err := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Test App"}`))
	if err != nil || kr.StatusCode != http.StatusCreated {
		t.Fatalf("create api key failed")
	}
	var keyOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&keyOut)
	_ = kr.Body.Close()
	if !strings.HasPrefix(keyOut.SecretKey, "sk-gr-") {
		t.Fatalf("unexpected api key prefix: %s", keyOut.SecretKey)
	}

	// 5. Call OpenAI-compatible /v1/chat/completions with streaming=true -> should fail over from OpenAI to Gemini!
	oaiReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	oaiReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	oaiReq.Header.Set("Content-Type", "application/json")
	oaiRes, err := http.DefaultClient.Do(oaiReq)
	if err != nil {
		t.Fatalf("v1 chat stream error: %v", err)
	}
	rawStream, _ := io.ReadAll(oaiRes.Body)
	_ = oaiRes.Body.Close()

	if oaiRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK from /v1/chat/completions stream, got %d: %s", oaiRes.StatusCode, string(rawStream))
	}
	if oaiRes.Header.Get("X-Router-Model") != "gemini-2.5-flash" {
		t.Fatalf("expected failover to gemini-2.5-flash, got %s", oaiRes.Header.Get("X-Router-Model"))
	}
	if !strings.Contains(string(rawStream), "gemini-stream-") || !strings.Contains(string(rawStream), "data: [DONE]") {
		t.Fatalf("unexpected SSE output: %s", string(rawStream))
	}

	// 6. Recover primary via background health worker and verify traffic returns to gpt-4o
	p1Down.Store(false)
	hw.ProbeAllFailed(context.Background())

	oaiReq2, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","stream":false,"messages":[{"role":"user","content":"hi"}]}`))
	oaiReq2.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	oaiReq2.Header.Set("Content-Type", "application/json")
	oaiRes2, err := http.DefaultClient.Do(oaiReq2)
	if err != nil {
		t.Fatalf("v1 chat sync error: %v", err)
	}
	_ = oaiRes2.Body.Close()
	if oaiRes2.Header.Get("X-Router-Model") != "gpt-4o" {
		t.Fatalf("expected recovered gpt-4o to regain priority, got %s", oaiRes2.Header.Get("X-Router-Model"))
	}

	// 7. Verify /api/playground/chat streams chunks incrementally BEFORE upstream finishes
	chunk2Gate := make(chan struct{})
	streamGateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = fmt.Fprint(w, "data: {\"id\":\"s1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"stream-test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello \"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-chunk2Gate
		_, _ = fmt.Fprint(w, "data: {\"id\":\"s1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"stream-test\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"world\"}}]}\n\n")
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer streamGateSrv.Close()

	pGate := createProv("Gate Stream", "openai", streamGateSrv.URL+"/v1")
	createRoute(pGate, "stream-test", 0)
	// Pin to the newly created stream-test route (id 3)
	pinBody := `{"mode":"pinned"}`
	pinRes, err := client.Post(ts.URL+"/api/routes/3/pin", "application/json", strings.NewReader(pinBody))
	if err != nil || pinRes.StatusCode != http.StatusOK {
		t.Fatalf("pin stream-test failed: err=%v res=%v", err, pinRes)
	}
	_ = pinRes.Body.Close()

	pgReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/playground/chat", strings.NewReader(`{"model":"router-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	pgReq.Header.Set("Content-Type", "application/json")
	pgRes, err := client.Do(pgReq)
	if err != nil {
		close(chunk2Gate)
		t.Fatalf("playground stream request failed: %v", err)
	}
	defer pgRes.Body.Close()

	buf := make([]byte, 4096)
	readCh := make(chan string, 1)
	go func() {
		n, _ := pgRes.Body.Read(buf)
		readCh <- string(buf[:n])
	}()

	select {
	case firstBytes := <-readCh:
		if !strings.Contains(firstBytes, "hello ") {
			close(chunk2Gate)
			t.Fatalf("expected incremental chunk 'hello ' before gate closed, got %q", firstBytes)
		}
	case <-time.After(2 * time.Second):
		close(chunk2Gate)
		t.Fatalf("timed out waiting for incremental flushed SSE chunk")
	}
	close(chunk2Gate)
	rest, _ := io.ReadAll(pgRes.Body)
	if !strings.Contains(string(rest), "world") || !strings.Contains(string(rest), "[DONE]") {
		t.Fatalf("expected remaining streamed chunks, got %q", string(rest))
	}

	// 8. Verify /api/playground/chat supports switching to a specific configured route_id directly
	pgDirectRes, err := client.Post(
		ts.URL+"/api/playground/chat",
		"application/json",
		strings.NewReader(`{"model":"gemini-2.5-flash","route_id":2,"stream":false,"messages":[{"role":"user","content":"hi"}]}`),
	)
	if err != nil {
		t.Fatalf("playground direct route request failed: %v", err)
	}
	_ = pgDirectRes.Body.Close()
	if pgDirectRes.StatusCode != http.StatusOK || pgDirectRes.Header.Get("X-Router-Model") != "gemini-2.5-flash" {
		t.Fatalf("expected direct route_id=2 to route to gemini-2.5-flash, got status=%d model=%s", pgDirectRes.StatusCode, pgDirectRes.Header.Get("X-Router-Model"))
	}

	// 9. If selected playground route fails, it should automatically fall back to the next healthy model instead of failing
	p1Down.Store(true)
	pgFallbackRes, err := client.Post(
		ts.URL+"/api/playground/chat",
		"application/json",
		strings.NewReader(`{"model":"gpt-4o","route_id":1,"stream":false,"messages":[{"role":"user","content":"hi"}]}`),
	)
	if err != nil {
		t.Fatalf("playground fallback request failed: %v", err)
	}
	_ = pgFallbackRes.Body.Close()
	if pgFallbackRes.StatusCode != http.StatusOK || pgFallbackRes.Header.Get("X-Router-Model") != "gemini-2.5-flash" {
		t.Fatalf("expected failing selected route_id=1 to fallback to gemini-2.5-flash, got status=%d model=%s", pgFallbackRes.StatusCode, pgFallbackRes.Header.Get("X-Router-Model"))
	}

	// 10. Verify ?stream=false query parameter overrides JSON stream=true to disable streaming
	qsNoStreamReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions?stream=false", strings.NewReader(`{"model":"router-auto","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	qsNoStreamReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	qsNoStreamReq.Header.Set("Content-Type", "application/json")
	qsNoStreamRes, err := http.DefaultClient.Do(qsNoStreamReq)
	if err != nil {
		t.Fatalf("v1 chat ?stream=false error: %v", err)
	}
	_ = qsNoStreamRes.Body.Close()
	if !strings.Contains(qsNoStreamRes.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("expected application/json when ?stream=false, got %s", qsNoStreamRes.Header.Get("Content-Type"))
	}
}

func TestCapabilityClassificationAndAPIAutoSelection(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var lastUpstreamBody atomic.Value
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lastUpstreamBody.Store(string(b))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"ok","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer upSrv.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	webFS := fstest.MapFS{"index.html": {Data: []byte("<html><body>ok</body></html>")}}
	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Bob","email":"bob@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	// Verify capability presets endpoint
	capRes, err := client.Get(ts.URL + "/api/capabilities")
	if err != nil || capRes.StatusCode != http.StatusOK {
		t.Fatalf("get capabilities failed: %v", err)
	}
	_ = capRes.Body.Close()

	provBody, _ := json.Marshal(map[string]any{"name": "OpenAI", "type": "openai", "base_url": upSrv.URL + "/v1", "api_key": "k", "enabled": true})
	pr, _ := client.Post(ts.URL+"/api/providers", "application/json", bytes.NewReader(provBody))
	var pOut struct {
		Provider db.Provider `json:"provider"`
	}
	_ = json.NewDecoder(pr.Body).Decode(&pOut)
	_ = pr.Body.Close()

	createRoute := func(model string, prio int, caps []string) db.Route {
		body, _ := json.Marshal(map[string]any{
			"provider_id":  pOut.Provider.ID,
			"model_name":   model,
			"display_name": model,
			"priority":     prio,
			"capabilities": caps,
			"enabled":      true,
		})
		r, err := client.Post(ts.URL+"/api/routes", "application/json", bytes.NewReader(body))
		if err != nil || r.StatusCode != http.StatusCreated {
			t.Fatalf("create route failed: err=%v res=%v", err, r)
		}
		var out struct {
			Route db.Route `json:"route"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Route
	}

	rText := createRoute("text-fast", 1, []string{"text"})
	rVision := createRoute("vision-pro", 2, []string{"text", "vision"})
	rDecision := createRoute("decision-tools", 3, []string{"text", "decision", "tools calling"})

	if len(rDecision.Capabilities) != 3 || rDecision.Capabilities[2] != "tool_calling" {
		t.Fatalf("expected normalized tool_calling capability, got %v", rDecision.Capabilities)
	}

	// Verify PUT /api/routes/{id} without capabilities preserves existing capabilities
	updBody, _ := json.Marshal(map[string]any{
		"provider_id":  pOut.Provider.ID,
		"model_name":   rText.ModelName,
		"display_name": "Text Fast Updated",
		"priority":     1,
		"enabled":      true,
	})
	updReq, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/routes/%d", ts.URL, rText.ID), bytes.NewReader(updBody))
	updReq.Header.Set("Content-Type", "application/json")
	updRes, err := client.Do(updReq)
	if err != nil || updRes.StatusCode != http.StatusOK {
		t.Fatalf("update route failed: %v", err)
	}
	var updOut struct {
		Route db.Route `json:"route"`
	}
	_ = json.NewDecoder(updRes.Body).Decode(&updOut)
	_ = updRes.Body.Close()
	if len(updOut.Route.Capabilities) != 1 || updOut.Route.Capabilities[0] != "text" {
		t.Fatalf("expected existing capabilities [text] to be preserved, got %v", updOut.Route.Capabilities)
	}
	_ = rVision

	kr, _ := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Caps Test"}`))
	var keyOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&keyOut)
	_ = kr.Body.Close()

	// Verify /v1/models?capability=vision filters models
	mReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models?capability=vision", nil)
	mReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	mRes, err := http.DefaultClient.Do(mReq)
	if err != nil || mRes.StatusCode != http.StatusOK {
		t.Fatalf("get models failed: %v", err)
	}
	var mList struct {
		Data []struct {
			ID           string   `json:"id"`
			Capabilities []string `json:"capabilities"`
		} `json:"data"`
	}
	_ = json.NewDecoder(mRes.Body).Decode(&mList)
	_ = mRes.Body.Close()
	if len(mList.Data) != 1 || mList.Data[0].ID != "vision-pro" {
		t.Fatalf("expected only vision-pro in /v1/models?capability=vision, got %+v", mList.Data)
	}

	// Verify capability parameter selects matching model AND is stripped from upstream request body
	chatReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","capability":"vision","messages":[{"role":"user","content":"look"}]}`))
	chatReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	chatReq.Header.Set("Content-Type", "application/json")
	chatRes, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatalf("chat request failed: %v", err)
	}
	_ = chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK || chatRes.Header.Get("X-Router-Model") != "vision-pro" {
		t.Fatalf("expected vision-pro, got status=%d model=%s", chatRes.StatusCode, chatRes.Header.Get("X-Router-Model"))
	}
	if chatRes.Header.Get("X-Router-Capabilities") != "vision" {
		t.Fatalf("expected X-Router-Capabilities=vision, got %q", chatRes.Header.Get("X-Router-Capabilities"))
	}
	sentBody, _ := lastUpstreamBody.Load().(string)
	if strings.Contains(sentBody, "capability") || strings.Contains(sentBody, "use_case") {
		t.Fatalf("router-only parameter leaked into upstream payload: %s", sentBody)
	}

	// Verify use_case parameter selects decision-tools
	decReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","use_case":"decision","messages":[{"role":"user","content":"choose"}]}`))
	decReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	decReq.Header.Set("Content-Type", "application/json")
	decRes, err := http.DefaultClient.Do(decReq)
	if err != nil {
		t.Fatalf("decision request failed: %v", err)
	}
	_ = decRes.Body.Close()
	if decRes.StatusCode != http.StatusOK || decRes.Header.Get("X-Router-Model") != "decision-tools" {
		t.Fatalf("expected decision-tools, got status=%d model=%s", decRes.StatusCode, decRes.Header.Get("X-Router-Model"))
	}

	// Verify unmatched capability returns 400 invalid_request_error
	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","capability":"audio","messages":[{"role":"user","content":"listen"}]}`))
	badReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	badReq.Header.Set("Content-Type", "application/json")
	badRes, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("unmatched capability request failed: %v", err)
	}
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 Bad Request for unmatched capability, got %d", badRes.StatusCode)
	}
}

func TestAutoRoutingSettingsAndSpeedCheckEndpoints(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(110 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"slow-model","choices":[{"index":0,"message":{"role":"assistant","content":"slow"},"finish_reason":"stop"}]}`))
	}))
	defer slowSrv.Close()

	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c2","object":"chat.completion","created":1,"model":"fast-model","choices":[{"index":0,"message":{"role":"assistant","content":"fast"},"finish_reason":"stop"}]}`))
	}))
	defer fastSrv.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hw.Start(ctx)
	defer hw.Stop()

	webFS := fstest.MapFS{"index.html": {Data: []byte("<html><body>ok</body></html>")}}
	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Speed","email":"speed@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	pSlow, _ := database.CreateProvider("SlowProv", "openai", slowSrv.URL+"/v1", "k1", nil, true)
	pFast, _ := database.CreateProvider("FastProv", "openai", fastSrv.URL+"/v1", "k2", nil, true)
	_, _ = database.CreateRoute(pSlow.ID, "slow-model", "Slow Model", 1, true)
	rFast, _ := database.CreateRoute(pFast.ID, "fast-model", "Fast Model", 2, true)

	kr, _ := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Speed Key"}`))
	var keyOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&keyOut)
	_ = kr.Body.Close()

	// Enable auto_routing_enabled via PUT /api/settings
	updBody, _ := json.Marshal(map[string]any{
		"routing_mode":              "priority",
		"auto_routing_enabled":      true,
		"speed_check_interval_sec":  10,
		"health_check_interval_sec": 30,
		"alert_threshold_sec":       60,
		"request_timeout_sec":       15,
		"log_retention_sec":         86400,
		"streaming_enabled":         true,
		"auth_rate_limit_max":       10,
		"auth_rate_limit_window_sec": 60,
	})
	updReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings", bytes.NewReader(updBody))
	updReq.Header.Set("Content-Type", "application/json")
	updRes, err := client.Do(updReq)
	if err != nil || updRes.StatusCode != http.StatusOK {
		t.Fatalf("update settings failed: err=%v res=%v", err, updRes)
	}
	_ = updRes.Body.Close()

	// Also verify POST /api/routes/speed-check works directly and returns ranked routes
	scRes, err := client.Post(ts.URL+"/api/routes/speed-check", "application/json", nil)
	if err != nil || scRes.StatusCode != http.StatusOK {
		t.Fatalf("speed check endpoint failed: err=%v res=%v", err, scRes)
	}
	var scOut struct {
		Checked int        `json:"checked"`
		Routes  []db.Route `json:"routes"`
	}
	_ = json.NewDecoder(scRes.Body).Decode(&scOut)
	_ = scRes.Body.Close()
	if scOut.Checked != 2 {
		t.Fatalf("expected 2 checked models, got %d", scOut.Checked)
	}
	for _, rt := range scOut.Routes {
		if rt.ID == rFast.ID && rt.SpeedRank != 1 {
			t.Fatalf("expected fast-model to have speed_rank=1, got %d", rt.SpeedRank)
		}
	}

	// Verify /v1/chat/completions routes to fast-model regardless of priority order (#2)
	chatReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","messages":[{"role":"user","content":"hi"}]}`))
	chatReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	chatReq.Header.Set("Content-Type", "application/json")
	chatRes, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatalf("chat completions error: %v", err)
	}
	_ = chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK || chatRes.Header.Get("X-Router-Model") != "fast-model" {
		t.Fatalf("expected X-Router-Model=fast-model, got status=%d model=%s", chatRes.StatusCode, chatRes.Header.Get("X-Router-Model"))
	}

	// Verify GET /api/speed-checks returns recorded history
	histRes, err := client.Get(ts.URL + "/api/speed-checks")
	if err != nil || histRes.StatusCode != http.StatusOK {
		t.Fatalf("get speed checks failed: err=%v res=%v", err, histRes)
	}
	var histOut struct {
		SpeedChecks []db.SpeedCheck `json:"speed_checks"`
	}
	_ = json.NewDecoder(histRes.Body).Decode(&histOut)
	_ = histRes.Body.Close()
	if len(histOut.SpeedChecks) < 2 {
		t.Fatalf("expected >=2 speed check history records, got %d", len(histOut.SpeedChecks))
	}
}

func TestLanguageAndMultilingualAPIRouting(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var lastUpstreamBody atomic.Value
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lastUpstreamBody.Store(string(b))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"ok","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer upSrv.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	webFS := fstest.MapFS{"index.html": {Data: []byte("<html><body>ok</body></html>")}}
	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Lang","email":"lang@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	// Verify /api/capabilities returns language and multilingual presets
	capRes, err := client.Get(ts.URL + "/api/capabilities")
	if err != nil || capRes.StatusCode != http.StatusOK {
		t.Fatalf("get capabilities failed: %v", err)
	}
	var capOut struct {
		Capabilities []db.CapabilityPreset `json:"capabilities"`
	}
	_ = json.NewDecoder(capRes.Body).Decode(&capOut)
	_ = capRes.Body.Close()
	var hasMulti, hasJapanese bool
	for _, c := range capOut.Capabilities {
		if c.ID == "multilingual" && c.Category == "language" {
			hasMulti = true
		}
		if c.ID == "japanese" && c.Category == "language" {
			hasJapanese = true
		}
	}
	if !hasMulti || !hasJapanese {
		t.Fatalf("expected multilingual and japanese language presets in /api/capabilities, got %+v", capOut.Capabilities)
	}

	provBody, _ := json.Marshal(map[string]any{"name": "OpenAI", "type": "openai", "base_url": upSrv.URL + "/v1", "api_key": "k", "enabled": true})
	pr, _ := client.Post(ts.URL+"/api/providers", "application/json", bytes.NewReader(provBody))
	var pOut struct {
		Provider db.Provider `json:"provider"`
	}
	_ = json.NewDecoder(pr.Body).Decode(&pOut)
	_ = pr.Body.Close()

	createRoute := func(model string, prio int, caps []string) db.Route {
		body, _ := json.Marshal(map[string]any{
			"provider_id":  pOut.Provider.ID,
			"model_name":   model,
			"display_name": model,
			"priority":     prio,
			"capabilities": caps,
			"enabled":      true,
		})
		r, err := client.Post(ts.URL+"/api/routes", "application/json", bytes.NewReader(body))
		if err != nil || r.StatusCode != http.StatusCreated {
			t.Fatalf("create route failed: err=%v res=%v", err, r)
		}
		var out struct {
			Route db.Route `json:"route"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Route
	}

	_ = createRoute("english-only", 1, []string{"text", "en-US"})
	_ = createRoute("japanese-fast", 2, []string{"text", "ja"})
	_ = createRoute("omni-multi", 3, []string{"text", "vision", "multi-lingual"})

	kr, _ := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Lang Test"}`))
	var keyOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&keyOut)
	_ = kr.Body.Close()

	// 1. /v1/models?language=ja returns japanese-fast AND omni-multi (multilingual), excludes english-only
	mReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models?language=ja", nil)
	mReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	mRes, err := http.DefaultClient.Do(mReq)
	if err != nil || mRes.StatusCode != http.StatusOK {
		t.Fatalf("get models failed: %v", err)
	}
	var mList struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(mRes.Body).Decode(&mList)
	_ = mRes.Body.Close()
	if len(mList.Data) != 2 || mList.Data[0].ID != "japanese-fast" || mList.Data[1].ID != "omni-multi" {
		t.Fatalf("expected [japanese-fast, omni-multi], got %+v", mList.Data)
	}

	// 2. /v1/models?language=multilingual returns only omni-multi
	mmReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models?language=multilingual", nil)
	mmReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	mmRes, err := http.DefaultClient.Do(mmReq)
	if err != nil || mmRes.StatusCode != http.StatusOK {
		t.Fatalf("get multilingual models failed: %v", err)
	}
	var mmList struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(mmRes.Body).Decode(&mmList)
	_ = mmRes.Body.Close()
	if len(mmList.Data) != 1 || mmList.Data[0].ID != "omni-multi" {
		t.Fatalf("expected only omni-multi, got %+v", mmList.Data)
	}

	// 3. POST /v1/chat/completions with capability=vision & language=ja routes to omni-multi and strips router params
	chatReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","capability":"vision","language":"ja","messages":[{"role":"user","content":"見て"}]}`))
	chatReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	chatReq.Header.Set("Content-Type", "application/json")
	chatRes, err := http.DefaultClient.Do(chatReq)
	if err != nil {
		t.Fatalf("chat request failed: %v", err)
	}
	_ = chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK || chatRes.Header.Get("X-Router-Model") != "omni-multi" {
		t.Fatalf("expected omni-multi, got status=%d model=%s", chatRes.StatusCode, chatRes.Header.Get("X-Router-Model"))
	}
	if chatRes.Header.Get("X-Router-Languages") != "japanese" {
		t.Fatalf("expected X-Router-Languages=japanese, got %q", chatRes.Header.Get("X-Router-Languages"))
	}
	if chatRes.Header.Get("X-Router-Capabilities") != "vision,japanese" {
		t.Fatalf("expected X-Router-Capabilities=vision,japanese, got %q", chatRes.Header.Get("X-Router-Capabilities"))
	}
	sentBody, _ := lastUpstreamBody.Load().(string)
	if strings.Contains(sentBody, "language") || strings.Contains(sentBody, "capability") {
		t.Fatalf("router-only parameters leaked into upstream payload: %s", sentBody)
	}

	// 4. POST /v1/chat/completions with language=auto detects Spanish prompt and routes to omni-multi
	autoReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","language":"auto","messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"Hola, ¿cómo estás? Necesito ayuda."}]}`))
	autoReq.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
	autoReq.Header.Set("Content-Type", "application/json")
	autoRes, err := http.DefaultClient.Do(autoReq)
	if err != nil {
		t.Fatalf("auto language request failed: %v", err)
	}
	_ = autoRes.Body.Close()
	if autoRes.StatusCode != http.StatusOK || autoRes.Header.Get("X-Router-Model") != "omni-multi" {
		t.Fatalf("expected omni-multi for auto spanish, got status=%d model=%s", autoRes.StatusCode, autoRes.Header.Get("X-Router-Model"))
	}
	if autoRes.Header.Get("X-Router-Languages") != "spanish" {
		t.Fatalf("expected X-Router-Languages=spanish, got %q", autoRes.Header.Get("X-Router-Languages"))
	}
}

func TestMultimodalImageAudioPDFVideoAPIRouting(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var geminiCalls, openaiCalls atomic.Int32
	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiCalls.Add(1)
		b, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(b, &payload)
		contents, _ := payload["contents"].([]any)
		if len(contents) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"gemini-mm-ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer geminiSrv.Close()

	openaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openaiCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"openai-mm-ok"},"finish_reason":"stop"}]}`))
	}))
	defer openaiSrv.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	webFS := fstest.MapFS{"index.html": {Data: []byte("<html><body>ok</body></html>")}}
	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"MM","email":"mm@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	pOpenAI, _ := database.CreateProvider("OpenAI", "openai", openaiSrv.URL+"/v1", "k1", nil, true)
	pGemini, _ := database.CreateProvider("Gemini", "gemini", geminiSrv.URL+"/v1beta", "k2", nil, true)

	_, _ = database.CreateRouteWithCapabilities(pOpenAI.ID, "gpt-4o-vision", "GPT Vision", 1, true, 0, []string{"text", "vision"})
	_, _ = database.CreateRouteWithCapabilities(pGemini.ID, "gemini-2.5-flash", "Gemini All Media", 2, true, 0, []string{"text", "vision", "audio", "pdf", "video"})

	kr, _ := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"MM Key"}`))
	var keyOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&keyOut)
	_ = kr.Body.Close()

	sendAuto := func(name, contentJSON, wantModel, wantCaps string) {
		t.Helper()
		body := fmt.Sprintf(`{"model":"router-auto","capability":"auto","messages":[{"role":"user","content":%s}]}`, contentJSON)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+keyOut.SecretKey)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s request failed: %v", name, err)
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%s expected 200, got %d: %s", name, res.StatusCode, string(b))
		}
		if res.Header.Get("X-Router-Model") != wantModel {
			t.Fatalf("%s expected model %s, got %s", name, wantModel, res.Header.Get("X-Router-Model"))
		}
		if res.Header.Get("X-Router-Capabilities") != wantCaps {
			t.Fatalf("%s expected capabilities %s, got %s", name, wantCaps, res.Header.Get("X-Router-Capabilities"))
		}
	}

	sendAuto("image", `[{"type":"text","text":"see"},{"type":"image_url","image_url":{"url":"data:image/png;base64,SU1H"}}]`, "gpt-4o-vision", "vision")
	sendAuto("audio", `[{"type":"input_audio","input_audio":{"data":"QVVE","format":"mp3"}}]`, "gemini-2.5-flash", "audio")
	sendAuto("pdf", `[{"type":"file","file":{"filename":"report.pdf","file_data":"data:application/pdf;base64,UERG"}}]`, "gemini-2.5-flash", "pdf")
	sendAuto("video", `[{"type":"video_url","video_url":{"url":"data:video/mp4;base64,VklE"}}]`, "gemini-2.5-flash", "video")

	if openaiCalls.Load() != 1 || geminiCalls.Load() != 3 {
		t.Fatalf("expected openai=1 gemini=3 calls, got openai=%d gemini=%d", openaiCalls.Load(), geminiCalls.Load())
	}
}

func TestRuntimeConfigDashboardAndCORSEnv(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	cfg := config.Load()
	cfg.Port = "9095"
	cfg.Host = "127.0.0.1"
	cfg.SiteBaseURL = "https://router.example.com"
	cfg.CORSAllowedOrigins = []string{"https://console.example.com"}

	reg := providers.NewRegistry(5 * time.Second)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Verify CORS preflight on /api/ for configured origin
	preReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/dashboard", nil)
	preReq.Header.Set("Origin", "https://console.example.com")
	preRes, err := http.DefaultClient.Do(preReq)
	if err != nil {
		t.Fatalf("cors preflight failed: %v", err)
	}
	_ = preRes.Body.Close()
	if preRes.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 preflight, got %d", preRes.StatusCode)
	}
	if preRes.Header.Get("Access-Control-Allow-Origin") != "https://console.example.com" {
		t.Fatalf("expected Access-Control-Allow-Origin header, got %q", preRes.Header.Get("Access-Control-Allow-Origin"))
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	signupRes, err := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Env","email":"env@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	dashRes, err := client.Get(ts.URL + "/api/dashboard")
	if err != nil {
		t.Fatalf("dashboard failed: %v", err)
	}
	defer dashRes.Body.Close()
	var dash struct {
		RuntimeConfig struct {
			Host             string `json:"host"`
			Port             string `json:"port"`
			SiteBaseURL      string `json:"site_base_url"`
			EffectiveBaseURL string `json:"effective_base_url"`
		} `json:"runtime_config"`
	}
	if err := json.NewDecoder(dashRes.Body).Decode(&dash); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if dash.RuntimeConfig.Port != "9095" || dash.RuntimeConfig.Host != "127.0.0.1" {
		t.Fatalf("unexpected host/port in runtime_config: %+v", dash.RuntimeConfig)
	}
	if dash.RuntimeConfig.SiteBaseURL != "https://router.example.com" || dash.RuntimeConfig.EffectiveBaseURL != "https://router.example.com" {
		t.Fatalf("unexpected site_base_url in runtime_config: %+v", dash.RuntimeConfig)
	}
}

func TestKeyRateLimitsBudgetsAndCostAnalytics(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o-mini\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":1000,\"completion_tokens\":500,\"total_tokens\":1500}}\n\ndata: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-1",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": "ok"}, "finish_reason": "stop"},
			},
			"usage": map[string]any{
				"prompt_tokens":     1000,
				"completion_tokens": 500,
				"total_tokens":      1500,
			},
		})
	}))
	defer upstream.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	adminClient := &http.Client{Jar: jar}
	signupRes, err := adminClient.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"budget@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	// Create provider and priced route ($10/1M in, $20/1M out -> 1000 in + 500 out = $0.02 per call)
	p, err := database.CreateProvider("MockOpenAI", "openai", upstream.URL+"/v1", "k", nil, true)
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	if _, err := database.CreateRouteWithPricing(p.ID, "gpt-4o-mini", "Priced", 1, true, 0, []string{"text"}, 10.0, 20.0); err != nil {
		t.Fatalf("create route: %v", err)
	}

	// Create API key via admin API with RPM=2, TPM=2000, Budget=$0.03 (monthly)
	keyRes, err := adminClient.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Team Key","rpm_limit":2,"tpm_limit":2000,"budget_limit_usd":0.03,"budget_period":"monthly"}`))
	if err != nil || keyRes.StatusCode != http.StatusCreated {
		t.Fatalf("create key failed: err=%v res=%v", err, keyRes)
	}
	var createdKey struct {
		Key       db.APIKey `json:"key"`
		SecretKey string    `json:"secret_key"`
	}
	_ = json.NewDecoder(keyRes.Body).Decode(&createdKey)
	_ = keyRes.Body.Close()

	callChat := func(stream bool) *http.Response {
		payload := fmt.Sprintf(`{"model":"router-auto","stream":%v,"messages":[{"role":"user","content":"hello"}]}`, stream)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+createdKey.SecretKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("chat request failed: %v", err)
		}
		return resp
	}

	// Call 1 (non-streaming): succeeds, costs $0.02
	r1 := callChat(false)
	_ = r1.Body.Close()
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on call 1, got %d", r1.StatusCode)
	}
	if r1.Header.Get("X-Router-Cost-USD") != "0.020000" {
		t.Fatalf("expected X-Router-Cost-USD=0.020000, got %q", r1.Header.Get("X-Router-Cost-USD"))
	}

	// Call 2 (streaming): succeeds, costs another $0.02 (total $0.04 > $0.03 budget)
	r2 := callChat(true)
	_, _ = io.ReadAll(r2.Body)
	_ = r2.Body.Close()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on call 2, got %d", r2.StatusCode)
	}

	// Call 3: should fail with 429 budget_exceeded (checked before RPM/TPM)
	r3 := callChat(false)
	body3, _ := io.ReadAll(r3.Body)
	_ = r3.Body.Close()
	if r3.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body3), "budget_exceeded") {
		t.Fatalf("expected 429 budget_exceeded on call 3, got %d body=%s", r3.StatusCode, string(body3))
	}

	// Update key via PUT /api/keys/{id}: raise budget to $10, reset spend, test RPM=2 limit
	updReq, _ := http.NewRequest(http.MethodPut, fmt.Sprintf("%s/api/keys/%d", ts.URL, createdKey.Key.ID),
		strings.NewReader(`{"budget_limit_usd":10.0,"rpm_limit":2,"tpm_limit":100000,"reset_spend":true}`))
	updReq.Header.Set("Content-Type", "application/json")
	updRes, err := adminClient.Do(updReq)
	if err != nil || updRes.StatusCode != http.StatusOK {
		t.Fatalf("update key failed: err=%v res=%v", err, updRes)
	}
	_ = updRes.Body.Close()

	// Remember calls 1 and 2 already consumed the 2 RPM slots for this minute! So next call triggers rate_limit_exceeded.
	r4 := callChat(false)
	body4, _ := io.ReadAll(r4.Body)
	_ = r4.Body.Close()
	if r4.StatusCode != http.StatusTooManyRequests || !strings.Contains(string(body4), "rate_limit_exceeded") {
		t.Fatalf("expected 429 rate_limit_exceeded on call 4, got %d body=%s", r4.StatusCode, string(body4))
	}

	// Verify /api/costs returns accumulated spend ($0.04)
	costRes, err := adminClient.Get(ts.URL + "/api/costs?days=7")
	if err != nil || costRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/costs failed: err=%v res=%v", err, costRes)
	}
	var costResp struct {
		Summary db.CostSummary `json:"summary"`
	}
	_ = json.NewDecoder(costRes.Body).Decode(&costResp)
	_ = costRes.Body.Close()
	if costResp.Summary.TotalCostUSD < 0.039 || costResp.Summary.TotalCostUSD > 0.041 {
		t.Fatalf("expected total cost ~$0.04, got %+v", costResp.Summary)
	}
}

func TestRoutingProfilesAndStrictModelDispatchAPI(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	makeSrv := func(reply string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"c","object":"chat.completion","created":1,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply, reply)
		}))
	}
	srvA := makeSrv("model-a")
	defer srvA.Close()
	srvB := makeSrv("model-b")
	defer srvB.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	signupRes, err := admin.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"prof@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	pA, _ := database.CreateProvider("ProvA", "openai", srvA.URL+"/v1", "k", nil, true)
	pB, _ := database.CreateProvider("ProvB", "openai", srvB.URL+"/v1", "k", nil, true)
	_, _ = database.CreateRoute(pA.ID, "alpha-1", "Alpha", 1, true)
	rB, _ := database.CreateRoute(pB.ID, "beta-2", "Beta", 2, true)

	// Create custom profile via POST /api/profiles targeting beta-2
	profRes, err := admin.Post(ts.URL+"/api/profiles", "application/json",
		strings.NewReader(fmt.Sprintf(`{"name":"fast-beta","description":"Beta profile","strategy":"priority","route_ids":[%d],"strict":true,"enabled":true}`, rB.ID)))
	if err != nil || profRes.StatusCode != http.StatusCreated {
		t.Fatalf("create profile failed: err=%v res=%v", err, profRes)
	}
	_ = profRes.Body.Close()

	// Create API key
	kRes, _ := admin.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Prof Key"}`))
	var keyBody struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kRes.Body).Decode(&keyBody)
	_ = kRes.Body.Close()

	// Verify /v1/models lists router-auto, router-fastest, router-cheapest, and fast-beta
	mReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/models", nil)
	mReq.Header.Set("Authorization", "Bearer "+keyBody.SecretKey)
	mRes, err := http.DefaultClient.Do(mReq)
	if err != nil || mRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/models failed: err=%v res=%v", err, mRes)
	}
	var mList struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	_ = json.NewDecoder(mRes.Body).Decode(&mList)
	_ = mRes.Body.Close()
	ids := map[string]bool{}
	for _, d := range mList.Data {
		ids[d.ID] = true
	}
	for _, want := range []string{"router-auto", "router-fastest", "router-cheapest", "fast-beta", "alpha-1", "beta-2"} {
		if !ids[want] {
			t.Fatalf("expected %q in /v1/models, got %+v", want, mList.Data)
		}
	}

	// Calling model: "fast-beta" routes to ProvB / beta-2
	cReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"fast-beta","messages":[{"role":"user","content":"hi"}]}`))
	cReq.Header.Set("Authorization", "Bearer "+keyBody.SecretKey)
	cReq.Header.Set("Content-Type", "application/json")
	cRes, err := http.DefaultClient.Do(cReq)
	if err != nil || cRes.StatusCode != http.StatusOK {
		t.Fatalf("chat with profile failed: err=%v res=%v", err, cRes)
	}
	_ = cRes.Body.Close()
	if cRes.Header.Get("X-Router-Model") != "beta-2" {
		t.Fatalf("expected X-Router-Model=beta-2, got %q", cRes.Header.Get("X-Router-Model"))
	}

	// Enable strict_model_routing and call unknown model -> 400 model_not_found
	s, _ := database.GetSettings()
	s.StrictModelRouting = true
	_, _ = database.UpdateSettings(*s)

	badReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"unknown-gpt","messages":[{"role":"user","content":"hi"}]}`))
	badReq.Header.Set("Authorization", "Bearer "+keyBody.SecretKey)
	badReq.Header.Set("Content-Type", "application/json")
	badRes, err := http.DefaultClient.Do(badReq)
	if err != nil {
		t.Fatalf("strict chat failed: %v", err)
	}
	badBody, _ := io.ReadAll(badRes.Body)
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest || !strings.Contains(string(badBody), "model_not_found") {
		t.Fatalf("expected 400 model_not_found, got %d body=%s", badRes.StatusCode, string(badBody))
	}
}

func TestHTTPClientErrorPassthroughAndCooldownAPI(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var status atomic.Int32
	status.Store(http.StatusBadRequest)
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := int(status.Load())
		if code == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "20")
		}
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream rejected payload"}}`))
	}))
	defer srv1.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	signupRes, err := admin.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"err@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	p1, _ := database.CreateProvider("P1", "openai", srv1.URL+"/v1", "k", nil, true)
	r1, _ := database.CreateRoute(p1.ID, "m1", "M1", 1, true)

	kRes, err := admin.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Err Key"}`))
	if err != nil {
		t.Fatalf("create key failed: %v", err)
	}
	var keyBody struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kRes.Body).Decode(&keyBody)
	_ = kRes.Body.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(`{"model":"router-auto","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer "+keyBody.SecretKey)
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chat request failed: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "upstream_client_error") {
		t.Fatalf("expected 400 upstream_client_error, got %d body=%s", res.StatusCode, string(body))
	}

	rtMeta, _ := database.GetRouteMetadata(r1.ID, 60)
	if rtMeta.Status != "healthy" {
		t.Fatalf("expected route to remain healthy after 400 client error, got %s", rtMeta.Status)
	}
}

func TestPrometheusMetricsAndTestWebhookEndpoint(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var hookHits atomic.Int32
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hookHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	signupRes, err := admin.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"metrics@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	p, _ := database.CreateProvider("OpenAI", "openai", "https://api.openai.com/v1", "k", nil, true)
	_, _ = database.CreateRoute(p.ID, "gpt-4o", "GPT-4o", 1, true)

	// POST /api/settings/test-webhook
	testRes, err := admin.Post(ts.URL+"/api/settings/test-webhook", "application/json",
		strings.NewReader(fmt.Sprintf(`{"webhook_url":%q}`, hookSrv.URL)))
	if err != nil || testRes.StatusCode != http.StatusOK {
		t.Fatalf("test-webhook failed: err=%v res=%v", err, testRes)
	}
	_ = testRes.Body.Close()
	if hookHits.Load() != 1 {
		t.Fatalf("expected 1 webhook delivery, got %d", hookHits.Load())
	}

	// GET /metrics
	mRes, err := http.Get(ts.URL + "/metrics")
	if err != nil || mRes.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics failed: err=%v res=%v", err, mRes)
	}
	mBody, _ := io.ReadAll(mRes.Body)
	_ = mRes.Body.Close()
	text := string(mBody)
	for _, metric := range []string{
		"sprouter_requests_total",
		"sprouter_failovers_total",
		"sprouter_cost_usd_total",
		"sprouter_routes_pool",
		`sprouter_route_up{route_id="1",provider="OpenAI",model="gpt-4o"} 1`,
		"sprouter_cache_hits_total",
	} {
		if !strings.Contains(text, metric) {
			t.Fatalf("expected metric %q in /metrics output:\n%s", metric, text)
		}
	}
}

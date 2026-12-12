package server

import (
	"bytes"
	"encoding/json"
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

func TestProviderModelsCacheAndLLMResponseCache(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var modelsHits atomic.Int32
	var chatHits atomic.Int32

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/models") {
			modelsHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-4o","owned_by":"openai"}]}`))
			return
		}
		chatHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-cached","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"cached-reply"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`))
	}))
	defer up.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(10 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	webFS := fstest.MapFS{
		"index.html":        {Data: []byte("<html>ok</html>")},
		"assets/app-123.js": {Data: []byte("console.log(1)")},
	}

	srv := New(cfg, database, eng, hw, reg, webFS)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Verify Vite hashed assets get immutable Cache-Control header
	assetRes, err := http.Get(ts.URL + "/assets/app-123.js")
	if err != nil {
		t.Fatalf("get asset: %v", err)
	}
	_ = assetRes.Body.Close()
	if cc := assetRes.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("expected immutable Cache-Control on /assets/*, got %q", cc)
	}

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// Signup & create provider, route, and API key
	sr, _ := client.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"admin@example.com","password":"Password123!"}`))
	_ = sr.Body.Close()

	provBody, _ := json.Marshal(map[string]any{"name": "OpenAI", "type": "openai", "base_url": up.URL + "/v1", "api_key": "sk-test", "enabled": true})
	pr, _ := client.Post(ts.URL+"/api/providers", "application/json", bytes.NewReader(provBody))
	var pOut struct {
		Provider db.Provider `json:"provider"`
	}
	_ = json.NewDecoder(pr.Body).Decode(&pOut)
	_ = pr.Body.Close()

	rtBody, _ := json.Marshal(map[string]any{"provider_id": pOut.Provider.ID, "model_name": "gpt-4o", "priority": 1, "enabled": true})
	rr, _ := client.Post(ts.URL+"/api/routes", "application/json", bytes.NewReader(rtBody))
	_ = rr.Body.Close()

	kr, _ := client.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"test"}`))
	var kOut struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kr.Body).Decode(&kOut)
	_ = kr.Body.Close()

	// 1. Provider models cache: first request MISS, second HIT, ?refresh=1 MISS
	m1, _ := client.Get(ts.URL + "/api/providers/1/models")
	_ = m1.Body.Close()
	if m1.Header.Get("X-Router-Cache") != "MISS" || modelsHits.Load() != 1 {
		t.Fatalf("expected first models call MISS with 1 hit, got header=%q hits=%d", m1.Header.Get("X-Router-Cache"), modelsHits.Load())
	}
	m2, _ := client.Get(ts.URL + "/api/providers/1/models")
	_ = m2.Body.Close()
	if m2.Header.Get("X-Router-Cache") != "HIT" || modelsHits.Load() != 1 {
		t.Fatalf("expected second models call HIT with 1 upstream hit, got header=%q hits=%d", m2.Header.Get("X-Router-Cache"), modelsHits.Load())
	}
	m3, _ := client.Get(ts.URL + "/api/providers/1/models?refresh=1")
	_ = m3.Body.Close()
	if m3.Header.Get("X-Router-Cache") != "MISS" || modelsHits.Load() != 2 {
		t.Fatalf("expected refresh=1 models call MISS with 2 upstream hits, got header=%q hits=%d", m3.Header.Get("X-Router-Cache"), modelsHits.Load())
	}

	// 2. Opt-in LLM response cache via X-Router-Cache: true
	doChat := func(cacheHeader, body string) (*http.Response, string) {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/chat/completions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+kOut.SecretKey)
		req.Header.Set("Content-Type", "application/json")
		if cacheHeader != "" {
			req.Header.Set("X-Router-Cache", cacheHeader)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("chat request failed: %v", err)
		}
		defer res.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(res.Body)
		return res, buf.String()
	}

	payload := `{"model":"router-auto","messages":[{"role":"user","content":"What is 2+2?"}]}`
	r1, body1 := doChat("true", payload)
	if r1.StatusCode != http.StatusOK || r1.Header.Get("X-Router-Cache") != "MISS" || chatHits.Load() != 1 {
		t.Fatalf("expected opt-in MISS, status=%d cache=%q hits=%d", r1.StatusCode, r1.Header.Get("X-Router-Cache"), chatHits.Load())
	}
	r2, body2 := doChat("true", payload)
	if r2.StatusCode != http.StatusOK || r2.Header.Get("X-Router-Cache") != "HIT" || r2.Header.Get("X-Router-Attempts") != "0" || chatHits.Load() != 1 {
		t.Fatalf("expected opt-in HIT with 0 upstream attempts, status=%d cache=%q attempts=%q hits=%d", r2.StatusCode, r2.Header.Get("X-Router-Cache"), r2.Header.Get("X-Router-Attempts"), chatHits.Load())
	}
	if body1 != body2 {
		t.Fatalf("expected identical cached JSON body, got %q vs %q", body1, body2)
	}

	// 3. Bypass header forces live upstream call
	r3, _ := doChat("bypass", payload)
	if r3.Header.Get("X-Router-Cache") != "" || chatHits.Load() != 2 {
		t.Fatalf("expected bypass to hit upstream (hits=%d), cache=%q", chatHits.Load(), r3.Header.Get("X-Router-Cache"))
	}

	// 4. Enable response_cache_enabled in settings -> deterministic request auto-caches, temperature>0 does not
	updBody, _ := json.Marshal(db.RouterSettings{
		RoutingMode:            "priority",
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      60,
		RequestTimeoutSec:      15,
		StreamingEnabled:       true,
		AuthRateLimitMax:       10,
		AuthRateLimitWindowSec: 60,
		ResponseCacheEnabled:   true,
		ResponseCacheTTLSec:    120,
	})
	updReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/settings", bytes.NewReader(updBody))
	updReq.Header.Set("Content-Type", "application/json")
	ur, _ := client.Do(updReq)
	_ = ur.Body.Close()

	// Update settings clears response cache -> first deterministic request is MISS, second is HIT
	r4, _ := doChat("", payload)
	if r4.Header.Get("X-Router-Cache") != "MISS" || chatHits.Load() != 3 {
		t.Fatalf("expected auto-cache MISS after settings update, cache=%q hits=%d", r4.Header.Get("X-Router-Cache"), chatHits.Load())
	}
	r5, _ := doChat("", payload)
	if r5.Header.Get("X-Router-Cache") != "HIT" || chatHits.Load() != 3 {
		t.Fatalf("expected auto-cache HIT, cache=%q hits=%d", r5.Header.Get("X-Router-Cache"), chatHits.Load())
	}

	// Non-deterministic (temperature: 0.7) is NOT auto-cached
	r6, _ := doChat("", `{"model":"router-auto","temperature":0.7,"messages":[{"role":"user","content":"random"}]}`)
	if r6.Header.Get("X-Router-Cache") != "" || chatHits.Load() != 4 {
		t.Fatalf("expected non-zero temp not to auto-cache, cache=%q hits=%d", r6.Header.Get("X-Router-Cache"), chatHits.Load())
	}

	// 5. Cache stats & clear endpoints
	stRes, _ := client.Get(ts.URL + "/api/cache/stats")
	var stBody map[string]any
	_ = json.NewDecoder(stRes.Body).Decode(&stBody)
	_ = stRes.Body.Close()
	if stRes.StatusCode != http.StatusOK || stBody["response_cache"] == nil || stBody["models_cache"] == nil {
		t.Fatalf("unexpected cache stats response: status=%d body=%v", stRes.StatusCode, stBody)
	}

	clrRes, _ := client.Post(ts.URL+"/api/cache/clear", "application/json", nil)
	_ = clrRes.Body.Close()
	if clrRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on cache clear, got %d", clrRes.StatusCode)
	}
	r7, _ := doChat("", payload)
	if r7.Header.Get("X-Router-Cache") != "MISS" || chatHits.Load() != 5 {
		t.Fatalf("expected MISS after cache clear, cache=%q hits=%d", r7.Header.Get("X-Router-Cache"), chatHits.Load())
	}
}

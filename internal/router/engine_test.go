package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

func TestFallbackSkipFailedAndRecover(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	var primaryFail atomic.Bool
	primaryFail.Store(true)
	var primaryHits atomic.Int32
	var secondaryHits atomic.Int32

	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if primaryFail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream overloaded"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"from-primary"},"finish_reason":"stop"}]}`))
	}))
	defer primarySrv.Close()

	secondarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-2","object":"chat.completion","created":1,"model":"claude-3-5","choices":[{"index":0,"message":{"role":"assistant","content":"from-secondary"},"finish_reason":"stop"}]}`))
	}))
	defer secondarySrv.Close()

	p1, _ := database.CreateProvider("Primary OpenAI", "openai", primarySrv.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("Secondary OpenAI", "openai", secondarySrv.URL+"/v1", "k2", nil, true)

	r1, _ := database.CreateRoute(p1.ID, "gpt-4o", "GPT-4o", 1, true)
	_, _ = database.CreateRoute(p2.ID, "gpt-4o-mini", "GPT-4o Mini", 2, true)

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)
	hw := NewHealthWorker(database, reg)

	req := providers.ChatCompletionRequest{
		Model:    "auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hello"}},
	}

	// 1. First request hits primary (fails), immediately falls back to secondary in same request
	res1, err := eng.ExecuteChat(context.Background(), nil, req)
	if err != nil {
		t.Fatalf("expected fallback success, got error: %v", err)
	}
	if res1.Route.ModelName != "gpt-4o-mini" || res1.Attempts != 2 {
		t.Fatalf("expected secondary route after 2 attempts, got %s (%d attempts)", res1.Route.ModelName, res1.Attempts)
	}
	if primaryHits.Load() != 1 || secondaryHits.Load() != 1 {
		t.Fatalf("unexpected hit counts: primary=%d secondary=%d", primaryHits.Load(), secondaryHits.Load())
	}

	// 2. Second request must SKIP failed primary to avoid retry delay
	res2, err := eng.ExecuteChat(context.Background(), nil, req)
	if err != nil {
		t.Fatalf("expected direct secondary success, got: %v", err)
	}
	if res2.Attempts != 1 || primaryHits.Load() != 1 || secondaryHits.Load() != 2 {
		t.Fatalf("expected primary to be skipped! attempts=%d primaryHits=%d secondaryHits=%d", res2.Attempts, primaryHits.Load(), secondaryHits.Load())
	}

	// Verify outage alert triggers once threshold elapsed
	_, _ = database.Conn.Exec(`UPDATE routes SET failed_at = datetime('now', '-120 seconds') WHERE id = ?`, r1.ID)
	database.InvalidateRoutesCache()
	checkedRoute, _ := database.GetRoute(r1.ID, 60)
	if !checkedRoute.IsAlerting {
		t.Fatalf("expected route 1 to be alerting after 120s outage with 60s threshold")
	}
	if checkedRoute.LastRawResponse == "" {
		t.Fatalf("expected raw response to be captured on failed route")
	}

	// 3. Background worker probes failed primary while still failing -> stays failed
	hw.ProbeAllFailed(context.Background())
	stillBad, _ := database.GetRoute(r1.ID, 60)
	if stillBad.Status != "failed" {
		t.Fatalf("expected route 1 still failed")
	}

	// 4. Primary comes back online -> background worker probes -> marks healthy -> next request routes to primary!
	primaryFail.Store(false)
	hw.ProbeAllFailed(context.Background())

	recovered, _ := database.GetRoute(r1.ID, 60)
	if recovered.Status != "healthy" {
		t.Fatalf("expected route 1 recovered to healthy, got %s", recovered.Status)
	}

	res3, err := eng.ExecuteChat(context.Background(), nil, req)
	if err != nil {
		t.Fatalf("expected primary success after recovery, got: %v", err)
	}
	if res3.Route.ID != r1.ID {
		t.Fatalf("expected traffic to return to priority #1 route, got %s", res3.Route.ModelName)
	}
}

func TestStreamingFailoverAndTranslation(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	// Failing OpenAI primary
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
	}))
	defer failSrv.Close()

	// Healthy Anthropic-style SSE secondary
	anthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		events := []string{
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":5}}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"Hello\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\" world!\"}}\n\n",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		}
		for _, ev := range events {
			_, _ = fmt.Fprint(w, ev)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer anthSrv.Close()

	p1, _ := database.CreateProvider("Fail OpenAI", "openai", failSrv.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("Good Anthropic", "anthropic", anthSrv.URL+"/v1", "k2", nil, true)
	_, _ = database.CreateRoute(p1.ID, "gpt-4o", "GPT-4o", 1, true)
	_, _ = database.CreateRoute(p2.ID, "claude-3-5-sonnet-latest", "Claude", 2, true)

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	sr, err := eng.ExecuteChatStream(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "auto",
		Stream:   true,
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("expected streaming failover success, got: %v", err)
	}
	defer sr.Stream.Close()

	if sr.Route.ProviderType != "anthropic" || sr.Attempts != 2 {
		t.Fatalf("expected anthropic after 2 attempts, got %s (%d)", sr.Route.ProviderType, sr.Attempts)
	}

	var combined string
	collect := func(c *providers.ChatCompletionChunk) {
		if len(c.Choices) > 0 {
			combined += c.Choices[0].Delta.Content
		}
	}
	collect(sr.Stream.FirstChunk)
	for {
		ch, nErr := sr.Stream.Next()
		if nErr == io.EOF {
			break
		}
		if nErr != nil {
			t.Fatalf("unexpected stream read error: %v", nErr)
		}
		collect(ch)
	}

	if combined != "Hello world!" {
		t.Fatalf("expected streamed content 'Hello world!', got %q", combined)
	}
	b, _ := json.Marshal(sr.Stream.FirstChunk)
	if len(b) == 0 {
		t.Fatalf("expected serializable chunk")
	}
}

func TestTimeoutFallbackSyncAndStream(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	// Configure a 1-second fallback timeout
	_, err = database.UpdateSettings(db.RouterSettings{
		RoutingMode:            "priority",
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      60,
		RequestTimeoutSec:      1,
		AuthRateLimitMax:       10,
		AuthRateLimitWindowSec: 60,
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}

	var slowHits atomic.Int32
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowHits.Add(1)
		select {
		case <-time.After(3 * time.Second):
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fast-model\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fast-stream-ok\"}}]}\n\n")
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c2","object":"chat.completion","created":1,"model":"fast-model","choices":[{"index":0,"message":{"role":"assistant","content":"fast-sync-ok"},"finish_reason":"stop"}]}`))
	}))
	defer fastSrv.Close()

	p1, _ := database.CreateProvider("Slow Primary", "openai", slowSrv.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("Fast Secondary", "openai", fastSrv.URL+"/v1", "k2", nil, true)
	r1, _ := database.CreateRoute(p1.ID, "slow-model", "Slow Model", 1, true)
	_, _ = database.CreateRoute(p2.ID, "fast-model", "Fast Model", 2, true)

	reg := providers.NewRegistry(60 * time.Second)
	eng := NewEngine(database, reg)

	// 1. Non-streaming timeout -> falls back to Fast Secondary in the same request
	res, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("expected timeout fallback success, got %v", err)
	}
	if res.Route.ModelName != "fast-model" || res.Attempts != 2 {
		t.Fatalf("expected fast-model after 2 attempts, got %s (%d attempts)", res.Route.ModelName, res.Attempts)
	}
	if res.FallbackChain[0].StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 status code for timeout attempt, got %d", res.FallbackChain[0].StatusCode)
	}

	// Verify slow route was marked failed with timeout details
	failedR1, _ := database.GetRoute(r1.ID, 60)
	if failedR1.Status != "failed" {
		t.Fatalf("expected slow route marked failed, got %s", failedR1.Status)
	}

	// 2. Reset slow route to healthy and test streaming timeout fallback with per-route timeout_sec=1
	_ = database.MarkRouteHealthy(r1.ID, 10, false)
	_, _ = database.UpdateSettings(db.RouterSettings{
		RoutingMode:            "priority",
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      60,
		RequestTimeoutSec:      30,
		AuthRateLimitMax:       10,
		AuthRateLimitWindowSec: 60,
	})
	_, _ = database.UpdateRoute(r1.ID, p1.ID, "slow-model", "Slow Model", 1, true, 1)

	sr, err := eng.ExecuteChatStream(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Stream:   true,
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("expected streaming timeout fallback success, got %v", err)
	}
	defer sr.Stream.Close()
	if sr.Route.ModelName != "fast-model" || sr.Attempts != 2 {
		t.Fatalf("expected fast-model stream after 2 attempts, got %s (%d)", sr.Route.ModelName, sr.Attempts)
	}
	if sr.Stream.FirstChunk.Choices[0].Delta.Content != "fast-stream-ok" {
		t.Fatalf("unexpected stream content: %q", sr.Stream.FirstChunk.Choices[0].Delta.Content)
	}
}

func TestLogClearCronRetention(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	p, _ := database.CreateProvider("Test", "openai", "http://localhost/v1", "k", nil, true)
	rt, _ := database.CreateRoute(p.ID, "m1", "M1", 1, true)

	// Insert an old failover event + request log (2 hours old) and a recent one (now)
	_, err = database.Conn.Exec(`
		INSERT INTO health_events (route_id, event_type, message, created_at)
		VALUES (?, 'failed', 'old outage', datetime('now', '-7200 seconds')),
		       (?, 'recovered', 'fresh recovery', datetime('now'))
	`, rt.ID, rt.ID)
	if err != nil {
		t.Fatalf("insert health events: %v", err)
	}
	_, err = database.Conn.Exec(`
		INSERT INTO request_logs (requested_model, status_code, success, created_at)
		VALUES ('auto', 502, 0, datetime('now', '-7200 seconds')),
		       ('auto', 200, 1, datetime('now'))
	`)
	if err != nil {
		t.Fatalf("insert request logs: %v", err)
	}

	// Set retention to 1 hour (3600s) and run cleaner
	_, err = database.UpdateSettings(db.RouterSettings{
		RoutingMode:            "priority",
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      60,
		RequestTimeoutSec:      60,
		LogRetentionSec:        3600,
		AuthRateLimitMax:       10,
		AuthRateLimitWindowSec: 60,
	})
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}

	cleaner := NewLogCleaner(database)
	evDel, logDel, err := cleaner.RunOnce()
	if err != nil {
		t.Fatalf("cleaner RunOnce failed: %v", err)
	}
	if evDel != 1 || logDel != 1 {
		t.Fatalf("expected 1 old event and 1 old log deleted, got ev=%d log=%d", evDel, logDel)
	}

	events, _ := database.ListHealthEvents(50)
	logs, _ := database.ListRequestLogs(50)
	if len(events) != 1 || events[0].Message != "fresh recovery" {
		t.Fatalf("expected only fresh recovery event to remain, got %+v", events)
	}
	if len(logs) != 1 || !logs[0].Success {
		t.Fatalf("expected only recent log to remain, got %+v", logs)
	}
}

func TestIgnorePeriodSkipsHealthCheckAndDismissAlert(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	var probeHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probeHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	p, _ := database.CreateProvider("Test", "openai", srv.URL+"/v1", "sk-secret", nil, true)
	rt, _ := database.CreateRoute(p.ID, "m1", "M1", 1, true)

	// Mark route failed 120s ago -> triggers alert with 60s threshold
	_ = database.MarkRouteFailed(rt.ID, "quota exceeded?key=SECRET_KEY_123", "raw", false)
	_, _ = database.Conn.Exec(`UPDATE routes SET failed_at = datetime('now', '-120 seconds') WHERE id = ?`, rt.ID)
	database.InvalidateRoutesCache()

	r1, _ := database.GetRoute(rt.ID, 60)
	if !r1.IsAlerting {
		t.Fatalf("expected route to be alerting initially")
	}

	// Dismiss alert -> alert disappears
	if err := database.DismissRouteAlert(rt.ID); err != nil {
		t.Fatalf("dismiss alert: %v", err)
	}
	r2, _ := database.GetRoute(rt.ID, 60)
	if r2.IsAlerting || !r2.AlertDismissed {
		t.Fatalf("expected alert dismissed, got alerting=%v dismissed=%v", r2.IsAlerting, r2.AlertDismissed)
	}

	// Ignore route for 1 hour -> background health check must NOT probe it
	if err := database.SetRouteIgnore(rt.ID, 3600); err != nil {
		t.Fatalf("set ignore: %v", err)
	}
	reg := providers.NewRegistry(5 * time.Second)
	hw := NewHealthWorker(database, reg)
	probed := hw.ProbeAllFailed(context.Background())
	if probed != 0 || probeHits.Load() != 0 {
		t.Fatalf("expected ignored route not to be probed, probed=%d hits=%d", probed, probeHits.Load())
	}

	// Simulate ignore period ending (ignored_until in the past) -> next probe checks and recovers it
	_, _ = database.Conn.Exec(`UPDATE routes SET ignored_until = datetime('now', '-10 seconds') WHERE id = ?`, rt.ID)
	database.InvalidateRoutesCache()
	probedAfter := hw.ProbeAllFailed(context.Background())
	if probedAfter != 1 || probeHits.Load() != 1 {
		t.Fatalf("expected route to be probed once ignore period ended, probed=%d hits=%d", probedAfter, probeHits.Load())
	}
	recovered, _ := database.GetRoute(rt.ID, 60)
	if recovered.Status != "healthy" || recovered.IsIgnored {
		t.Fatalf("expected recovered healthy route, got status=%s ignored=%v", recovered.Status, recovered.IsIgnored)
	}
}

func TestAPITriesAllConfiguredModelsBeforeReturningError(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	// Route 1: previously failed, but actually online now!
	up1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"recovered-m1"},"finish_reason":"stop"}]}`))
	}))
	defer up1.Close()

	// Route 2: currently healthy in DB, but fails on this request!
	up2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"m2 down"}}`))
	}))
	defer up2.Close()

	// Route 3: ignored in DB, but online!
	up3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c3","object":"chat.completion","created":1,"model":"m3","choices":[{"index":0,"message":{"role":"assistant","content":"fallback-m3"},"finish_reason":"stop"}]}`))
	}))
	defer up3.Close()

	p1, _ := database.CreateProvider("P1", "openai", up1.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("P2", "openai", up2.URL+"/v1", "k2", nil, true)
	p3, _ := database.CreateProvider("P3", "openai", up3.URL+"/v1", "k3", nil, true)

	r1, _ := database.CreateRoute(p1.ID, "m1", "M1", 1, true)
	r2, _ := database.CreateRoute(p2.ID, "m2", "M2", 2, true)
	r3, _ := database.CreateRoute(p3.ID, "m3", "M3", 3, true)

	// Mark r1 failed and r3 ignored, while r2 is healthy
	_ = database.MarkRouteFailed(r1.ID, "old error", "raw", false)
	_ = database.SetRouteIgnore(r3.ID, 3600)

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	// SelectCandidatesWithPreferred(&r2.ID):
	// Should try r2 first -> fails -> fall back to r1 (Tier 2 failed) -> succeeds without returning error!
	res, err := eng.ExecuteRouteChat(context.Background(), nil, r2.ID, providers.ChatCompletionRequest{
		Model:    "m2",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("expected fallback to succeed via r1 instead of returning error, got: %v", err)
	}
	if res.Route.ID != r1.ID || res.Attempts != 2 {
		t.Fatalf("expected r1 after 2 attempts, got route=%d attempts=%d", res.Route.ID, res.Attempts)
	}
	_ = r3
}

func TestCapabilityRoutingAndFallback(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	var textHits, visionFailHits, visionToolsHits, audioHits atomic.Int32

	makeOKServer := func(counter *atomic.Int32, reply string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			counter.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
		}))
	}

	textSrv := makeOKServer(&textHits, "text-only")
	defer textSrv.Close()
	visionFailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visionFailHits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"vision-1 down"}}`))
	}))
	defer visionFailSrv.Close()
	visionToolsSrv := makeOKServer(&visionToolsHits, "vision-tools")
	defer visionToolsSrv.Close()
	audioSrv := makeOKServer(&audioHits, "audio-decision")
	defer audioSrv.Close()

	pText, _ := database.CreateProvider("P-Text", "openai", textSrv.URL+"/v1", "k", nil, true)
	pVis1, _ := database.CreateProvider("P-Vis1", "openai", visionFailSrv.URL+"/v1", "k", nil, true)
	pVis2, _ := database.CreateProvider("P-Vis2", "openai", visionToolsSrv.URL+"/v1", "k", nil, true)
	pAud, _ := database.CreateProvider("P-Aud", "openai", audioSrv.URL+"/v1", "k", nil, true)

	_, _ = database.CreateRouteWithCapabilities(pText.ID, "text-only", "Text Only", 1, true, 0, []string{"text"})
	_, _ = database.CreateRouteWithCapabilities(pVis1.ID, "vision-1", "Vision 1", 2, true, 0, []string{"text", "vision"})
	rVis2, _ := database.CreateRouteWithCapabilities(pVis2.ID, "vision-tools", "Vision Tools", 3, true, 0, []string{"text", "vision", "tools calling"})
	rAud, _ := database.CreateRouteWithCapabilities(pAud.ID, "audio-1", "Audio 1", 4, true, 0, []string{"audio", "decision"})

	if !reflect.DeepEqual(rVis2.Capabilities, []string{"text", "vision", "tool_calling"}) {
		t.Fatalf("expected normalized capabilities [text vision tool_calling], got %v", rVis2.Capabilities)
	}

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	// 1. Request requiring "vision" skips priority #1 (text-only), tries #2 (fails), fails over to #3 (vision-tools)
	res1, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "describe"}},
	}, RouteOptions{Capabilities: []string{"vision"}})
	if err != nil {
		t.Fatalf("expected vision fallback success, got %v", err)
	}
	if res1.Route.ID != rVis2.ID || res1.Attempts != 2 {
		t.Fatalf("expected rVis2 in 2 attempts, got route=%d attempts=%d", res1.Route.ID, res1.Attempts)
	}
	if textHits.Load() != 0 || audioHits.Load() != 0 {
		t.Fatalf("expected non-vision routes to never be called, text=%d audio=%d", textHits.Load(), audioHits.Load())
	}

	// 2. Request requiring both vision AND tools calling selects rVis2 directly
	res2, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "use tool on image"}},
	}, RouteOptions{Capabilities: []string{"vision", "tools calling"}})
	if err != nil {
		t.Fatalf("expected multi-capability match, got %v", err)
	}
	if res2.Route.ID != rVis2.ID || res2.Attempts != 1 {
		t.Fatalf("expected direct rVis2 route, got route=%d attempts=%d", res2.Route.ID, res2.Attempts)
	}

	// 3. Request requiring audio + decision selects rAud
	res3, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "decide"}},
	}, RouteOptions{Capabilities: []string{"audio", "decision"}})
	if err != nil {
		t.Fatalf("expected audio+decision route, got %v", err)
	}
	if res3.Route.ID != rAud.ID {
		t.Fatalf("expected rAud, got %d", res3.Route.ID)
	}

	// 4. Unmatched capability returns ErrNoMatchingRoutes
	_, err = eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	}, RouteOptions{Capabilities: []string{"video_generation"}})
	if err == nil || !errors.Is(err, ErrNoMatchingRoutes) {
		t.Fatalf("expected ErrNoMatchingRoutes, got %v", err)
	}
}

func TestAutoCapabilityInference(t *testing.T) {
	visionReq := providers.ChatCompletionRequest{
		Model: "router-auto",
		Messages: []providers.ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "what is in this image?"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.com/a.png"}},
				},
			},
		},
		Tools: []any{map[string]any{"type": "function"}},
	}
	got := ResolveCapabilities(visionReq, []string{"auto"})
	if !reflect.DeepEqual(got, []string{"vision", "tool_calling"}) {
		t.Fatalf("expected [vision tool_calling], got %v", got)
	}

	audioReq := providers.ChatCompletionRequest{
		Model: "router-auto",
		Messages: []providers.ChatMessage{
			{Role: "user", Content: []any{map[string]any{"type": "input_audio", "input_audio": map[string]any{}}}},
		},
	}
	if gotAud := ResolveCapabilities(audioReq, []string{"auto"}); !reflect.DeepEqual(gotAud, []string{"audio"}) {
		t.Fatalf("expected [audio], got %v", gotAud)
	}

	textReq := providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hello"}},
	}
	if gotTxt := ResolveCapabilities(textReq, []string{"auto"}); !reflect.DeepEqual(gotTxt, []string{"text"}) {
		t.Fatalf("expected [text], got %v", gotTxt)
	}
}

func TestAutoRoutingSpeedCheckRankingAndFastestSelection(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	var slowDelayMs atomic.Int64
	slowDelayMs.Store(140)
	var fastDelayMs atomic.Int64
	fastDelayMs.Store(0)

	makeTimedServer := func(modelName string, delayMs *atomic.Int64) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if d := delayMs.Load(); d > 0 {
				time.Sleep(time.Duration(d) * time.Millisecond)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"c","object":"chat.completion","created":1,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, modelName, modelName)
		}))
	}

	var medDelayMs atomic.Int64
	medDelayMs.Store(60)

	slowSrv := makeTimedServer("slow-p1", &slowDelayMs)
	defer slowSrv.Close()
	medSrv := makeTimedServer("med-p2", &medDelayMs)
	defer medSrv.Close()
	fastSrv := makeTimedServer("fast-p3", &fastDelayMs)
	defer fastSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":{"message":"down"}}`))
	}))
	defer failSrv.Close()

	p1, _ := database.CreateProvider("P-Slow", "openai", slowSrv.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("P-Med", "openai", medSrv.URL+"/v1", "k2", nil, true)
	p3, _ := database.CreateProvider("P-Fast", "openai", fastSrv.URL+"/v1", "k3", nil, true)
	p4, _ := database.CreateProvider("P-Fail", "openai", failSrv.URL+"/v1", "k4", nil, true)

	rSlow, _ := database.CreateRouteWithCapabilities(p1.ID, "slow-p1", "Slow P1", 1, true, 0, []string{"text", "vision"})
	rMed, _ := database.CreateRouteWithCapabilities(p2.ID, "med-p2", "Med P2", 2, true, 0, []string{"text", "vision"})
	rFast, _ := database.CreateRouteWithCapabilities(p3.ID, "fast-p3", "Fast P3", 3, true, 0, []string{"text"})
	rFail, _ := database.CreateRouteWithCapabilities(p4.ID, "fail-p4", "Fail P4", 4, true, 0, []string{"text"})
	rDisabled, _ := database.CreateRoute(p3.ID, "disabled-p5", "Disabled P5", 5, false)

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)
	hw := NewHealthWorker(database, reg)

	// 1. With auto-routing disabled, Priority #1 (slow-p1) is selected.
	resBefore, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("execute before auto-routing: %v", err)
	}
	if resBefore.Route.ID != rSlow.ID {
		t.Fatalf("expected priority #1 route %d when auto-routing disabled, got %d", rSlow.ID, resBefore.Route.ID)
	}

	// 2. Enable auto-routing and start worker so periodic speed check runs automatically.
	_, err = database.UpdateSettings(db.RouterSettings{
		RoutingMode:            "priority",
		AutoRoutingEnabled:     true,
		SpeedCheckIntervalSec:  5,
		HealthCheckIntervalSec: 30,
		AlertThresholdSec:      60,
		RequestTimeoutSec:      10,
		AuthRateLimitMax:       10,
		AuthRateLimitWindowSec: 60,
	})
	if err != nil {
		t.Fatalf("enable auto-routing settings: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	hw.Start(ctx)
	defer hw.Stop()

	// Wait for the initial automatic speed check to record ranks in DB.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rf, _ := database.GetRoute(rFast.ID, 60)
		if rf != nil && rf.SpeedRank == 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	gotFast, _ := database.GetRoute(rFast.ID, 60)
	gotMed, _ := database.GetRoute(rMed.ID, 60)
	gotSlow, _ := database.GetRoute(rSlow.ID, 60)
	gotFail, _ := database.GetRoute(rFail.ID, 60)
	gotDisabled, _ := database.GetRoute(rDisabled.ID, 60)

	if gotFast.SpeedRank != 1 || gotMed.SpeedRank != 2 || gotSlow.SpeedRank != 3 {
		t.Fatalf("expected speed ranks fast=1 med=2 slow=3, got fast=%d (%dms) med=%d (%dms) slow=%d (%dms)",
			gotFast.SpeedRank, gotFast.SpeedLatencyMs,
			gotMed.SpeedRank, gotMed.SpeedLatencyMs,
			gotSlow.SpeedRank, gotSlow.SpeedLatencyMs)
	}
	if gotFast.SpeedCheckedAt == nil {
		t.Fatalf("expected speed_checked_at to be recorded")
	}
	if gotFail.SpeedRank != 0 || gotFail.Status != "failed" {
		t.Fatalf("expected failing route to be unranked (0) and failed, got rank=%d status=%s", gotFail.SpeedRank, gotFail.Status)
	}
	if gotDisabled.SpeedRank != 0 {
		t.Fatalf("expected disabled route to remain unranked (0), got %d", gotDisabled.SpeedRank)
	}

	checks, err := database.ListSpeedChecks(20)
	if err != nil || len(checks) < 4 {
		t.Fatalf("expected speed_checks records in DB, err=%v len=%d", err, len(checks))
	}

	// 3. Next request must automatically route to fastest model (fast-p3, priority #3) regardless of priority order.
	resAuto, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("execute with auto-routing: %v", err)
	}
	if resAuto.Route.ID != rFast.ID {
		t.Fatalf("expected fastest route rFast (%d), got %d (%s)", rFast.ID, resAuto.Route.ID, resAuto.Route.ModelName)
	}

	// 4. Capability filter + auto-routing selects fastest matching model (med-p2 over slow-p1 for vision).
	resCap, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "see"}},
	}, RouteOptions{Capabilities: []string{"vision"}})
	if err != nil {
		t.Fatalf("execute capability with auto-routing: %v", err)
	}
	if resCap.Route.ID != rMed.ID {
		t.Fatalf("expected fastest vision route rMed (%d), got %d (%s)", rMed.ID, resCap.Route.ID, resCap.Route.ModelName)
	}

	// 5. Flip speeds (fast-p3 becomes 180ms, med-p2 becomes 0ms), run speed check, verify ranking updates and traffic shifts.
	fastDelayMs.Store(180)
	medDelayMs.Store(0)
	if _, err := hw.Speed.RunSpeedCheck(context.Background()); err != nil {
		t.Fatalf("re-run speed check: %v", err)
	}
	resFlipped, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("execute after speed flip: %v", err)
	}
	if resFlipped.Route.ID != rMed.ID {
		t.Fatalf("expected new fastest route rMed (%d), got %d (%s)", rMed.ID, resFlipped.Route.ID, resFlipped.Route.ModelName)
	}
}

func TestLanguageAndMultilingualRouting(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open memory db: %v", err)
	}
	defer database.Close()

	makeOKServer := func(reply string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
		}))
	}

	enSrv := makeOKServer("en")
	defer enSrv.Close()
	jaSrv := makeOKServer("ja")
	defer jaSrv.Close()
	multiSrv := makeOKServer("multi")
	defer multiSrv.Close()

	pEn, _ := database.CreateProvider("P-EN", "openai", enSrv.URL+"/v1", "k", nil, true)
	pJa, _ := database.CreateProvider("P-JA", "openai", jaSrv.URL+"/v1", "k", nil, true)
	pMulti, _ := database.CreateProvider("P-Multi", "openai", multiSrv.URL+"/v1", "k", nil, true)

	rEn, _ := database.CreateRouteWithCapabilities(pEn.ID, "en-model", "English Model", 1, true, 0, []string{"text", "en-US"})
	rJa, _ := database.CreateRouteWithCapabilities(pJa.ID, "ja-model", "Japanese Model", 2, true, 0, []string{"text", "lang_ja"})
	rMulti, _ := database.CreateRouteWithCapabilities(pMulti.ID, "multi-model", "Multi Model", 3, true, 0, []string{"text", "vision", "multi-lingual"})

	if !reflect.DeepEqual(rEn.Capabilities, []string{"text", "english"}) {
		t.Fatalf("expected normalized [text english], got %v", rEn.Capabilities)
	}
	if !reflect.DeepEqual(rJa.Capabilities, []string{"text", "japanese"}) {
		t.Fatalf("expected normalized [text japanese], got %v", rJa.Capabilities)
	}
	if !reflect.DeepEqual(rMulti.Capabilities, []string{"text", "vision", "multilingual"}) {
		t.Fatalf("expected normalized [text vision multilingual], got %v", rMulti.Capabilities)
	}

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	// 1. Japanese request selects rJa (priority #2), skipping rEn (#1)
	resJa, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "こんにちは"}},
	}, RouteOptions{Languages: []string{"ja"}})
	if err != nil {
		t.Fatalf("japanese route failed: %v", err)
	}
	if resJa.Route.ID != rJa.ID {
		t.Fatalf("expected rJa (%d), got %d", rJa.ID, resJa.Route.ID)
	}

	// 2. Spanish request falls back to rMulti because it is classified as multilingual
	resEs, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hola"}},
	}, RouteOptions{Languages: []string{"es-MX"}})
	if err != nil {
		t.Fatalf("spanish via multilingual route failed: %v", err)
	}
	if resEs.Route.ID != rMulti.ID {
		t.Fatalf("expected multilingual route rMulti (%d) for spanish, got %d", rMulti.ID, resEs.Route.ID)
	}

	// 3. Combining vision + japanese selects rMulti (since rJa lacks vision)
	resVisJa, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "describe"}},
	}, RouteOptions{Capabilities: []string{"vision"}, Languages: []string{"japanese"}})
	if err != nil {
		t.Fatalf("vision + japanese route failed: %v", err)
	}
	if resVisJa.Route.ID != rMulti.ID {
		t.Fatalf("expected rMulti (%d) for vision+japanese, got %d", rMulti.ID, resVisJa.Route.ID)
	}

	// 4. Explicit multilingual request selects rMulti only
	resMultiOnly, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "translate"}},
	}, RouteOptions{Languages: []string{"multilingual"}})
	if err != nil {
		t.Fatalf("multilingual route failed: %v", err)
	}
	if resMultiOnly.Route.ID != rMulti.ID {
		t.Fatalf("expected rMulti (%d), got %d", rMulti.ID, resMultiOnly.Route.ID)
	}

	// 5. Ambiguous 2-letter ISO codes via Languages (e.g., "it" -> italian, "id" -> indonesian) match multilingual
	resIt, err := eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "ciao"}},
	}, RouteOptions{Languages: []string{"it"}})
	if err != nil || resIt.Route.ID != rMulti.ID {
		t.Fatalf("expected italian via multilingual route, got err=%v route=%v", err, resIt)
	}

	// 6. Non-language capability still fails if no route has it (multilingual must NOT match video_generation)
	_, err = eng.ExecuteChatWithOptions(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	}, RouteOptions{Capabilities: []string{"video_generation"}})
	if err == nil || !errors.Is(err, ErrNoMatchingRoutes) {
		t.Fatalf("expected ErrNoMatchingRoutes for non-language capability, got %v", err)
	}
}

func TestAutoLanguageInference(t *testing.T) {
	cases := []struct {
		name     string
		messages []providers.ChatMessage
		want     []string
	}{
		{
			name: "spanish user ignores english system prompt",
			messages: []providers.ChatMessage{
				{Role: "system", Content: "You are a concise, helpful assistant."},
				{Role: "user", Content: "Hola, ¿cómo estás? Necesito ayuda con mi código."},
			},
			want: []string{"spanish"},
		},
		{
			name: "japanese user ignores english system prompt",
			messages: []providers.ChatMessage{
				{Role: "system", Content: "You are a helpful assistant."},
				{Role: "user", Content: "こんにちは、元気ですか？東京の天気を教えてください。"},
			},
			want: []string{"japanese"},
		},
		{
			name: "chinese text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "你好，请问今天天气怎么样？"},
			},
			want: []string{"chinese"},
		},
		{
			name: "korean text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "안녕하세요, 오늘 서울 날씨가 어때요?"},
			},
			want: []string{"korean"},
		},
		{
			name: "arabic text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "مرحبا، كيف حالك اليوم؟"},
			},
			want: []string{"arabic"},
		},
		{
			name: "hindi text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "नमस्ते, आज आप कैसे हैं?"},
			},
			want: []string{"hindi"},
		},
		{
			name: "french text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "Bonjour, comment allez-vous aujourd'hui ? Je voudrais un café."},
			},
			want: []string{"french"},
		},
		{
			name: "german text",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "Hallo, wie geht es dir? Ich brauche Hilfe mit dem Projekt."},
			},
			want: []string{"german"},
		},
		{
			name: "bilingual english and french",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "Hello! Can you translate this into French: Je voudrais un café s'il vous plaît."},
			},
			want: []string{"french", "english"},
		},
		{
			name: "three or more languages collapse to multilingual",
			messages: []providers.ChatMessage{
				{Role: "user", Content: "Hello! こんにちは! مرحبا! 안녕하세요!"},
			},
			want: []string{"multilingual"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := providers.ChatCompletionRequest{
				Model:    "router-auto",
				Messages: tc.messages,
			}
			got := ResolveLanguages(req, []string{"auto"})
			// Compare as sets for multi-language cases
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			wantSet := map[string]bool{}
			for _, w := range tc.want {
				wantSet[w] = true
			}
			for _, g := range got {
				if !wantSet[g] {
					t.Fatalf("unexpected language %q in %v (want %v)", g, got, tc.want)
				}
			}
		})
	}
}

func TestMultimodalAutoCapabilityInferenceAndRouting(t *testing.T) {
	pdfReq := providers.ChatCompletionRequest{
		Model: "router-auto",
		Messages: []providers.ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "summarize this pdf"},
					map[string]any{"type": "file", "file": map[string]any{"filename": "spec.pdf", "file_data": "data:application/pdf;base64,UERG"}},
				},
			},
		},
	}
	if got := ResolveCapabilities(pdfReq, []string{"auto"}); !reflect.DeepEqual(got, []string{"pdf"}) {
		t.Fatalf("expected [pdf], got %v", got)
	}

	videoReq := providers.ChatCompletionRequest{
		Model: "router-auto",
		Messages: []providers.ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "video_url", "video_url": map[string]any{"url": "data:video/mp4;base64,VklE"}},
				},
			},
		},
	}
	if got := ResolveCapabilities(videoReq, []string{"auto"}); !reflect.DeepEqual(got, []string{"video"}) {
		t.Fatalf("expected [video], got %v", got)
	}

	mixedReq := providers.ChatCompletionRequest{
		Model: "router-auto",
		Messages: []providers.ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,SU1H"}},
					map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": "QVVE", "format": "wav"}},
					map[string]any{"type": "file", "file": map[string]any{"filename": "doc.pdf", "file_data": "data:application/pdf;base64,UERG"}},
					map[string]any{"type": "video_url", "video_url": map[string]any{"url": "data:video/mp4;base64,VklE"}},
				},
			},
		},
	}
	if got := ResolveCapabilities(mixedReq, []string{"auto"}); !reflect.DeepEqual(got, []string{"vision", "audio", "pdf", "video"}) {
		t.Fatalf("expected [vision audio pdf video], got %v", got)
	}
}

func TestCheapestRoutingModeAndCostCalculation(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	makeUsageServer := func(reply string, promptTok, compTok int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "chatcmpl-cost",
				"choices": []map[string]any{
					{"index": 0, "message": map[string]any{"role": "assistant", "content": reply}, "finish_reason": "stop"},
				},
				"usage": map[string]any{
					"prompt_tokens":     promptTok,
					"completion_tokens": compTok,
					"total_tokens":      promptTok + compTok,
				},
			})
		}))
	}

	expensiveSrv := makeUsageServer("from-expensive", 1000, 1000)
	defer expensiveSrv.Close()
	cheapSrv := makeUsageServer("from-cheap", 1000, 500)
	defer cheapSrv.Close()

	pExp, _ := database.CreateProvider("ExpensiveProv", "openai", expensiveSrv.URL+"/v1", "k", nil, true)
	pCheap, _ := database.CreateProvider("CheapProv", "openai", cheapSrv.URL+"/v1", "k", nil, true)

	// Expensive is Priority #1, Cheap is Priority #2
	rExp, _ := database.CreateRouteWithPricing(pExp.ID, "gpt-4o", "Expensive", 1, true, 0, []string{"text"}, 5.00, 15.00)
	rCheap, _ := database.CreateRouteWithPricing(pCheap.ID, "gpt-4o-mini", "Cheap", 2, true, 0, []string{"text"}, 0.15, 0.60)

	s, _ := database.GetSettings()
	s.RoutingMode = "cheapest"
	s.AutoRoutingEnabled = false
	if _, err := database.UpdateSettings(*s); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	res, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("cheapest execute failed: %v", err)
	}
	if res.Route.ID != rCheap.ID || res.Route.ID == rExp.ID {
		t.Fatalf("expected cheapest route #%d, got #%d", rCheap.ID, res.Route.ID)
	}
	// 1000 * 0.15 / 1e6 + 500 * 0.60 / 1e6 = 0.00015 + 0.00030 = 0.00045
	if res.CostUSD < 0.00044 || res.CostUSD > 0.00046 {
		t.Fatalf("expected cost ~0.00045, got %.8f", res.CostUSD)
	}
}

func TestRequestedModelAliasesAndRoutingProfiles(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	makeSrv := func(tag string, fail bool) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fail {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"message":"down"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"c","object":"chat.completion","created":1,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, tag, tag)
		}))
	}

	s1 := makeSrv("claude-sonnet", false)
	defer s1.Close()
	s2 := makeSrv("gpt-4o", false)
	defer s2.Close()
	s3 := makeSrv("gpt-4o-mini", false)
	defer s3.Close()

	p1, _ := database.CreateProvider("Anthropic", "openai", s1.URL+"/v1", "k", nil, true)
	p2, _ := database.CreateProvider("OpenAI", "openai", s2.URL+"/v1", "k", nil, true)
	p3, _ := database.CreateProvider("OpenAI-Mini", "openai", s3.URL+"/v1", "k", nil, true)

	// Priority #1: claude-sonnet (expensive, slow)
	r1, _ := database.CreateRouteWithPricing(p1.ID, "claude-sonnet-4", "Claude Sonnet", 1, true, 0, []string{"text", "code"}, 3.0, 15.0)
	// Priority #2: gpt-4o (medium)
	r2, _ := database.CreateRouteWithPricing(p2.ID, "gpt-4o", "GPT-4o", 2, true, 0, []string{"text", "vision"}, 2.5, 10.0)
	// Priority #3: gpt-4o-mini (cheapest, fastest)
	r3, _ := database.CreateRouteWithPricing(p3.ID, "gpt-4o-mini", "GPT-4o Mini", 3, true, 0, []string{"text", "code"}, 0.15, 0.60)

	_ = database.RecordSpeedCheckResults([]db.SpeedCheckInput{
		{RouteID: r1.ID, LatencyMs: 400, Rank: 3, Success: true},
		{RouteID: r2.ID, LatencyMs: 250, Rank: 2, Success: true},
		{RouteID: r3.ID, LatencyMs: 80, Rank: 1, Success: true},
	})

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	// 1. Specific model name routes directly to r2 even though r1 is priority #1
	resModel, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "gpt-4o",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil || resModel.Route.ID != r2.ID {
		t.Fatalf("expected requested model gpt-4o -> r2 (%d), got err=%v res=%+v", r2.ID, err, resModel)
	}

	// 2. Built-in aliases: router-cheapest & router-fastest select r3
	resCheap, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-cheapest",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil || resCheap.Route.ID != r3.ID {
		t.Fatalf("expected router-cheapest -> r3 (%d), got err=%v res=%+v", r3.ID, err, resCheap)
	}

	resFast, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-fastest",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil || resFast.Route.ID != r3.ID {
		t.Fatalf("expected router-fastest -> r3 (%d), got err=%v res=%+v", r3.ID, err, resFast)
	}

	// 3. Custom RoutingProfile: "coding-pro" with route_ids=[r2, r1], strict=true
	if _, err := database.CreateRoutingProfile(db.RoutingProfile{
		Name:     "coding-pro",
		Strategy: "priority",
		RouteIDs: []int64{r2.ID, r1.ID},
		Strict:   true,
		Enabled:  true,
	}); err != nil {
		t.Fatalf("create profile: %v", err)
	}
	resProf, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "coding-pro",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil || resProf.Route.ID != r2.ID {
		t.Fatalf("expected coding-pro -> r2 (%d), got err=%v res=%+v", r2.ID, err, resProf)
	}

	// 4. Strict model routing rejects unknown model name
	s, _ := database.GetSettings()
	s.StrictModelRouting = true
	_, _ = database.UpdateSettings(*s)

	_, err = eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "nonexistent-model",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if !errors.Is(err, ErrNoMatchingModel) {
		t.Fatalf("expected ErrNoMatchingModel under strict_model_routing, got %v", err)
	}
}

func TestSmartErrorClassificationAndCooldowns(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var mode atomic.Int32 // 0=429, 1=400, 2=200
	var r1Hits atomic.Int32
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r1Hits.Add(1)
		switch mode.Load() {
		case 0:
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
		case 1:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid parameter"}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok-1"},"finish_reason":"stop"}]}`))
		}
	}))
	defer srv1.Close()

	var srv2Bad atomic.Bool
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if srv2Bad.Load() {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"bad schema"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c2","object":"chat.completion","created":1,"model":"m2","choices":[{"index":0,"message":{"role":"assistant","content":"ok-2"},"finish_reason":"stop"}]}`))
	}))
	defer srv2.Close()

	p1, _ := database.CreateProvider("P1", "openai", srv1.URL+"/v1", "k", nil, true)
	p2, _ := database.CreateProvider("P2", "openai", srv2.URL+"/v1", "k", nil, true)
	r1, _ := database.CreateRoute(p1.ID, "m1", "M1", 1, true)
	r2, _ := database.CreateRoute(p2.ID, "m2", "M2", 2, true)

	reg := providers.NewRegistry(5 * time.Second)
	eng := NewEngine(database, reg)

	// 1. 400 Bad Request on both routes -> returns ClientRequestError (400), NEVER marks routes failed
	mode.Store(1)
	srv2Bad.Store(true)
	_, err = eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "bad"}},
	})
	var ce *ClientRequestError
	if !errors.As(err, &ce) || ce.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected ClientRequestError 400, got %v", err)
	}
	r1Meta, _ := database.GetRouteMetadata(r1.ID, 60)
	r2Meta, _ := database.GetRouteMetadata(r2.ID, 60)
	if r1Meta.Status != "healthy" || r2Meta.Status != "healthy" || r1Meta.FailureCount != 0 {
		t.Fatalf("expected routes to remain healthy after 400, got r1=%+v r2=%+v", r1Meta, r2Meta)
	}

	// 2. 429 with Retry-After: 45 on r1 -> fails over to r2, puts r1 in cooldown (still healthy, not failed)
	mode.Store(0)
	srv2Bad.Store(false)
	res1, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi"}},
	})
	if err != nil || res1.Route.ID != r2.ID || res1.Attempts != 2 {
		t.Fatalf("expected failover to r2 on 429, got err=%v res=%+v", err, res1)
	}
	r1Meta, _ = database.GetRouteMetadata(r1.ID, 60)
	if r1Meta.Status != "healthy" || !r1Meta.IsCoolingDown || r1Meta.CooldownRemainingSec < 35 || r1Meta.LastErrorClass != "rate_limit" {
		t.Fatalf("expected r1 healthy + cooling down (~45s) + rate_limit, got %+v", r1Meta)
	}

	// 3. Next request skips cooling-down r1 completely (no extra hit to srv1, 1 attempt directly on r2)
	hitsBefore := r1Hits.Load()
	res2, err := eng.ExecuteChat(context.Background(), nil, providers.ChatCompletionRequest{
		Model:    "router-auto",
		Messages: []providers.ChatMessage{{Role: "user", Content: "hi again"}},
	})
	if err != nil || res2.Route.ID != r2.ID || res2.Attempts != 1 {
		t.Fatalf("expected direct 1-attempt hit to r2 while r1 cools down, got err=%v res=%+v", err, res2)
	}
	if r1Hits.Load() != hitsBefore {
		t.Fatalf("expected r1 not to be called during cooldown, hits went %d -> %d", hitsBefore, r1Hits.Load())
	}
}

package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"sprouter/internal/config"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

func TestAnthropicMessagesIngressSyncStreamToolsAndCountTokens(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	// Upstream 1: OpenAI-compatible backend handling tool calls & streaming with reasoning
	oaiUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"reasoning_content\":\"thinking...\"},\"finish_reason\":null}]}\n\n"))
			_, _ = w.Write([]byte("data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-4o\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"Hello Claude!\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":25,\"total_tokens\":125}}\n\n"))
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "chatcmpl-anth-1",
			"choices": []map[string]any{{
				"index": 0,
				"message": map[string]any{
					"role":    "assistant",
					"content": "Checking weather.",
					"tool_calls": []map[string]any{{
						"id":   "call_123",
						"type": "function",
						"function": map[string]any{
							"name":      "get_weather",
							"arguments": `{"city":"Tokyo"}`,
						},
					}},
				},
				"finish_reason": "tool_calls",
			}},
			"usage": map[string]any{"prompt_tokens": 500, "completion_tokens": 100, "total_tokens": 600},
		})
	}))
	defer oaiUp.Close()

	// Upstream 2: Anthropic-native backend verifying outbound tools & tool_result translation
	var seenToolResult bool
	anthUp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if msgs, ok := body["messages"].([]any); ok {
			for _, m := range msgs {
				if mm, ok := m.(map[string]any); ok {
					if arr, ok := mm["content"].([]any); ok {
						for _, blk := range arr {
							if bm, ok := blk.(map[string]any); ok && bm["type"] == "tool_result" {
								seenToolResult = true
							}
						}
					}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":          "msg_up_1",
			"model":       "claude-sonnet-4",
			"stop_reason": "end_turn",
			"content":     []map[string]any{{"type": "text", "text": "Tokyo is 22C."}},
			"usage":       map[string]any{"input_tokens": 200, "output_tokens": 10},
		})
	}))
	defer anthUp.Close()

	cfg := config.Load()
	reg := providers.NewRegistry(5 * time.Second)
	eng := router.NewEngine(database, reg)
	hw := router.NewHealthWorker(database, reg)
	srv := New(cfg, database, eng, hw, reg, fstest.MapFS{"index.html": {Data: []byte("<html></html>")}})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	admin := &http.Client{Jar: jar}
	signupRes, err := admin.Post(ts.URL+"/api/auth/signup", "application/json", strings.NewReader(`{"name":"Admin","email":"anth@example.com","password":"Password123!"}`))
	if err != nil || signupRes.StatusCode != http.StatusCreated {
		t.Fatalf("signup failed: err=%v res=%v", err, signupRes)
	}
	_ = signupRes.Body.Close()

	p1, _ := database.CreateProvider("OpenAI", "openai", oaiUp.URL+"/v1", "k1", nil, true)
	p2, _ := database.CreateProvider("Anthropic", "anthropic", anthUp.URL+"/v1", "k2", nil, true)
	_, _ = database.CreateRouteWithPricing(p1.ID, "gpt-4o", "GPT-4o", 1, true, 0, []string{"text", "tool_calling"}, 2.5, 10.0)
	_, _ = database.CreateRouteWithPricing(p2.ID, "claude-sonnet-4", "Claude 4", 2, true, 0, []string{"text", "tool_calling"}, 3.0, 15.0)

	kRes, _ := admin.Post(ts.URL+"/api/keys", "application/json", strings.NewReader(`{"name":"Claude Code"}`))
	var keyBody struct {
		SecretKey string `json:"secret_key"`
	}
	_ = json.NewDecoder(kRes.Body).Decode(&keyBody)
	_ = kRes.Body.Close()

	// 1. Unauthorized check returns Anthropic error format
	unauthRes, _ := http.Post(ts.URL+"/v1/messages", "application/json", strings.NewReader(`{"model":"router-auto","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`))
	unauthBody, _ := io.ReadAll(unauthRes.Body)
	_ = unauthRes.Body.Close()
	if unauthRes.StatusCode != http.StatusUnauthorized || !strings.Contains(string(unauthBody), "authentication_error") {
		t.Fatalf("expected 401 authentication_error, got %d body=%s", unauthRes.StatusCode, string(unauthBody))
	}

	// 2. Non-streaming tool call via /v1/messages -> OpenAI upstream -> Anthropic tool_use response
	req1, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages", strings.NewReader(`{
		"model": "router-auto",
		"max_tokens": 256,
		"system": "You are helpful.",
		"tools": [{"name":"get_weather","description":"Get weather","input_schema":{"type":"object","properties":{"city":{"type":"string"}}}}],
		"tool_choice": {"type":"auto"},
		"messages": [{"role":"user","content":"Weather in Tokyo?"}]
	}`))
	req1.Header.Set("x-api-key", keyBody.SecretKey)
	req1.Header.Set("anthropic-version", "2023-06-01")
	req1.Header.Set("Content-Type", "application/json")
	res1, err := http.DefaultClient.Do(req1)
	if err != nil || res1.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages sync failed: err=%v res=%v", err, res1)
	}
	var anthOut anthropicResponse
	_ = json.NewDecoder(res1.Body).Decode(&anthOut)
	_ = res1.Body.Close()
	if anthOut.Type != "message" || anthOut.StopReason != "tool_use" || len(anthOut.Content) != 2 {
		t.Fatalf("unexpected Anthropic response: %+v", anthOut)
	}
	if anthOut.Content[1]["type"] != "tool_use" || anthOut.Content[1]["name"] != "get_weather" {
		t.Fatalf("expected tool_use block, got %+v", anthOut.Content)
	}
	if res1.Header.Get("X-Router-Provider") != "OpenAI" || res1.Header.Get("X-Router-Cost-USD") == "" {
		t.Fatalf("expected X-Router headers, got %+v", res1.Header)
	}

	// 3. Streaming via /v1/messages emits Anthropic SSE events (thinking_delta + text_delta + usage)
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages", strings.NewReader(`{
		"model": "router-auto",
		"max_tokens": 256,
		"stream": true,
		"messages": [{"role":"user","content":"Stream please"}]
	}`))
	req2.Header.Set("x-api-key", keyBody.SecretKey)
	req2.Header.Set("Content-Type", "application/json")
	res2, err := http.DefaultClient.Do(req2)
	if err != nil || res2.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages stream failed: err=%v res=%v", err, res2)
	}
	sseBytes, _ := io.ReadAll(res2.Body)
	_ = res2.Body.Close()
	sseStr := string(sseBytes)
	for _, want := range []string{
		"event: message_start",
		"event: content_block_start",
		`"type":"thinking_delta"`,
		`"type":"text_delta"`,
		"Hello Claude!",
		"event: message_delta",
		"event: message_stop",
	} {
		if !strings.Contains(sseStr, want) {
			t.Fatalf("expected %q in Anthropic SSE stream:\n%s", want, sseStr)
		}
	}

	// 4. Multi-turn tool_use + tool_result routed specifically to claude-sonnet-4 (Anthropic upstream)
	req3, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages", strings.NewReader(`{
		"model": "claude-sonnet-4",
		"max_tokens": 256,
		"messages": [
			{"role":"user","content":"Weather in Tokyo?"},
			{"role":"assistant","content":[{"type":"tool_use","id":"call_123","name":"get_weather","input":{"city":"Tokyo"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_123","content":"22C sunny"}]}
		]
	}`))
	req3.Header.Set("x-api-key", keyBody.SecretKey)
	req3.Header.Set("Content-Type", "application/json")
	res3, err := http.DefaultClient.Do(req3)
	if err != nil || res3.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages claude-sonnet-4 failed: err=%v res=%v", err, res3)
	}
	_ = res3.Body.Close()
	if !seenToolResult || res3.Header.Get("X-Router-Provider") != "Anthropic" {
		t.Fatalf("expected Anthropic upstream to receive tool_result, seenToolResult=%v provider=%q", seenToolResult, res3.Header.Get("X-Router-Provider"))
	}

	// 5. POST /v1/messages/count_tokens
	ctReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/messages/count_tokens", strings.NewReader(`{
		"model": "router-auto",
		"system": "Be concise.",
		"messages": [{"role":"user","content":"Count these tokens please."}]
	}`))
	ctReq.Header.Set("x-api-key", keyBody.SecretKey)
	ctReq.Header.Set("Content-Type", "application/json")
	ctRes, err := http.DefaultClient.Do(ctReq)
	if err != nil || ctRes.StatusCode != http.StatusOK {
		t.Fatalf("count_tokens failed: err=%v res=%v", err, ctRes)
	}
	var ctOut struct {
		InputTokens int `json:"input_tokens"`
	}
	_ = json.NewDecoder(ctRes.Body).Decode(&ctOut)
	_ = ctRes.Body.Close()
	if ctOut.InputTokens <= 0 {
		t.Fatalf("expected positive input_tokens, got %+v", ctOut)
	}
}

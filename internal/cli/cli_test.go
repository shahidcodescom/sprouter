package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sprouter/internal/providers"
)

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunWithIO(args, nil, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestVersionAndHelp(t *testing.T) {
	code, out, _ := runCLI(t, "", "version")
	if code != 0 || !strings.Contains(out, "sprouter ") {
		t.Fatalf("unexpected version output: code=%d out=%q", code, out)
	}

	code, out, _ = runCLI(t, "", "--version", "--json")
	if code != 0 || !strings.Contains(out, `"version"`) {
		t.Fatalf("unexpected json version output: code=%d out=%q", code, out)
	}

	code, _, errOut := runCLI(t, "", "--help")
	if code != 0 || !strings.Contains(errOut, "Commands:") {
		t.Fatalf("unexpected help output: code=%d err=%q", code, errOut)
	}

	code, _, errOut = runCLI(t, "", "help", "route")
	if code != 0 || !strings.Contains(errOut, "speed-check") {
		t.Fatalf("unexpected route help output: code=%d err=%q", code, errOut)
	}

	code, _, _ = runCLI(t, "", "unknown-cmd")
	if code != 2 {
		t.Fatalf("expected exit 2 for unknown command, got %d", code)
	}
}

func TestConfigAndCapabilitiesAndPresets(t *testing.T) {
	tmp := t.TempDir()
	envPath := filepath.Join(tmp, "test.env")
	if err := os.WriteFile(envPath, []byte("SERVER_PORT=9999\nAPI_KEY_ENCRYPTION_KEY=supersecretkey123456\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, "", "--env-file", envPath, "--json", "config", "show")
	if code != 0 {
		t.Fatalf("config show failed: code=%d err=%s", code, errOut)
	}
	var cfgResp map[string]any
	if err := json.Unmarshal([]byte(out), &cfgResp); err != nil {
		t.Fatalf("parse config json: %v", err)
	}
	if cfgResp["port"] != "9999" {
		t.Fatalf("expected port 9999, got %v", cfgResp["port"])
	}
	if cfgResp["api_key_encryption_key"] == "supersecretkey123456" {
		t.Fatalf("expected masked encryption key by default")
	}

	code, out, errOut = runCLI(t, "", "--json", "capabilities", "list", "--category", "language")
	if code != 0 {
		t.Fatalf("capabilities list failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(out, `"japanese"`) || strings.Contains(out, `"vision"`) {
		t.Fatalf("expected only language capabilities, got %s", out)
	}

	code, out, errOut = runCLI(t, "", "--json", "provider", "presets")
	if code != 0 {
		t.Fatalf("provider presets failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(out, `"anthropic"`) || !strings.Contains(out, `"gemini"`) {
		t.Fatalf("expected presets in output: %s", out)
	}
}

func TestUserKeyProviderRouteSettingsLogsLifecycle(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "sprouter.db")
	encKey := "test-secret-key-32-bytes-minimum!"

	base := []string{"--db", dbPath, "--encryption-key", encKey}

	// 1. User CRUD
	code, out, errOut := runCLI(t, "", append(base, "user", "create", "--name", "Admin", "--email", "admin@example.com", "--password", "password123")...)
	if code != 0 || !strings.Contains(out, "role: admin") {
		t.Fatalf("user create failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "--json", "user", "list")...)
	if code != 0 || !strings.Contains(out, "admin@example.com") {
		t.Fatalf("user list failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, _, errOut = runCLI(t, "newpassword123\n", append(base, "user", "passwd", "--email", "admin@example.com", "--password-stdin")...)
	if code != 0 {
		t.Fatalf("user passwd failed: code=%d err=%s", code, errOut)
	}

	// 2. API Key lifecycle
	code, rawKey, errOut := runCLI(t, "", append(base, "key", "create", "--name", "CI Key", "-q")...)
	if code != 0 || !strings.HasPrefix(strings.TrimSpace(rawKey), "sk-gr-") {
		t.Fatalf("key create failed: code=%d out=%q err=%s", code, rawKey, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "--json", "key", "list")...)
	if code != 0 || !strings.Contains(out, "CI Key") {
		t.Fatalf("key list failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, _, errOut = runCLI(t, "", append(base, "key", "disable", "1")...)
	if code != 0 {
		t.Fatalf("key disable failed: %s", errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "key", "enable", "1")...)
	if code != 0 {
		t.Fatalf("key enable failed: %s", errOut)
	}

	// 3. Provider CRUD
	code, out, errOut = runCLI(t, "", append(base,
		"provider", "add", "--name", "OpenAI-Primary", "--type", "openai",
		"--api-key", "sk-upstream-1234", "--header", "X-Custom=abc", "--json")...)
	if code != 0 || !strings.Contains(out, `"https://api.openai.com/v1"`) {
		t.Fatalf("provider add failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base,
		"provider", "update", "OpenAI-Primary", "--enabled=false", "--header", "X-Two=2", "--json")...)
	if code != 0 || !strings.Contains(out, `"enabled": false`) {
		t.Fatalf("provider update failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "provider", "enable", "1")...)
	if code != 0 {
		t.Fatalf("provider enable failed: %s", errOut)
	}

	// 4. Route CRUD, capability/language tags, reorder, pin, ignore
	code, out, errOut = runCLI(t, "", append(base,
		"route", "add", "--provider", "OpenAI-Primary", "--model", "gpt-4o",
		"--capabilities", "text,vision", "--language", "it", "--timeout", "15s", "--json")...)
	if code != 0 || !strings.Contains(out, `"italian"`) || !strings.Contains(out, `"vision"`) {
		t.Fatalf("route add failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base,
		"route", "add", "--provider-id", "1", "--model", "gpt-4o-mini",
		"--capability", "text", "--language", "multilingual", "--json")...)
	if code != 0 {
		t.Fatalf("route add 2 failed: code=%d err=%s", code, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base,
		"route", "update", "2", "--add-capability", "code", "--remove-capability", "text", "--json")...)
	if code != 0 || !strings.Contains(out, `"code"`) || strings.Contains(out, `"text"`) {
		t.Fatalf("route update tags failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base,
		"route", "list", "--capability", "vision", "--language", "italian", "--json")...)
	if code != 0 || !strings.Contains(out, `"gpt-4o"`) || strings.Contains(out, `"gpt-4o-mini"`) {
		t.Fatalf("route list filter failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, _, errOut = runCLI(t, "", append(base, "route", "reorder", "2", "1")...)
	if code != 0 {
		t.Fatalf("route reorder failed: %s", errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "route", "pin", "2", "--json")...)
	if code != 0 || !strings.Contains(out, `"routing_mode": "pinned"`) {
		t.Fatalf("route pin failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", append(base, "route", "unpin", "--json")...)
	if code != 0 || !strings.Contains(out, `"routing_mode": "priority"`) {
		t.Fatalf("route unpin failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "route", "ignore", "1", "--duration", "30m", "--json")...)
	if code != 0 || !strings.Contains(out, `"is_ignored": true`) {
		t.Fatalf("route ignore failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", append(base, "route", "unignore", "1", "--json")...)
	if code != 0 || !strings.Contains(out, `"is_ignored": false`) {
		t.Fatalf("route unignore failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// 5. Settings
	code, out, errOut = runCLI(t, "", append(base,
		"settings", "set",
		"--auto-routing=true",
		"--speed-check-interval", "2m",
		"--health-check-interval", "45s",
		"--alert-threshold", "90s",
		"--request-timeout", "30s",
		"--log-retention", "7d",
		"--streaming=false",
		"--auth-rate-limit-max", "20",
		"--auth-rate-limit-window", "120s",
		"--response-cache=true",
		"--response-cache-ttl", "10m",
		"--json")...)
	if code != 0 {
		t.Fatalf("settings set failed: code=%d err=%s", code, errOut)
	}
	if !strings.Contains(out, `"auto_routing_enabled": true`) ||
		!strings.Contains(out, `"speed_check_interval_sec": 120`) ||
		!strings.Contains(out, `"log_retention_sec": 604800`) ||
		!strings.Contains(out, `"streaming_enabled": false`) ||
		!strings.Contains(out, `"response_cache_enabled": true`) ||
		!strings.Contains(out, `"response_cache_ttl_sec": 600`) {
		t.Fatalf("unexpected settings output: %s", out)
	}

	// 6. Status, Health, Models, Logs
	code, out, errOut = runCLI(t, "", append(base, "status", "--events", "--speed-checks")...)
	if code != 0 || !strings.Contains(out, "Sprouter Status") {
		t.Fatalf("status failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "health", "--strict", "--json")...)
	if code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("health strict failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "models", "--json")...)
	if code != 0 || !strings.Contains(out, `"router-auto"`) || !strings.Contains(out, `"gpt-4o"`) {
		t.Fatalf("models failed: code=%d out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runCLI(t, "", append(base, "logs", "clear", "--yes", "--json")...)
	if code != 0 || !strings.Contains(out, `"deleted_logs"`) {
		t.Fatalf("logs clear failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// Delete tests
	code, _, errOut = runCLI(t, "", append(base, "route", "delete", "2")...)
	if code != 0 {
		t.Fatalf("route delete failed: %s", errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "key", "delete", "1")...)
	if code != 0 {
		t.Fatalf("key delete failed: %s", errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "provider", "delete", "1")...)
	if code != 0 {
		t.Fatalf("provider delete failed: %s", errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "user", "delete", "--email", "admin@example.com")...)
	if code != 0 {
		t.Fatalf("user delete failed: %s", errOut)
	}
}

func TestChatProbeSpeedCheckAndRemoteWithMockUpstream(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"mock-gpt-1","owned_by":"mock"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			var req providers.ChatCompletionRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.Header().Set("Content-Type", "application/json")
			if req.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"streamed ok\"}}]}\n\n")
				_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
				return
			}
			_ = json.NewEncoder(w).Encode(providers.ChatCompletionResponse{
				ID:      "chatcmpl-1",
				Object:  "chat.completion",
				Created: 1700000000,
				Model:   req.Model,
				Choices: []providers.ChatChoice{{
					Index:        0,
					Message:      providers.ChatMessage{Role: "assistant", Content: "mock reply"},
					FinishReason: "stop",
				}},
				Usage: &providers.Usage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/healthz":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "sprouter.db")
	imgPath := filepath.Join(tmp, "pic.png")
	if err := os.WriteFile(imgPath, []byte("fake-png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"--db", dbPath, "--encryption-key", "0123456789abcdef0123456789abcdef"}

	code, _, errOut := runCLI(t, "", append(base, "provider", "add", "--name", "Mock", "--type", "openai", "--base-url", mock.URL+"/v1", "--api-key", "sk-mock")...)
	if code != 0 {
		t.Fatalf("provider add failed: %s", errOut)
	}
	code, out, errOut := runCLI(t, "", append(base, "provider", "models", "1", "--json")...)
	if code != 0 || !strings.Contains(out, `"mock-gpt-1"`) {
		t.Fatalf("provider models failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, _, errOut = runCLI(t, "", append(base, "route", "add", "--provider", "Mock", "--model", "mock-gpt-1", "--capabilities", "text,vision")...)
	if code != 0 {
		t.Fatalf("route add failed: %s", errOut)
	}

	// Probe & speed-check
	code, out, errOut = runCLI(t, "", append(base, "route", "probe", "1", "--json")...)
	if code != 0 || !strings.Contains(out, `"healthy": true`) {
		t.Fatalf("route probe failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut = runCLI(t, "", append(base, "route", "speed-check", "--json")...)
	if code != 0 || !strings.Contains(out, `"checked": 1`) {
		t.Fatalf("route speed-check failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// Chat non-streaming + multimodal image + verbose
	code, out, errOut = runCLI(t, "", append(base, "chat", "hello world", "--image", imgPath, "--capability", "auto", "-v")...)
	if code != 0 || strings.TrimSpace(out) != "mock reply" || !strings.Contains(errOut, "provider=Mock") {
		t.Fatalf("chat failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Chat streaming
	code, out, errOut = runCLI(t, "", append(base, "chat", "--stream", "hello")...)
	if code != 0 || strings.TrimSpace(out) != "streamed ok" {
		t.Fatalf("chat stream failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Remote healthz check
	code, out, errOut = runCLI(t, "", "health", "--url", mock.URL, "--json")
	if code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatalf("remote health failed: code=%d out=%s err=%s", code, out, errOut)
	}

	// Remote chat
	code, out, errOut = runCLI(t, "", "chat", "--url", mock.URL, "--api-key", "sk-gr-test", "--stream", "hi")
	if code != 0 || strings.TrimSpace(out) != "streamed ok" {
		t.Fatalf("remote chat stream failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Interactive REPL chat
	code, out, errOut = runCLI(t, "hello\n/model mock-gpt-1\nhi again\n/exit\n", append(base, "chat", "--interactive")...)
	if code != 0 || strings.Count(out, "mock reply") != 2 {
		t.Fatalf("interactive chat failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Logs requests should have recorded local chat calls
	code, out, errOut = runCLI(t, "", append(base, "logs", "requests", "--json")...)
	if code != 0 || !strings.Contains(out, `"mock-gpt-1"`) {
		t.Fatalf("logs requests failed: code=%d out=%s err=%s", code, out, errOut)
	}
}

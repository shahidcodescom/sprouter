package router

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

func TestWebhookFormattingAndHealthTriggers(t *testing.T) {
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	var mu sync.Mutex
	var events []WebhookPayload
	webhookCh := make(chan WebhookPayload, 8)
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var p WebhookPayload
		_ = json.Unmarshal(body, &p)
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
		webhookCh <- p
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	// Configure webhook and low alert threshold
	s, _ := database.GetSettings()
	s.AlertThresholdSec = 5
	s.WebhookURL = hookSrv.URL
	s.WebhookEvents = []string{"outage", "recovered", "budget"}
	if _, err := database.UpdateSettings(*s); err != nil {
		t.Fatalf("update settings: %v", err)
	}

	var failUpstream atomic.Bool
	failUpstream.Store(true)
	upSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failUpstream.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"message":"down"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"c1","object":"chat.completion","created":1,"model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer upSrv.Close()

	p, _ := database.CreateProvider("TestProv", "openai", upSrv.URL+"/v1", "k", nil, true)
	rt, _ := database.CreateRoute(p.ID, "m1", "M1", 1, true)

	// Mark failed and backdate failed_at past alert_threshold_sec
	_ = database.MarkRouteFailed(rt.ID, "503 unavailable", "raw", false)
	_, _ = database.Conn.Exec(`UPDATE routes SET failed_at = datetime('now', '-30 seconds') WHERE id = ?`, rt.ID)
	database.InvalidateRoutesCache()

	reg := providers.NewRegistry(5 * time.Second)
	hw := NewHealthWorker(database, reg)

	// First ProbeAllFailed: probe fails, route is alerting -> sends outage webhook once
	hw.ProbeAllFailed(context.Background())
	select {
	case ev := <-webhookCh:
		if ev.Event != "outage" || ev.RouteID != rt.ID {
			t.Fatalf("expected outage webhook for route #%d, got %+v", rt.ID, ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for outage webhook")
	}

	// Second ProbeAllFailed while still down: must NOT duplicate outage webhook
	hw.ProbeAllFailed(context.Background())
	select {
	case extra := <-webhookCh:
		t.Fatalf("did not expect duplicate outage webhook, got %+v", extra)
	case <-time.After(250 * time.Millisecond):
	}

	// Bring upstream back online -> ProbeAllFailed triggers recovered webhook
	failUpstream.Store(false)
	hw.ProbeAllFailed(context.Background())
	select {
	case ev := <-webhookCh:
		if ev.Event != "recovered" || ev.RouteID != rt.ID {
			t.Fatalf("expected recovered webhook for route #%d, got %+v", rt.ID, ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for recovered webhook")
	}

	// Verify Slack/Discord formatting helpers
	slackBody, err := formatWebhookBody("https://hooks.slack.com/services/T00/B00/XXX", WebhookPayload{Title: "T", Message: "M"})
	if err != nil || string(slackBody) != `{"text":"*T*\nM"}` {
		t.Fatalf("unexpected slack body: %s err=%v", string(slackBody), err)
	}
	discBody, err := formatWebhookBody("https://discord.com/api/webhooks/123/abc", WebhookPayload{Title: "T", Message: "M"})
	if err != nil || string(discBody) != `{"content":"**T**\nM"}` {
		t.Fatalf("unexpected discord body: %s err=%v", string(discBody), err)
	}
}

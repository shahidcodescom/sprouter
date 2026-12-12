package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"sprouter/internal/db"
)

type WebhookPayload struct {
	Event        string `json:"event"`
	Title        string `json:"title"`
	Message      string `json:"message"`
	RouteID      int64  `json:"route_id,omitempty"`
	ProviderName string `json:"provider_name,omitempty"`
	ModelName    string `json:"model_name,omitempty"`
	Timestamp    string `json:"timestamp"`
}

// WebhookNotifier dispatches Slack, Discord, or generic JSON webhook alerts.
type WebhookNotifier struct {
	DB     *db.DB
	Client *http.Client

	mu       sync.Mutex
	lastSent map[string]time.Time
}

func NewWebhookNotifier(database *db.DB) *WebhookNotifier {
	return &WebhookNotifier{
		DB:       database,
		Client:   &http.Client{Timeout: 8 * time.Second},
		lastSent: make(map[string]time.Time),
	}
}

func formatWebhookBody(webhookURL string, p WebhookPayload) ([]byte, error) {
	lower := strings.ToLower(webhookURL)
	summary := fmt.Sprintf("*%s*\n%s", p.Title, p.Message)
	if strings.Contains(lower, "hooks.slack.com") {
		return json.Marshal(map[string]any{"text": summary})
	}
	if strings.Contains(lower, "discord.com/api/webhooks") || strings.Contains(lower, "discordapp.com/api/webhooks") {
		discordMsg := fmt.Sprintf("**%s**\n%s", p.Title, p.Message)
		return json.Marshal(map[string]any{"content": discordMsg})
	}
	return json.Marshal(p)
}

func ValidateWebhookURL(raw string) (string, error) {
	u := strings.TrimSpace(raw)
	if u == "" {
		return "", errors.New("webhook_url is empty")
	}
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("webhook_url must be a valid http:// or https:// URL")
	}
	return u, nil
}

func (n *WebhookNotifier) SendDirect(ctx context.Context, webhookURL string, p WebhookPayload) error {
	cleanURL, err := ValidateWebhookURL(webhookURL)
	if err != nil {
		return err
	}
	if p.Timestamp == "" {
		p.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	body, err := formatWebhookBody(cleanURL, p)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cleanURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Sprouter-Webhook/1.0")

	resp, err := n.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func (n *WebhookNotifier) shouldSend(eventType, dedupeKey string, cooldown time.Duration) (string, bool) {
	if n == nil || n.DB == nil {
		return "", false
	}
	settings, err := n.DB.GetSettings()
	if err != nil || strings.TrimSpace(settings.WebhookURL) == "" {
		return "", false
	}
	enabled := false
	for _, ev := range settings.WebhookEvents {
		if strings.EqualFold(ev, eventType) {
			enabled = true
			break
		}
	}
	if !enabled {
		return "", false
	}
	if cooldown > 0 && dedupeKey != "" {
		now := time.Now().UTC()
		n.mu.Lock()
		if last, ok := n.lastSent[dedupeKey]; ok && now.Sub(last) < cooldown {
			n.mu.Unlock()
			return "", false
		}
		n.lastSent[dedupeKey] = now
		n.mu.Unlock()
	}
	return settings.WebhookURL, true
}

func (n *WebhookNotifier) notifyAsync(eventType, dedupeKey string, cooldown time.Duration, p WebhookPayload) {
	targetURL, ok := n.shouldSend(eventType, dedupeKey, cooldown)
	if !ok {
		return
	}
	p.Event = eventType
	if p.Timestamp == "" {
		p.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := n.SendDirect(ctx, targetURL, p); err != nil {
			log.Printf("[webhook] failed delivering %s event: %v", eventType, err)
		}
	}()
}

func (n *WebhookNotifier) NotifyOutage(rt db.Route) {
	n.notifyAsync("outage", "", 0, WebhookPayload{
		Title:        fmt.Sprintf("Sprouter Outage Alert: %s / %s", rt.ProviderName, rt.ModelName),
		Message:      fmt.Sprintf("Route #%d has been unavailable for %ds. Last error: %s", rt.ID, rt.DownSeconds, rt.LastError),
		RouteID:      rt.ID,
		ProviderName: rt.ProviderName,
		ModelName:    rt.ModelName,
	})
}

func (n *WebhookNotifier) NotifyRecovered(rt db.Route, latencyMs int64) {
	n.notifyAsync("recovered", "", 0, WebhookPayload{
		Title:        fmt.Sprintf("Sprouter Route Recovered: %s / %s", rt.ProviderName, rt.ModelName),
		Message:      fmt.Sprintf("Route #%d passed health check (%dms) and is back in the active pool.", rt.ID, latencyMs),
		RouteID:      rt.ID,
		ProviderName: rt.ProviderName,
		ModelName:    rt.ModelName,
	})
}

func (n *WebhookNotifier) NotifyBudgetExceeded(dedupeKey, title, msg string) {
	n.notifyAsync("budget", dedupeKey, 15*time.Minute, WebhookPayload{
		Title:   title,
		Message: msg,
	})
}

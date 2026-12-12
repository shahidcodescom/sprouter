package router

import (
	"context"
	"log"
	"sync"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

type HealthWorker struct {
	DB       *db.DB
	Registry *providers.Registry
	Cleaner  *LogCleaner
	Speed    *SpeedChecker
	Webhook  *WebhookNotifier

	mu      sync.Mutex
	running bool
	stopCh  chan struct{}
	wakeCh  chan struct{}
}

func NewHealthWorker(database *db.DB, reg *providers.Registry) *HealthWorker {
	return &HealthWorker{
		DB:       database,
		Registry: reg,
		Cleaner:  NewLogCleaner(database),
		Speed:    NewSpeedChecker(database, reg),
		Webhook:  NewWebhookNotifier(database),
		stopCh:   make(chan struct{}),
		wakeCh:   make(chan struct{}, 1),
	}
}

func (w *HealthWorker) Start(ctx context.Context) {
	if w.Cleaner != nil {
		w.Cleaner.Start(ctx)
	}
	if w.Speed != nil {
		w.Speed.Start(ctx)
	}
	go func() {
		for {
			interval := 30 * time.Second
			if settings, err := w.DB.GetSettings(); err == nil && settings.HealthCheckIntervalSec >= 5 {
				interval = time.Duration(settings.HealthCheckIntervalSec) * time.Second
			}

			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-w.stopCh:
				timer.Stop()
				return
			case <-w.wakeCh:
				timer.Stop()
				// Settings changed (e.g. interval updated); loop immediately to pick up new interval
				continue
			case <-timer.C:
				w.ProbeAllFailed(ctx)
			}
		}
	}()
}

func (w *HealthWorker) NotifyConfigChanged() {
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
	if w.Cleaner != nil {
		w.Cleaner.NotifyConfigChanged()
	}
	if w.Speed != nil {
		w.Speed.NotifyConfigChanged()
	}
}

func (w *HealthWorker) Stop() {
	close(w.stopCh)
	if w.Cleaner != nil {
		w.Cleaner.Stop()
	}
	if w.Speed != nil {
		w.Speed.Stop()
	}
}

func (w *HealthWorker) ProbeAllFailed(ctx context.Context) int {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return 0
	}
	w.running = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.running = false
		w.mu.Unlock()
	}()

	settings, err := w.DB.GetSettings()
	if err != nil {
		return 0
	}
	routes, err := w.DB.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		return 0
	}

	probed := 0
	for _, r := range routes {
		if !r.Enabled || !r.ProviderEnabled || r.Status != "failed" || r.IsIgnored {
			continue
		}
		probed++
		_ = w.ProbeRoute(ctx, r.ID)
	}
	if w.Webhook != nil {
		if updatedRoutes, rErr := w.DB.ListRoutesMetadata(settings.AlertThresholdSec); rErr == nil {
			for _, r := range updatedRoutes {
				if r.IsAlerting && !r.AlertNotified {
					w.Webhook.NotifyOutage(r)
					_ = w.DB.MarkRouteAlertNotified(r.ID)
				}
			}
		}
	}
	return probed
}

func (w *HealthWorker) ProbeRoute(ctx context.Context, routeID int64) error {
	settings, err := w.DB.GetSettings()
	if err != nil {
		return err
	}
	r, err := w.DB.GetRoute(routeID, settings.AlertThresholdSec)
	if err != nil {
		return err
	}

	timeout := time.Duration(settings.RequestTimeoutSec) * time.Second
	if timeout <= 0 || timeout > 25*time.Second {
		timeout = 20 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	maxTok := 1
	probeReq := providers.ChatCompletionRequest{
		Model: r.ModelName,
		Messages: []providers.ChatMessage{
			{Role: "user", Content: "hi"},
		},
		MaxTokens: &maxTok,
	}

	t0 := time.Now()
	adapter := w.Registry.AdapterFor(r.ProviderType)
	_, callErr := adapter.Chat(probeCtx, providerConfigForRoute(*r), probeReq)
	latMs := time.Since(t0).Milliseconds()

	if callErr != nil {
		_, msg, raw := extractErrDetails(callErr)
		_ = w.DB.MarkRouteFailed(r.ID, msg, raw, true)
		log.Printf("[healthcheck] route #%d (%s / %s) still failing: %s", r.ID, r.ProviderName, r.ModelName, msg)
		return callErr
	}

	_ = w.DB.MarkRouteHealthy(r.ID, latMs, true)
	if r.Status == "failed" && w.Webhook != nil {
		w.Webhook.NotifyRecovered(*r, latMs)
	}
	log.Printf("[healthcheck] route #%d (%s / %s) recovered (%dms)", r.ID, r.ProviderName, r.ModelName, latMs)
	return nil
}

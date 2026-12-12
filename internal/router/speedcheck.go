package router

import (
	"context"
	"log"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

// SpeedChecker periodically probes all enabled models when auto-routing is enabled,
// ranks them by response time, and persists rankings in the database.
type SpeedChecker struct {
	DB       *db.DB
	Registry *providers.Registry

	runMu    sync.Mutex
	inFlight atomic.Bool
	stopCh   chan struct{}
	wakeCh   chan struct{}
}

func NewSpeedChecker(database *db.DB, reg *providers.Registry) *SpeedChecker {
	return &SpeedChecker{
		DB:       database,
		Registry: reg,
		stopCh:   make(chan struct{}),
		wakeCh:   make(chan struct{}, 1),
	}
}

func (s *SpeedChecker) Start(ctx context.Context) {
	go func() {
		wasEnabled := false
		if settings, err := s.DB.GetSettings(); err == nil && settings.AutoRoutingEnabled {
			wasEnabled = true
			_, _ = s.TryRunSpeedCheck(ctx)
		}

		for {
			settings, err := s.DB.GetSettings()
			enabled := err == nil && settings.AutoRoutingEnabled
			if !enabled {
				wasEnabled = false
				select {
				case <-ctx.Done():
					return
				case <-s.stopCh:
					return
				case <-s.wakeCh:
					continue
				}
			}

			if !wasEnabled {
				wasEnabled = true
				_, _ = s.TryRunSpeedCheck(ctx)
			}

			interval := 60 * time.Second
			if settings.SpeedCheckIntervalSec >= 5 {
				interval = time.Duration(settings.SpeedCheckIntervalSec) * time.Second
			}

			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-s.stopCh:
				timer.Stop()
				return
			case <-s.wakeCh:
				timer.Stop()
				continue
			case <-timer.C:
				_, _ = s.TryRunSpeedCheck(ctx)
			}
		}
	}()
}

func (s *SpeedChecker) NotifyConfigChanged() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *SpeedChecker) Stop() {
	close(s.stopCh)
}

type speedProbeResult struct {
	route     db.Route
	duration  time.Duration
	latencyMs int64
	err       error
}

// TryRunSpeedCheck skips if a speed check is already in flight (used by periodic ticks).
func (s *SpeedChecker) TryRunSpeedCheck(ctx context.Context) ([]db.SpeedCheckInput, error) {
	if s.inFlight.Load() {
		return nil, nil
	}
	return s.RunSpeedCheck(ctx)
}

// RunSpeedCheck probes all configured, enabled, non-ignored routes concurrently,
// ranks healthy models by response time, updates route health/latency/rank in DB,
// and records historical speed check entries.
func (s *SpeedChecker) RunSpeedCheck(ctx context.Context) ([]db.SpeedCheckInput, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	s.inFlight.Store(true)
	defer s.inFlight.Store(false)

	settings, err := s.DB.GetSettings()
	if err != nil {
		return nil, err
	}
	routes, err := s.DB.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		return nil, err
	}

	var targets []db.Route
	for _, r := range routes {
		if !r.Enabled || !r.ProviderEnabled || r.IsIgnored {
			continue
		}
		targets = append(targets, r)
	}

	if len(targets) == 0 {
		_ = s.DB.RecordSpeedCheckResults(nil)
		return nil, nil
	}

	results := make([]speedProbeResult, len(targets))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup

	for i, r := range targets {
		wg.Add(1)
		go func(idx int, rt db.Route) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			timeout := time.Duration(settings.RequestTimeoutSec) * time.Second
			if rt.TimeoutSec > 0 {
				timeout = time.Duration(rt.TimeoutSec) * time.Second
			}
			if timeout <= 0 || timeout > 25*time.Second {
				timeout = 20 * time.Second
			}
			probeCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()

			maxTok := 1
			probeReq := providers.ChatCompletionRequest{
				Model: rt.ModelName,
				Messages: []providers.ChatMessage{
					{Role: "user", Content: "hi"},
				},
				MaxTokens: &maxTok,
			}

			t0 := time.Now()
			if decErr := s.DB.DecryptRouteAPIKey(&rt); decErr != nil {
				results[idx] = speedProbeResult{
					route:     rt,
					duration:  time.Since(t0),
					latencyMs: time.Since(t0).Milliseconds(),
					err:       decErr,
				}
				return
			}
			adapter := s.Registry.AdapterFor(rt.ProviderType)
			_, callErr := adapter.Chat(probeCtx, providerConfigForRoute(rt), probeReq)
			elapsed := time.Since(t0)

			results[idx] = speedProbeResult{
				route:     rt,
				duration:  elapsed,
				latencyMs: elapsed.Milliseconds(),
				err:       callErr,
			}
		}(i, r)
	}
	wg.Wait()

	var okResults []speedProbeResult
	var failResults []speedProbeResult
	for _, res := range results {
		if res.err != nil {
			failResults = append(failResults, res)
		} else {
			okResults = append(okResults, res)
		}
	}

	// Sort successful models strictly by measured response duration (fastest first).
	// Tie-break deterministically by configured priority, then route ID.
	sort.Slice(okResults, func(i, j int) bool {
		if okResults[i].duration != okResults[j].duration {
			return okResults[i].duration < okResults[j].duration
		}
		if okResults[i].route.Priority != okResults[j].route.Priority {
			return okResults[i].route.Priority < okResults[j].route.Priority
		}
		return okResults[i].route.ID < okResults[j].route.ID
	})

	dbInputs := make([]db.SpeedCheckInput, 0, len(results))
	for i, res := range okResults {
		rank := i + 1
		_ = s.DB.MarkRouteHealthy(res.route.ID, res.latencyMs, true)
		dbInputs = append(dbInputs, db.SpeedCheckInput{
			RouteID:   res.route.ID,
			LatencyMs: res.latencyMs,
			Rank:      rank,
			Success:   true,
		})
	}

	for _, res := range failResults {
		_, msg, raw := extractErrDetails(res.err)
		_ = s.DB.MarkRouteFailed(res.route.ID, msg, raw, true)
		dbInputs = append(dbInputs, db.SpeedCheckInput{
			RouteID:      res.route.ID,
			LatencyMs:    res.latencyMs,
			Rank:         0,
			Success:      false,
			ErrorMessage: msg,
		})
	}

	if err := s.DB.RecordSpeedCheckResults(dbInputs); err != nil {
		return dbInputs, err
	}

	if len(okResults) > 0 {
		fastest := okResults[0]
		log.Printf("[speedcheck] benchmarked %d model(s) (%d healthy, %d failed); fastest: #1 %s / %s (%dms)",
			len(results), len(okResults), len(failResults), fastest.route.ProviderName, fastest.route.ModelName, fastest.latencyMs)
	} else {
		log.Printf("[speedcheck] benchmarked %d model(s); all failed", len(results))
	}
	return dbInputs, nil
}

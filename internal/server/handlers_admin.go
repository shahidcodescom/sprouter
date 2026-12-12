package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

func parsePathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	settings, err := s.DB.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, err := s.DB.GetDashboardStats(settings.AlertThresholdSec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	routes, err := s.DB.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	provList, err := s.DB.ListProviders()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	events, err := s.DB.ListHealthEvents(20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	speedChecks, err := s.DB.ListSpeedChecks(30)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	profiles, _ := s.DB.ListRoutingProfiles()

	alerts := make([]db.Route, 0)
	var activeRoute *db.Route
	candidates, _, candErr := s.Engine.SelectCandidates()
	if candErr == nil && len(candidates) > 0 {
		first := candidates[0]
		activeRoute = &first
	}
	for _, rt := range routes {
		if rt.IsAlerting {
			alerts = append(alerts, rt)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"stats":         stats,
		"routes":        routes,
		"providers":     provList,
		"settings":      settings,
		"alerts":        alerts,
		"active_route":  activeRoute,
		"health_events": events,
		"speed_checks":  speedChecks,
		"profiles":      profiles,
		"cache_stats": map[string]any{
			"response_cache": s.ResponseCache.Stats(),
			"models_cache":   s.ModelsCache.Stats(),
		},
		"runtime_config": map[string]any{
			"host":               s.Cfg.Host,
			"port":               s.Cfg.Port,
			"site_base_url":      s.Cfg.SiteBaseURL,
			"effective_base_url": s.Cfg.EffectiveBaseURL(),
			"secure_cookie":      s.Cfg.SecureCookie,
			"trust_proxy":        s.Cfg.TrustProxy,
		},
	})
}

func (s *Server) handleProviderPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"presets": providers.Presets()})
}

func (s *Server) handleCapabilityPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"capabilities": db.CapabilityPresets()})
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	list, err := s.DB.ListProviders()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": list})
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string            `json:"name"`
		Type         string            `json:"type"`
		BaseURL      string            `json:"base_url"`
		APIKey       string            `json:"api_key"`
		ExtraHeaders map[string]string `json:"extra_headers"`
		Enabled      *bool             `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Type = strings.TrimSpace(req.Type)
	req.BaseURL = strings.TrimSpace(req.BaseURL)
	if req.Name == "" || req.Type == "" || req.BaseURL == "" {
		writeError(w, http.StatusBadRequest, "name, type, and base_url are required")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	p, err := s.DB.CreateProvider(req.Name, req.Type, req.BaseURL, req.APIKey, req.ExtraHeaders, enabled)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"provider": p})
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider id")
		return
	}
	var req struct {
		Name         string            `json:"name"`
		Type         string            `json:"type"`
		BaseURL      string            `json:"base_url"`
		APIKey       *string           `json:"api_key"`
		ExtraHeaders map[string]string `json:"extra_headers"`
		Enabled      bool              `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Type = strings.TrimSpace(req.Type)
	req.BaseURL = strings.TrimSpace(req.BaseURL)
	if req.Name == "" || req.Type == "" || req.BaseURL == "" {
		writeError(w, http.StatusBadRequest, "name, type, and base_url are required")
		return
	}
	// If api_key is empty string in edit form, keep existing unless explicitly replaced
	if req.APIKey != nil && strings.TrimSpace(*req.APIKey) == "" {
		req.APIKey = nil
	}
	p, err := s.DB.UpdateProvider(id, req.Name, req.Type, req.BaseURL, req.APIKey, req.ExtraHeaders, req.Enabled)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateProviderCaches(id)
	writeJSON(w, http.StatusOK, map[string]any{"provider": p})
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider id")
		return
	}
	if err := s.DB.DeleteProvider(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.invalidateProviderCaches(id)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) invalidateProviderCaches(providerID int64) {
	prefix := fmt.Sprintf("%d:", providerID)
	s.ModelsCache.DeleteFunc(func(k string) bool {
		return strings.HasPrefix(k, prefix)
	})
	s.ResponseCache.Clear()
}

func (s *Server) handleProviderModels(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid provider id")
		return
	}
	p, err := s.DB.GetProvider(id)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "provider not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	refresh := r.URL.Query().Get("refresh")
	forceRefresh := refresh == "1" || strings.EqualFold(refresh, "true")
	cacheKey := fmt.Sprintf("%d:%s:%s:%s", p.ID, p.Type, p.BaseURL, auth.HashToken(p.APIKey))
	if !forceRefresh {
		if cached, ok := s.ModelsCache.Get(cacheKey); ok {
			cp := make([]providers.ModelInfo, len(cached))
			copy(cp, cached)
			w.Header().Set("X-Router-Cache", "HIT")
			writeJSON(w, http.StatusOK, map[string]any{
				"provider_id": p.ID,
				"models":      cp,
				"cached":      true,
			})
			return
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	cfg := providers.ProviderConfig{
		ProviderID:   p.ID,
		ProviderName: p.Name,
		ProviderType: p.Type,
		BaseURL:      p.BaseURL,
		APIKey:       p.APIKey,
		ExtraHeaders: p.ExtraHeaders,
	}
	models, err := s.Registry.AdapterFor(p.Type).ListModels(ctx, cfg)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if models == nil {
		models = make([]providers.ModelInfo, 0)
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	cp := make([]providers.ModelInfo, len(models))
	copy(cp, models)
	s.ModelsCache.Set(cacheKey, cp, int64(len(cp)*96+64), 5*time.Minute)

	w.Header().Set("X-Router-Cache", "MISS")
	writeJSON(w, http.StatusOK, map[string]any{
		"provider_id": p.ID,
		"models":      models,
		"cached":      false,
	})
}

func (s *Server) handleListRoutes(w http.ResponseWriter, r *http.Request) {
	settings, err := s.DB.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	routes, err := s.DB.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": routes})
}

func (s *Server) handleCreateRoute(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID      int64    `json:"provider_id"`
		ModelName       string   `json:"model_name"`
		DisplayName     string   `json:"display_name"`
		Priority        int      `json:"priority"`
		TimeoutSec      int      `json:"timeout_sec"`
		Capabilities    []string `json:"capabilities"`
		InputCostPer1M  float64  `json:"input_cost_per_1m"`
		OutputCostPer1M float64  `json:"output_cost_per_1m"`
		Enabled         *bool    `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.ModelName = strings.TrimSpace(req.ModelName)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.ProviderID <= 0 || req.ModelName == "" {
		writeError(w, http.StatusBadRequest, "provider_id and model_name are required")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	rt, err := s.DB.CreateRouteWithPricing(req.ProviderID, req.ModelName, req.DisplayName, req.Priority, enabled, req.TimeoutSec, req.Capabilities, req.InputCostPer1M, req.OutputCostPer1M)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusCreated, map[string]any{"route": rt})
}

func (s *Server) handleUpdateRoute(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	var req struct {
		ProviderID      int64     `json:"provider_id"`
		ModelName       string    `json:"model_name"`
		DisplayName     string    `json:"display_name"`
		Priority        int       `json:"priority"`
		TimeoutSec      int       `json:"timeout_sec"`
		Capabilities    *[]string `json:"capabilities"`
		InputCostPer1M  *float64  `json:"input_cost_per_1m"`
		OutputCostPer1M *float64  `json:"output_cost_per_1m"`
		Enabled         bool      `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.ModelName = strings.TrimSpace(req.ModelName)
	req.DisplayName = strings.TrimSpace(req.DisplayName)
	if req.ProviderID <= 0 || req.ModelName == "" {
		writeError(w, http.StatusBadRequest, "provider_id and model_name are required")
		return
	}
	rt, err := s.DB.UpdateRouteWithPricing(id, req.ProviderID, req.ModelName, req.DisplayName, req.Priority, req.Enabled, req.TimeoutSec, req.Capabilities, req.InputCostPer1M, req.OutputCostPer1M)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "route not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"route": rt})
}

func (s *Server) handleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	if err := s.DB.DeleteRoute(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "route not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleReorderRoutes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OrderedIDs []int64 `json:"ordered_ids"`
	}
	if err := decodeJSON(r, &req); err != nil || len(req.OrderedIDs) == 0 {
		writeError(w, http.StatusBadRequest, "ordered_ids is required")
		return
	}
	if err := s.DB.ReorderRoutes(req.OrderedIDs); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ResponseCache.Clear()
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, err := s.DB.ListRoutesMetadata(thresh)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": routes})
}

func (s *Server) handleProbeRoute(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	probeErr := s.Health.ProbeRoute(r.Context(), id)
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, getErr := s.DB.GetRouteMetadata(id, thresh)
	if getErr != nil {
		writeError(w, http.StatusNotFound, "route not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"route":   rt,
		"healthy": probeErr == nil,
		"error": func() string {
			if probeErr != nil {
				return probeErr.Error()
			}
			return ""
		}(),
	})
}

func (s *Server) handleProbeFailed(w http.ResponseWriter, r *http.Request) {
	probed := s.Health.ProbeAllFailed(context.Background())
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, _ := s.DB.ListRoutesMetadata(thresh)
	writeJSON(w, http.StatusOK, map[string]any{
		"probed": probed,
		"routes": routes,
	})
}

func (s *Server) handleRunSpeedCheck(w http.ResponseWriter, r *http.Request) {
	results, err := s.Health.Speed.RunSpeedCheck(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, _ := s.DB.ListRoutesMetadata(thresh)
	checks, _ := s.DB.ListSpeedChecks(30)
	writeJSON(w, http.StatusOK, map[string]any{
		"checked":      len(results),
		"routes":       routes,
		"speed_checks": checks,
	})
}

func (s *Server) handleListSpeedChecks(w http.ResponseWriter, r *http.Request) {
	checks, err := s.DB.ListSpeedChecks(50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"speed_checks": checks})
}

func (s *Server) handlePinRoute(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	var req struct {
		Mode string `json:"mode"` // "pinned" | "priority"
	}
	_ = decodeJSON(r, &req)

	settings, err := s.DB.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Mode == "priority" {
		settings.RoutingMode = "priority"
		settings.PinnedRouteID = nil
	} else {
		settings.RoutingMode = "pinned"
		settings.PinnedRouteID = &id
	}
	updated, err := s.DB.UpdateSettings(*settings)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"settings": updated})
}

func (s *Server) handleDismissAlert(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	if err := s.DB.DismissRouteAlert(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "route not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleIgnoreRoute(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid route id")
		return
	}
	var req struct {
		DurationSec int64 `json:"duration_sec"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.DB.SetRouteIgnore(id, req.DurationSec); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "route not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	rt, _ := s.DB.GetRouteMetadata(id, thresh)
	writeJSON(w, http.StatusOK, map[string]any{"route": rt})
}

func (s *Server) handleListKeys(w http.ResponseWriter, r *http.Request) {
	keys, err := s.DB.ListAPIKeys()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (s *Server) handleCreateKey(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		Name           string  `json:"name"`
		RPMLimit       int     `json:"rpm_limit"`
		TPMLimit       int     `json:"tpm_limit"`
		BudgetLimitUSD float64 `json:"budget_limit_usd"`
		BudgetPeriod   string  `json:"budget_period"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		req.Name = "Default Router Key"
	}
	rawKey, keyHash, err := auth.GenerateSecret("sk-gr-", 24)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	prefix := rawKey[:10] + "..." + rawKey[len(rawKey)-4:]
	k, err := s.DB.CreateAPIKeyWithLimits(u.ID, req.Name, prefix, keyHash, req.RPMLimit, req.TPMLimit, req.BudgetLimitUSD, req.BudgetPeriod)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"key":        k,
		"secret_key": rawKey,
	})
}

func (s *Server) handleUpdateKey(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	var req struct {
		Name           *string  `json:"name"`
		RPMLimit       *int     `json:"rpm_limit"`
		TPMLimit       *int     `json:"tpm_limit"`
		BudgetLimitUSD *float64 `json:"budget_limit_usd"`
		BudgetPeriod   *string  `json:"budget_period"`
		ResetSpend     bool     `json:"reset_spend"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		req.Name = &trimmed
	}
	k, err := s.DB.UpdateAPIKeyLimits(id, req.Name, req.RPMLimit, req.TPMLimit, req.BudgetLimitUSD, req.BudgetPeriod, req.ResetSpend)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "api key not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": k})
}

func (s *Server) handleToggleKey(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.DB.ToggleAPIKey(id, req.Enabled); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "api key not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid key id")
		return
	}
	if err := s.DB.DeleteAPIKey(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "api key not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListLogs(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = v
	}
	logs, err := s.DB.ListRequestLogs(limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleListHealthEvents(w http.ResponseWriter, r *http.Request) {
	events, err := s.DB.ListHealthEvents(50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleClearLogs(w http.ResponseWriter, r *http.Request) {
	ev, logs, err := s.DB.ClearAllLogsAndEvents()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted_events": ev,
		"deleted_logs":   logs,
	})
}

func (s *Server) handleCostsSummary(w http.ResponseWriter, r *http.Request) {
	days := 14
	if v, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && v > 0 {
		days = v
	}
	summary, err := s.DB.GetCostSummary(days)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"summary": summary})
}

func (s *Server) handlePricingPresets(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"presets": db.PricingPresets()})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	list, err := s.DB.ListRoutingProfiles()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profiles": list})
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name         string   `json:"name"`
		Description  string   `json:"description"`
		Strategy     string   `json:"strategy"`
		RouteIDs     []int64  `json:"route_ids"`
		Capabilities []string `json:"capabilities"`
		Languages    []string `json:"languages"`
		Strict       bool     `json:"strict"`
		Enabled      *bool    `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	prof, err := s.DB.CreateRoutingProfile(db.RoutingProfile{
		Name:         req.Name,
		Description:  req.Description,
		Strategy:     req.Strategy,
		RouteIDs:     req.RouteIDs,
		Capabilities: req.Capabilities,
		Languages:    req.Languages,
		Strict:       req.Strict,
		Enabled:      enabled,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusCreated, map[string]any{"profile": prof})
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile id")
		return
	}
	var req struct {
		Name         string   `json:"name"`
		Description  string   `json:"description"`
		Strategy     string   `json:"strategy"`
		RouteIDs     []int64  `json:"route_ids"`
		Capabilities []string `json:"capabilities"`
		Languages    []string `json:"languages"`
		Strict       bool     `json:"strict"`
		Enabled      bool     `json:"enabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	prof, err := s.DB.UpdateRoutingProfile(id, db.RoutingProfile{
		Name:         req.Name,
		Description:  req.Description,
		Strategy:     req.Strategy,
		RouteIDs:     req.RouteIDs,
		Capabilities: req.Capabilities,
		Languages:    req.Languages,
		Strict:       req.Strict,
		Enabled:      req.Enabled,
	})
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "routing profile not found")
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"profile": prof})
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid profile id")
		return
	}
	if err := s.DB.DeleteRoutingProfile(id); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "routing profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.DB.GetSettings()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req db.RouterSettings
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.WebhookURL) != "" {
		if _, err := router.ValidateWebhookURL(req.WebhookURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	updated, err := s.DB.UpdateSettings(req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.Health.NotifyConfigChanged()
	s.ResponseCache.Clear()
	writeJSON(w, http.StatusOK, map[string]any{"settings": updated})
}

func (s *Server) handleTestWebhook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		WebhookURL string `json:"webhook_url"`
	}
	_ = decodeJSON(r, &req)
	target := strings.TrimSpace(req.WebhookURL)
	if target == "" {
		if settings, err := s.DB.GetSettings(); err == nil {
			target = settings.WebhookURL
		}
	}
	if target == "" {
		writeError(w, http.StatusBadRequest, "webhook_url is required")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	err := s.Health.Webhook.SendDirect(ctx, target, router.WebhookPayload{
		Event:   "test",
		Title:   "Sprouter Webhook Test",
		Message: "Your Sprouter outage, recovery, and budget alerts are connected.",
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"response_cache": s.ResponseCache.Stats(),
		"models_cache":   s.ModelsCache.Stats(),
	})
}

func (s *Server) handleClearCaches(w http.ResponseWriter, r *http.Request) {
	s.ResponseCache.Clear()
	s.ModelsCache.Clear()
	s.DB.InvalidateAllCaches()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePlaygroundChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		providers.ChatCompletionRequest
		RouteID      *int64   `json:"route_id"`
		Capability   string   `json:"capability"`
		Capabilities []string `json:"capabilities"`
		UseCase      string   `json:"use_case"`
		Language     string   `json:"language"`
		Languages    []string `json:"languages"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid chat request")
		return
	}
	if req.Model == "" {
		req.Model = "router-auto"
	}
	reqCaps := extractRequestCapabilities(r, req.Capability, req.UseCase, req.Capabilities, req.ChatCompletionRequest)
	reqLangs := extractRequestLanguages(r, req.Language, req.Languages, req.ChatCompletionRequest)
	s.executeAndRespondChat(w, r, nil, req.RouteID, req.ChatCompletionRequest, reqCaps, reqLangs)
}

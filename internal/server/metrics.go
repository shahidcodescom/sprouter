package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

func promEscapeLabel(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	stats, err := s.DB.GetDashboardStats(thresh)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	routes, err := s.DB.ListRoutesMetadata(thresh)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var b strings.Builder
	b.Grow(2048)

	b.WriteString("# HELP sprouter_requests_total Total routed chat completion requests by outcome.\n")
	b.WriteString("# TYPE sprouter_requests_total counter\n")
	fmt.Fprintf(&b, "sprouter_requests_total{status=\"success\"} %d\n", stats.SuccessfulReqs)
	fmt.Fprintf(&b, "sprouter_requests_total{status=\"failed\"} %d\n", stats.FailedReqs)

	b.WriteString("# HELP sprouter_failovers_total Total requests recovered via fallback routes.\n")
	b.WriteString("# TYPE sprouter_failovers_total counter\n")
	fmt.Fprintf(&b, "sprouter_failovers_total %d\n", stats.FailoversTriggered)

	b.WriteString("# HELP sprouter_avg_latency_ms Mean successful completion latency in milliseconds.\n")
	b.WriteString("# TYPE sprouter_avg_latency_ms gauge\n")
	fmt.Fprintf(&b, "sprouter_avg_latency_ms %d\n", stats.AvgLatencyMs)

	b.WriteString("# HELP sprouter_tokens_total Total tokens processed across routed requests.\n")
	b.WriteString("# TYPE sprouter_tokens_total counter\n")
	fmt.Fprintf(&b, "sprouter_tokens_total{type=\"prompt\"} %d\n", stats.TotalPromptTokens)
	fmt.Fprintf(&b, "sprouter_tokens_total{type=\"completion\"} %d\n", stats.TotalCompletionTokens)

	b.WriteString("# HELP sprouter_cost_usd_total Cumulative upstream spend in USD.\n")
	b.WriteString("# TYPE sprouter_cost_usd_total counter\n")
	fmt.Fprintf(&b, "sprouter_cost_usd_total %.8f\n", stats.TotalCostUSD)

	b.WriteString("# HELP sprouter_saved_cost_usd_total Cumulative upstream spend avoided via response cache.\n")
	b.WriteString("# TYPE sprouter_saved_cost_usd_total counter\n")
	fmt.Fprintf(&b, "sprouter_saved_cost_usd_total %.8f\n", stats.SavedCostUSD)

	var healthyCnt, coolingCnt, failedCnt, disabledCnt int
	for _, rt := range routes {
		if !rt.Enabled || !rt.ProviderEnabled {
			disabledCnt++
		} else if rt.Status == "failed" {
			failedCnt++
		} else if rt.IsCoolingDown {
			coolingCnt++
		} else {
			healthyCnt++
		}
	}
	b.WriteString("# HELP sprouter_routes_pool Number of routes by health state.\n")
	b.WriteString("# TYPE sprouter_routes_pool gauge\n")
	fmt.Fprintf(&b, "sprouter_routes_pool{state=\"healthy\"} %d\n", healthyCnt)
	fmt.Fprintf(&b, "sprouter_routes_pool{state=\"cooling_down\"} %d\n", coolingCnt)
	fmt.Fprintf(&b, "sprouter_routes_pool{state=\"failed\"} %d\n", failedCnt)
	fmt.Fprintf(&b, "sprouter_routes_pool{state=\"disabled\"} %d\n", disabledCnt)

	b.WriteString("# HELP sprouter_active_alerts Number of currently alerting routes.\n")
	b.WriteString("# TYPE sprouter_active_alerts gauge\n")
	fmt.Fprintf(&b, "sprouter_active_alerts %d\n", stats.ActiveAlerts)

	if len(routes) > 0 {
		b.WriteString("# HELP sprouter_route_up Whether a route is enabled and healthy (1) or unavailable (0).\n")
		b.WriteString("# TYPE sprouter_route_up gauge\n")
		b.WriteString("# HELP sprouter_route_requests_total Total requests attempted per route.\n")
		b.WriteString("# TYPE sprouter_route_requests_total counter\n")
		b.WriteString("# HELP sprouter_route_failures_total Total failures recorded per route.\n")
		b.WriteString("# TYPE sprouter_route_failures_total counter\n")
		b.WriteString("# HELP sprouter_route_avg_latency_ms Moving average latency in ms per route.\n")
		b.WriteString("# TYPE sprouter_route_avg_latency_ms gauge\n")
		b.WriteString("# HELP sprouter_route_speed_latency_ms Latest speed-check benchmark latency in ms per route.\n")
		b.WriteString("# TYPE sprouter_route_speed_latency_ms gauge\n")
		for _, rt := range routes {
			rid := strconv.FormatInt(rt.ID, 10)
			prov := promEscapeLabel(rt.ProviderName)
			model := promEscapeLabel(rt.ModelName)
			labels := fmt.Sprintf("route_id=\"%s\",provider=\"%s\",model=\"%s\"", rid, prov, model)
			up := 0
			if rt.Enabled && rt.ProviderEnabled && rt.Status == "healthy" && !rt.IsCoolingDown {
				up = 1
			}
			fmt.Fprintf(&b, "sprouter_route_up{%s} %d\n", labels, up)
			fmt.Fprintf(&b, "sprouter_route_requests_total{%s} %d\n", labels, rt.TotalRequests)
			fmt.Fprintf(&b, "sprouter_route_failures_total{%s} %d\n", labels, rt.TotalFailures)
			fmt.Fprintf(&b, "sprouter_route_avg_latency_ms{%s} %d\n", labels, rt.AvgLatencyMs)
			fmt.Fprintf(&b, "sprouter_route_speed_latency_ms{%s} %d\n", labels, rt.SpeedLatencyMs)
		}
	}

	respStats := s.ResponseCache.Stats()
	modelsStats := s.ModelsCache.Stats()
	b.WriteString("# HELP sprouter_cache_hits_total In-memory LRU cache hits.\n")
	b.WriteString("# TYPE sprouter_cache_hits_total counter\n")
	fmt.Fprintf(&b, "sprouter_cache_hits_total{cache=\"response\"} %d\n", respStats.Hits)
	fmt.Fprintf(&b, "sprouter_cache_hits_total{cache=\"models\"} %d\n", modelsStats.Hits)

	b.WriteString("# HELP sprouter_cache_misses_total In-memory LRU cache misses.\n")
	b.WriteString("# TYPE sprouter_cache_misses_total counter\n")
	fmt.Fprintf(&b, "sprouter_cache_misses_total{cache=\"response\"} %d\n", respStats.Misses)
	fmt.Fprintf(&b, "sprouter_cache_misses_total{cache=\"models\"} %d\n", modelsStats.Misses)

	b.WriteString("# HELP sprouter_cache_entries Current entries in in-memory LRU caches.\n")
	b.WriteString("# TYPE sprouter_cache_entries gauge\n")
	fmt.Fprintf(&b, "sprouter_cache_entries{cache=\"response\"} %d\n", respStats.Entries)
	fmt.Fprintf(&b, "sprouter_cache_entries{cache=\"models\"} %d\n", modelsStats.Entries)

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

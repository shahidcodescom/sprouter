package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

var apiKeyQueryRe = regexp.MustCompile(`([?&]key=)[^&\s"']+`)

func sanitizeErrString(s string) string {
	return apiKeyQueryRe.ReplaceAllString(s, "${1}REDACTED")
}

var (
	ErrNoRoutesConfigured = errors.New("no enabled provider routes configured")
	ErrNoMatchingRoutes   = errors.New("no enabled routes match requested capabilities")
	ErrNoMatchingModel    = errors.New("no enabled routes match requested model")
	ErrAllRoutesFailed    = errors.New("all candidate routes failed")
)

// ClientRequestError indicates all tried routes rejected the request with a 4xx
// client error without poisoning route health.
type ClientRequestError struct {
	StatusCode int
	Message    string
}

func (e *ClientRequestError) Error() string {
	return e.Message
}

type Engine struct {
	DB       *db.DB
	Registry *providers.Registry
	mu       sync.RWMutex
}

func NewEngine(database *db.DB, reg *providers.Registry) *Engine {
	return &Engine{
		DB:       database,
		Registry: reg,
	}
}

type RouteResult struct {
	Response      *providers.ChatCompletionResponse
	Route         db.Route
	Attempts      int
	FallbackChain []db.FallbackAttempt
	LatencyMs     int64
	CostUSD       float64
}

type StreamResult struct {
	Stream                *providers.StreamHandle
	Route                 db.Route
	Attempts              int
	FallbackChain         []db.FallbackAttempt
	StartTime             time.Time
	RequestedCapabilities []string
}

type RouteOptions struct {
	PreferredRouteID *int64
	RequestedModel   string
	Capabilities     []string
	Languages        []string
}

// InferRequestCapabilities inspects an OpenAI-compatible request payload to
// deduce which model capabilities are needed when automatic detection is requested.
func InferRequestCapabilities(req providers.ChatCompletionRequest) []string {
	var inferred []string
	seen := map[string]bool{}
	add := func(capName string) {
		if !seen[capName] {
			seen[capName] = true
			inferred = append(inferred, capName)
		}
	}

	for _, msg := range req.Messages {
		for _, mediaCap := range providers.DetectContentMediaKinds(msg.Content) {
			add(mediaCap)
		}
	}

	if req.Tools != nil {
		switch t := req.Tools.(type) {
		case []any:
			if len(t) > 0 {
				add("tool_calling")
			}
		default:
			add("tool_calling")
		}
	}
	if req.ToolChoice != nil {
		if s, ok := req.ToolChoice.(string); !ok || strings.ToLower(strings.TrimSpace(s)) != "none" {
			add("tool_calling")
		}
	}

	if len(inferred) == 0 {
		add("text")
	}
	return inferred
}

// ResolveCapabilities normalizes explicit capability/use-case parameters and
// expands "auto" / "auto_detect" into inferred capabilities from the request.
func ResolveCapabilities(req providers.ChatCompletionRequest, explicit []string) []string {
	normalized := db.NormalizeCapabilities(explicit)
	if len(normalized) == 0 {
		return []string{}
	}
	var out []string
	for _, c := range normalized {
		if c == "auto" || c == "auto_detect" {
			out = append(out, InferRequestCapabilities(req)...)
			continue
		}
		out = append(out, c)
	}
	return db.NormalizeCapabilities(out)
}

// RouteSupportsCapabilities returns true when the route contains every required
// capability. A route classified as "multilingual" satisfies any language-specific
// capability requirement.
func RouteSupportsCapabilities(r db.Route, required []string) bool {
	return RouteSupportsRequirements(r, required, nil)
}

// RouteSupportsRequirements returns true when the route satisfies all required
// capabilities and all required languages. A route classified as "multilingual"
// satisfies any specific language requirement, while requiring "multilingual"
// itself demands an explicit "multilingual" classification.
func RouteSupportsRequirements(r db.Route, requiredCaps, requiredLangs []string) bool {
	if len(requiredCaps) == 0 && len(requiredLangs) == 0 {
		return true
	}
	if len(r.Capabilities) == 0 {
		return false
	}
	have := make(map[string]bool, len(r.Capabilities))
	for _, c := range r.Capabilities {
		have[c] = true
	}
	isMultilingual := have["multilingual"]
	for _, reqCap := range requiredCaps {
		if have[reqCap] {
			continue
		}
		if db.IsLanguageCapability(reqCap) && isMultilingual {
			continue
		}
		return false
	}
	for _, reqLang := range requiredLangs {
		if have[reqLang] {
			continue
		}
		if reqLang != "multilingual" && isMultilingual {
			continue
		}
		return false
	}
	return true
}

func mergeRequestedRequirements(caps, langs []string) []string {
	if len(caps) == 0 && len(langs) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(caps)+len(langs))
	seen := make(map[string]bool, len(caps)+len(langs))
	for _, c := range caps {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	for _, l := range langs {
		if l != "" && !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out
}

// SelectCandidates returns the ordered list of routes to try for a request.
// Healthy routes come first (skipping known-failed routes to prevent per-request retry delay).
// If all enabled routes are marked failed, returns all enabled routes as an emergency fallback.
func (e *Engine) SelectCandidates() ([]db.Route, *db.RouterSettings, error) {
	return e.SelectCandidatesWithOptions(RouteOptions{})
}

// SelectCandidatesWithPreferred returns all enabled routes ordered so healthy
// non-ignored routes run first (eliminating retry delay on normal requests),
// followed by previously-failed routes and finally ignored routes only if
// earlier candidates fail. This guarantees an API request only errors if every
// enabled configured model was tried and failed.
func (e *Engine) SelectCandidatesWithPreferred(preferredRouteID *int64) ([]db.Route, *db.RouterSettings, error) {
	return e.SelectCandidatesWithOptions(RouteOptions{PreferredRouteID: preferredRouteID})
}

func sortRoutesBySpeed(routes []db.Route) {
	sort.SliceStable(routes, func(i, j int) bool {
		a, b := routes[i], routes[j]
		aRanked := a.SpeedRank > 0
		bRanked := b.SpeedRank > 0
		if aRanked != bRanked {
			return aRanked
		}
		if aRanked && bRanked {
			if a.SpeedRank != b.SpeedRank {
				return a.SpeedRank < b.SpeedRank
			}
			if a.SpeedLatencyMs != b.SpeedLatencyMs {
				return a.SpeedLatencyMs < b.SpeedLatencyMs
			}
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		return a.ID < b.ID
	})
}

func sortRoutesByCheapest(routes []db.Route) {
	sort.SliceStable(routes, func(i, j int) bool {
		a, b := routes[i], routes[j]
		costA := a.InputCostPer1M + 2*a.OutputCostPer1M
		costB := b.InputCostPer1M + 2*b.OutputCostPer1M
		if costA != costB {
			return costA < costB
		}
		if a.Priority != b.Priority {
			return a.Priority < b.Priority
		}
		return a.ID < b.ID
	})
}

func appendTieredCandidates(dst, routes []db.Route) []db.Route {
	// Tier 1: Healthy, ready, non-ignored routes (fast path — skips failed and cooling-down routes)
	for _, r := range routes {
		if r.Status != "failed" && !r.IsIgnored && !r.IsCoolingDown {
			dst = append(dst, r)
		}
	}
	// Tier 2: Cooling-down routes (rate-limited; tried if all ready Tier 1 routes fail)
	for _, r := range routes {
		if r.Status != "failed" && !r.IsIgnored && r.IsCoolingDown {
			dst = append(dst, r)
		}
	}
	// Tier 3: Previously failed, non-ignored routes (only tried if all Tier 1+2 routes fail)
	for _, r := range routes {
		if r.Status == "failed" && !r.IsIgnored {
			dst = append(dst, r)
		}
	}
	// Tier 4: Ignored routes (last resort only if all non-ignored routes fail)
	for _, r := range routes {
		if r.IsIgnored {
			dst = append(dst, r)
		}
	}
	return dst
}

// SelectCandidatesWithOptions selects and orders candidate routes matching optional
// requested model/profile, capability requirements, and/or a preferred route override.
func (e *Engine) SelectCandidatesWithOptions(opts RouteOptions) ([]db.Route, *db.RouterSettings, error) {
	settings, err := e.DB.GetSettings()
	if err != nil {
		return nil, nil, err
	}
	allRoutes, err := e.DB.ListRoutesMetadata(settings.AlertThresholdSec)
	if err != nil {
		return nil, settings, err
	}

	reqModel := strings.TrimSpace(opts.RequestedModel)
	var activeProfile *db.RoutingProfile
	if opts.PreferredRouteID == nil && reqModel != "" {
		lowerModel := strings.ToLower(reqModel)
		if lowerModel != "router-auto" && lowerModel != "auto" && lowerModel != "router-fastest" && lowerModel != "router-cheapest" {
			if prof, pErr := e.DB.GetRoutingProfileByName(reqModel); pErr == nil && prof.Enabled {
				activeProfile = prof
			}
		}
	}

	reqCaps := db.NormalizeCapabilities(opts.Capabilities)
	reqLangs := db.NormalizeLanguages(opts.Languages)
	if activeProfile != nil {
		if len(activeProfile.Capabilities) > 0 {
			reqCaps = db.NormalizeCapabilities(append(append([]string{}, activeProfile.Capabilities...), reqCaps...))
		}
		if len(activeProfile.Languages) > 0 {
			reqLangs = db.NormalizeLanguages(append(append([]string{}, activeProfile.Languages...), reqLangs...))
		}
	}
	combinedReqs := mergeRequestedRequirements(reqCaps, reqLangs)

	var totalEnabled int
	var enabled []db.Route
	var preferred *db.Route
	for i := range allRoutes {
		r := allRoutes[i]
		if opts.PreferredRouteID != nil && *opts.PreferredRouteID > 0 && r.ID == *opts.PreferredRouteID {
			if r.ProviderEnabled {
				totalEnabled++
				if RouteSupportsRequirements(r, reqCaps, reqLangs) {
					cp := r
					preferred = &cp
				}
			}
			continue
		}
		if r.Enabled && r.ProviderEnabled {
			totalEnabled++
			if RouteSupportsRequirements(r, reqCaps, reqLangs) {
				enabled = append(enabled, r)
			}
		}
	}

	if totalEnabled == 0 {
		return nil, settings, ErrNoRoutesConfigured
	}
	if preferred == nil && len(enabled) == 0 {
		if len(combinedReqs) > 0 {
			return nil, settings, fmt.Errorf("%w: %s", ErrNoMatchingRoutes, strings.Join(combinedReqs, ", "))
		}
		return nil, settings, ErrNoRoutesConfigured
	}

	strategy := settings.RoutingMode
	if settings.AutoRoutingEnabled {
		strategy = "fastest"
	}
	if opts.PreferredRouteID == nil {
		switch strings.ToLower(reqModel) {
		case "router-fastest":
			strategy = "fastest"
		case "router-cheapest":
			strategy = "cheapest"
		}
	}

	applyStrategy := func(routes []db.Route, strat string, allowPin bool) []db.Route {
		switch strat {
		case "fastest":
			sortRoutesBySpeed(routes)
		case "cheapest":
			sortRoutesByCheapest(routes)
		default:
			if allowPin && preferred == nil && settings.RoutingMode == "pinned" && settings.PinnedRouteID != nil {
				pinnedIdx := -1
				for i, r := range routes {
					if r.ID == *settings.PinnedRouteID {
						pinnedIdx = i
						break
					}
				}
				if pinnedIdx > 0 {
					pinned := routes[pinnedIdx]
					reordered := make([]db.Route, 0, len(routes))
					reordered = append(reordered, pinned)
					reordered = append(reordered, routes[:pinnedIdx]...)
					reordered = append(reordered, routes[pinnedIdx+1:]...)
					routes = reordered
				}
			}
		}
		return routes
	}

	// Custom routing profile dispatch
	if activeProfile != nil {
		var profileRoutes []db.Route
		var fallbackRoutes []db.Route
		if len(activeProfile.RouteIDs) > 0 {
			byID := make(map[int64]db.Route, len(enabled))
			inProfile := make(map[int64]bool, len(activeProfile.RouteIDs))
			for _, r := range enabled {
				byID[r.ID] = r
			}
			for _, rid := range activeProfile.RouteIDs {
				if r, ok := byID[rid]; ok {
					profileRoutes = append(profileRoutes, r)
					inProfile[rid] = true
				}
			}
			for _, r := range enabled {
				if !inProfile[r.ID] {
					fallbackRoutes = append(fallbackRoutes, r)
				}
			}
		} else {
			profileRoutes = enabled
		}

		if activeProfile.Strategy == "fastest" || activeProfile.Strategy == "cheapest" {
			profileRoutes = applyStrategy(profileRoutes, activeProfile.Strategy, false)
		}
		if len(profileRoutes) == 0 && activeProfile.Strict {
			return nil, settings, fmt.Errorf("%w: %s", ErrNoMatchingModel, reqModel)
		}

		candidates := make([]db.Route, 0, len(enabled))
		candidates = appendTieredCandidates(candidates, profileRoutes)
		if !activeProfile.Strict && len(fallbackRoutes) > 0 {
			fallbackRoutes = applyStrategy(fallbackRoutes, strategy, false)
			candidates = appendTieredCandidates(candidates, fallbackRoutes)
		}
		return candidates, settings, nil
	}

	// Explicit requested model matching (when reqModel is a specific model name, not an alias)
	lowerModel := strings.ToLower(reqModel)
	isAlias := lowerModel == "" || lowerModel == "router-auto" || lowerModel == "auto" || lowerModel == "router-fastest" || lowerModel == "router-cheapest"
	if opts.PreferredRouteID == nil && !isAlias {
		var matched, others []db.Route
		for _, r := range enabled {
			if strings.EqualFold(r.ModelName, reqModel) || (r.DisplayName != "" && strings.EqualFold(r.DisplayName, reqModel)) {
				matched = append(matched, r)
			} else {
				others = append(others, r)
			}
		}
		if len(matched) > 0 {
			matched = applyStrategy(matched, strategy, false)
			candidates := make([]db.Route, 0, len(enabled))
			candidates = appendTieredCandidates(candidates, matched)
			if !settings.StrictModelRouting && len(others) > 0 {
				others = applyStrategy(others, strategy, false)
				candidates = appendTieredCandidates(candidates, others)
			}
			return candidates, settings, nil
		}
		if settings.StrictModelRouting {
			return nil, settings, fmt.Errorf("%w: %s", ErrNoMatchingModel, reqModel)
		}
	}

	enabled = applyStrategy(enabled, strategy, true)

	candidates := make([]db.Route, 0, len(enabled)+1)
	if preferred != nil {
		candidates = append(candidates, *preferred)
	}
	candidates = appendTieredCandidates(candidates, enabled)

	return candidates, settings, nil
}

func providerConfigForRoute(r db.Route) providers.ProviderConfig {
	return providers.ProviderConfig{
		ProviderID:   r.ProviderID,
		ProviderName: r.ProviderName,
		ProviderType: r.ProviderType,
		BaseURL:      r.ProviderBaseURL,
		APIKey:       r.ProviderAPIKey,
		ModelName:    r.ModelName,
		ExtraHeaders: r.ProviderHeaders,
	}
}

func extractErrDetails(err error) (int, string, string) {
	code, msg, raw, _ := extractErrDetailsWithRetry(err)
	return code, msg, raw
}

func extractErrDetailsWithRetry(err error) (int, string, string, int) {
	var pe *providers.ProviderError
	if errors.As(err, &pe) {
		code := pe.StatusCode
		if code == 0 {
			code = http.StatusBadGateway
		}
		return code, sanitizeErrString(pe.Message), sanitizeErrString(pe.RawResponse), pe.RetryAfterSec
	}
	clean := sanitizeErrString(err.Error())
	return http.StatusBadGateway, clean, clean, 0
}

func classifyUpstreamError(statusCode int, timedOut bool) string {
	if timedOut {
		return "timeout"
	}
	if statusCode == http.StatusTooManyRequests {
		return "rate_limit"
	}
	switch statusCode {
	case http.StatusBadRequest,
		http.StatusNotFound,
		http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType,
		http.StatusUnprocessableEntity:
		return "client_error"
	}
	return "provider_error"
}

func (e *Engine) recordCandidateFailure(candidate db.Route, callErr error, timedOut bool, timeout time.Duration, latMs int64, streaming bool) (db.FallbackAttempt, string) {
	code, msg, raw, retryAfterSec := extractErrDetailsWithRetry(callErr)
	if timedOut {
		code = http.StatusGatewayTimeout
		msg = fmt.Sprintf("fallback timeout: model did not respond within %s", timeout)
		if streaming {
			raw = fmt.Sprintf("HTTP 504 Gateway Timeout\nStreaming fallback timeout triggered after %dms waiting for first chunk (configured limit: %s)\nProvider: %s / %s", latMs, timeout, candidate.ProviderName, candidate.ModelName)
		} else {
			raw = fmt.Sprintf("HTTP 504 Gateway Timeout\nFallback timeout triggered after %dms (configured limit: %s)\nProvider: %s / %s", latMs, timeout, candidate.ProviderName, candidate.ModelName)
		}
	}
	errClass := classifyUpstreamError(code, timedOut)
	switch errClass {
	case "rate_limit":
		_ = e.DB.MarkRouteCooldown(candidate.ID, retryAfterSec, msg, raw)
	case "client_error":
		// Do not poison route health or fire outage alerts on client-caused 4xx payloads.
	default:
		_ = e.DB.MarkRouteFailedWithClass(candidate.ID, errClass, msg, raw, false)
	}
	return db.FallbackAttempt{
		RouteID:      candidate.ID,
		ProviderName: candidate.ProviderName,
		ProviderType: candidate.ProviderType,
		ModelName:    candidate.ModelName,
		Success:      false,
		StatusCode:   code,
		LatencyMs:    latMs,
		ErrorClass:   errClass,
		Error:        msg,
		RawResponse:  raw,
	}, errClass
}

func summarizeFailedChainError(chain []db.FallbackAttempt, lastErrMsg string) (int, error) {
	if len(chain) > 0 {
		allClient := true
		lastClientStatus := http.StatusBadRequest
		for _, att := range chain {
			if att.ErrorClass != "client_error" {
				allClient = false
				break
			}
			if att.StatusCode >= 400 && att.StatusCode < 500 {
				lastClientStatus = att.StatusCode
			}
		}
		if allClient {
			return lastClientStatus, &ClientRequestError{StatusCode: lastClientStatus, Message: lastErrMsg}
		}
	}
	return http.StatusBadGateway, fmt.Errorf("%w: %s", ErrAllRoutesFailed, lastErrMsg)
}

func (e *Engine) candidateTimeout(candidate db.Route, settings *db.RouterSettings) time.Duration {
	if candidate.TimeoutSec > 0 {
		return time.Duration(candidate.TimeoutSec) * time.Second
	}
	if settings != nil && settings.RequestTimeoutSec > 0 {
		return time.Duration(settings.RequestTimeoutSec) * time.Second
	}
	return 60 * time.Second
}

func (e *Engine) ExecuteChat(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest) (*RouteResult, error) {
	return e.ExecuteChatWithOptions(ctx, apiKeyID, req, RouteOptions{})
}

func (e *Engine) ExecuteRouteChat(ctx context.Context, apiKeyID *int64, routeID int64, req providers.ChatCompletionRequest) (*RouteResult, error) {
	return e.ExecuteChatWithOptions(ctx, apiKeyID, req, RouteOptions{PreferredRouteID: &routeID})
}

func (e *Engine) ExecuteChatWithOptions(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest, opts RouteOptions) (*RouteResult, error) {
	if opts.RequestedModel == "" {
		opts.RequestedModel = req.Model
	}
	opts.Capabilities = db.NormalizeCapabilities(opts.Capabilities)
	opts.Languages = db.NormalizeLanguages(opts.Languages)
	candidates, settings, err := e.SelectCandidatesWithOptions(opts)
	if err != nil {
		return nil, err
	}
	requestedReqs := mergeRequestedRequirements(opts.Capabilities, opts.Languages)
	return e.executeChatCandidates(ctx, apiKeyID, req, candidates, settings, requestedReqs)
}

func (e *Engine) executeChatCandidates(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest, candidates []db.Route, settings *db.RouterSettings, requestedCaps []string) (*RouteResult, error) {

	overallStart := time.Now()
	chain := make([]db.FallbackAttempt, 0, len(candidates))
	var lastErrMsg, lastRaw string

	for _, candidate := range candidates {
		if err := e.DB.DecryptRouteAPIKey(&candidate); err != nil {
			lastErrMsg = sanitizeErrString(err.Error())
			lastRaw = lastErrMsg
			continue
		}
		timeout := e.candidateTimeout(candidate, settings)
		attemptCtx, cancel := context.WithTimeout(ctx, timeout)
		t0 := time.Now()
		adapter := e.Registry.AdapterFor(candidate.ProviderType)
		resp, callErr := adapter.Chat(attemptCtx, providerConfigForRoute(candidate), req)
		latMs := time.Since(t0).Milliseconds()
		timedOut := errors.Is(attemptCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		cancel()

		if callErr != nil {
			attempt, _ := e.recordCandidateFailure(candidate, callErr, timedOut, timeout, latMs, false)
			lastErrMsg = attempt.Error
			lastRaw = attempt.RawResponse
			chain = append(chain, attempt)
			continue
		}

		_ = e.DB.MarkRouteHealthy(candidate.ID, latMs, false)
		chain = append(chain, db.FallbackAttempt{
			RouteID:      candidate.ID,
			ProviderName: candidate.ProviderName,
			ProviderType: candidate.ProviderType,
			ModelName:    candidate.ModelName,
			Success:      true,
			StatusCode:   http.StatusOK,
			LatencyMs:    latMs,
		})

		totalLat := time.Since(overallStart).Milliseconds()
		var promptTok, compTok int
		if resp.Usage != nil {
			promptTok = resp.Usage.PromptTokens
			compTok = resp.Usage.CompletionTokens
		}
		costUSD := db.CalculateTokenCost(candidate.InputCostPer1M, candidate.OutputCostPer1M, promptTok, compTok)
		if apiKeyID != nil {
			e.DB.RecordAPIKeyUsage(*apiKeyID, promptTok, compTok, costUSD)
		}
		routeID := candidate.ID
		_ = e.DB.InsertRequestLog(db.RequestLog{
			APIKeyID:              apiKeyID,
			RequestedModel:        req.Model,
			RequestedCapabilities: requestedCaps,
			RoutedRouteID:         &routeID,
			ProviderName:          candidate.ProviderName,
			ActualModel:           candidate.ModelName,
			StatusCode:            http.StatusOK,
			Success:               true,
			Attempts:              len(chain),
			FallbackChain:         chain,
			LatencyMs:             totalLat,
			PromptTokens:          promptTok,
			CompletionTokens:      compTok,
			CostUSD:               costUSD,
		})

		return &RouteResult{
			Response:      resp,
			Route:         candidate,
			Attempts:      len(chain),
			FallbackChain: chain,
			LatencyMs:     totalLat,
			CostUSD:       costUSD,
		}, nil
	}

	totalLat := time.Since(overallStart).Milliseconds()
	finalStatus, finalErr := summarizeFailedChainError(chain, lastErrMsg)
	_ = e.DB.InsertRequestLog(db.RequestLog{
		APIKeyID:              apiKeyID,
		RequestedModel:        req.Model,
		RequestedCapabilities: requestedCaps,
		StatusCode:            finalStatus,
		Success:               false,
		Attempts:              len(chain),
		FallbackChain:         chain,
		LatencyMs:             totalLat,
		ErrorMessage:          lastErrMsg,
		RawResponse:           lastRaw,
	})

	return nil, finalErr
}

func (e *Engine) ExecuteChatStream(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest) (*StreamResult, error) {
	return e.ExecuteChatStreamWithOptions(ctx, apiKeyID, req, RouteOptions{})
}

func (e *Engine) ExecuteRouteChatStream(ctx context.Context, apiKeyID *int64, routeID int64, req providers.ChatCompletionRequest) (*StreamResult, error) {
	return e.ExecuteChatStreamWithOptions(ctx, apiKeyID, req, RouteOptions{PreferredRouteID: &routeID})
}

func (e *Engine) ExecuteChatStreamWithOptions(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest, opts RouteOptions) (*StreamResult, error) {
	if opts.RequestedModel == "" {
		opts.RequestedModel = req.Model
	}
	opts.Capabilities = db.NormalizeCapabilities(opts.Capabilities)
	opts.Languages = db.NormalizeLanguages(opts.Languages)
	candidates, settings, err := e.SelectCandidatesWithOptions(opts)
	if err != nil {
		return nil, err
	}
	requestedReqs := mergeRequestedRequirements(opts.Capabilities, opts.Languages)
	return e.executeChatStreamCandidates(ctx, apiKeyID, req, candidates, settings, requestedReqs)
}

func (e *Engine) executeChatStreamCandidates(ctx context.Context, apiKeyID *int64, req providers.ChatCompletionRequest, candidates []db.Route, settings *db.RouterSettings, requestedCaps []string) (*StreamResult, error) {

	overallStart := time.Now()
	chain := make([]db.FallbackAttempt, 0, len(candidates))
	var lastErrMsg, lastRaw string

	for _, candidate := range candidates {
		if err := e.DB.DecryptRouteAPIKey(&candidate); err != nil {
			lastErrMsg = sanitizeErrString(err.Error())
			lastRaw = lastErrMsg
			continue
		}
		timeout := e.candidateTimeout(candidate, settings)
		streamCtx, cancel := context.WithCancel(ctx)
		var timedOut atomic.Bool
		// Enforce fallback timeout on initial response / first chunk arrival.
		// Once the first chunk arrives, stop the handshake timer so streaming can complete.
		timer := time.AfterFunc(timeout, func() {
			timedOut.Store(true)
			cancel()
		})

		t0 := time.Now()
		adapter := e.Registry.AdapterFor(candidate.ProviderType)
		upstreamReq := req
		if upstreamReq.StreamOptions == nil || !upstreamReq.StreamOptions.IncludeUsage {
			upstreamReq.StreamOptions = &providers.StreamOptions{IncludeUsage: true}
		}
		handle, callErr := adapter.ChatStream(streamCtx, providerConfigForRoute(candidate), upstreamReq)
		latMs := time.Since(t0).Milliseconds()
		timer.Stop()

		if callErr != nil {
			cancel()
			attempt, _ := e.recordCandidateFailure(candidate, callErr, timedOut.Load() && ctx.Err() == nil, timeout, latMs, true)
			lastErrMsg = attempt.Error
			lastRaw = attempt.RawResponse
			chain = append(chain, attempt)
			continue
		}

		// Wrap closeFn to also cancel streamCtx
		origClose := handle.Close
		wrapped := &providers.StreamHandle{
			FirstChunk: handle.FirstChunk,
		}
		wrapped = wrapStreamHandle(handle, func() error {
			err := origClose()
			cancel()
			return err
		})

		_ = e.DB.MarkRouteHealthy(candidate.ID, latMs, false)
		chain = append(chain, db.FallbackAttempt{
			RouteID:      candidate.ID,
			ProviderName: candidate.ProviderName,
			ProviderType: candidate.ProviderType,
			ModelName:    candidate.ModelName,
			Success:      true,
			StatusCode:   http.StatusOK,
			LatencyMs:    latMs,
		})

		return &StreamResult{
			Stream:                wrapped,
			Route:                 candidate,
			Attempts:              len(chain),
			FallbackChain:         chain,
			StartTime:             overallStart,
			RequestedCapabilities: requestedCaps,
		}, nil
	}

	totalLat := time.Since(overallStart).Milliseconds()
	finalStatus, finalErr := summarizeFailedChainError(chain, lastErrMsg)
	_ = e.DB.InsertRequestLog(db.RequestLog{
		APIKeyID:              apiKeyID,
		RequestedModel:        req.Model,
		RequestedCapabilities: requestedCaps,
		StatusCode:            finalStatus,
		Success:               false,
		Attempts:              len(chain),
		FallbackChain:         chain,
		LatencyMs:             totalLat,
		ErrorMessage:          lastErrMsg,
		RawResponse:           lastRaw,
	})

	return nil, finalErr
}

func wrapStreamHandle(inner *providers.StreamHandle, closeWrapper func() error) *providers.StreamHandle {
	// We return a thin proxy using StreamHandle's exported FirstChunk;
	// Wait: StreamHandle's nextFn/closeFn are unexported, so let's add a helper in providers or expose WrapClose.
	// Handled directly via providers.WrapStreamClose below.
	return providers.WrapStreamClose(inner, closeWrapper)
}

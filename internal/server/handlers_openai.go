package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

func (s *Server) authenticateAPIKey(r *http.Request) (*db.APIKey, error) {
	token := auth.ExtractBearerToken(r)
	if token == "" {
		return nil, errors.New("missing Authorization: Bearer <api_key> header")
	}
	keyHash := auth.HashToken(token)
	key, err := s.DB.LookupAPIKeyByHash(keyHash)
	if err != nil {
		return nil, errors.New("invalid or revoked router API key")
	}
	return key, nil
}

func (s *Server) handleOpenAIModels(w http.ResponseWriter, r *http.Request) {
	if _, err := s.authenticateAPIKey(r); err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{
				"message": err.Error(),
				"type":    "invalid_request_error",
				"code":    "invalid_api_key",
			},
		})
		return
	}

	settings, _ := s.DB.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, err := s.DB.ListRoutesMetadata(thresh)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}

	reqCaps := extractRequestCapabilities(r, "", "", nil, providers.ChatCompletionRequest{})
	reqLangs := extractRequestLanguages(r, "", nil, providers.ChatCompletionRequest{})

	models := []map[string]any{}
	if len(reqCaps) == 0 && len(reqLangs) == 0 {
		nowUnix := time.Now().Unix()
		for _, alias := range []string{"router-auto", "router-fastest", "router-cheapest"} {
			models = append(models, map[string]any{
				"id":       alias,
				"object":   "model",
				"created":  nowUnix,
				"owned_by": "sprouter",
			})
		}
	}
	if profiles, pErr := s.DB.ListRoutingProfiles(); pErr == nil {
		for _, prof := range profiles {
			if !prof.Enabled {
				continue
			}
			// Only include profiles when unfiltered or when the profile explicitly satisfies all requested capabilities/languages
			if len(reqCaps) > 0 || len(reqLangs) > 0 {
				fakeRoute := db.Route{Capabilities: append(append([]string{}, prof.Capabilities...), prof.Languages...)}
				if !router.RouteSupportsRequirements(fakeRoute, reqCaps, reqLangs) {
					continue
				}
			}
			models = append(models, map[string]any{
				"id":           prof.Name,
				"object":       "model",
				"created":      prof.CreatedAt.Unix(),
				"owned_by":     "sprouter-profile",
				"strategy":     prof.Strategy,
				"description":  prof.Description,
				"capabilities": append(append([]string{}, prof.Capabilities...), prof.Languages...),
			})
		}
	}
	modelIndex := map[string]int{}
	for _, rt := range routes {
		if !rt.Enabled || !rt.ProviderEnabled {
			continue
		}
		if !router.RouteSupportsRequirements(rt, reqCaps, reqLangs) {
			continue
		}
		if idx, exists := modelIndex[rt.ModelName]; exists {
			existingCaps, _ := models[idx]["capabilities"].([]string)
			combined := make([]string, 0, len(existingCaps)+len(rt.Capabilities))
			combined = append(combined, existingCaps...)
			combined = append(combined, rt.Capabilities...)
			models[idx]["capabilities"] = db.NormalizeCapabilities(combined)
			continue
		}
		modelIndex[rt.ModelName] = len(models)
		models = append(models, map[string]any{
			"id":           rt.ModelName,
			"object":       "model",
			"created":      rt.CreatedAt.Unix(),
			"owned_by":     rt.ProviderName,
			"capabilities": rt.Capabilities,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   models,
	})
}

type chatCompletionAPIRequest struct {
	providers.ChatCompletionRequest
	Capability   string   `json:"capability"`
	Capabilities []string `json:"capabilities"`
	UseCase      string   `json:"use_case"`
	Language     string   `json:"language"`
	Languages    []string `json:"languages"`
}

func extractRequestCapabilities(r *http.Request, capability, useCase string, capabilities []string, chatReq providers.ChatCompletionRequest) []string {
	var raw []string
	if capability != "" {
		raw = append(raw, capability)
	}
	if useCase != "" {
		raw = append(raw, useCase)
	}
	raw = append(raw, capabilities...)

	q := r.URL.Query()
	for _, key := range []string{"capability", "capabilities", "use_case"} {
		if v := q.Get(key); v != "" {
			raw = append(raw, v)
		}
	}
	for _, hdr := range []string{"X-Router-Capability", "X-Router-Capabilities", "X-Router-Use-Case"} {
		if v := r.Header.Get(hdr); v != "" {
			raw = append(raw, v)
		}
	}
	return router.ResolveCapabilities(chatReq, raw)
}

func extractRequestLanguages(r *http.Request, language string, languages []string, chatReq providers.ChatCompletionRequest) []string {
	var raw []string
	if language != "" {
		raw = append(raw, language)
	}
	raw = append(raw, languages...)

	q := r.URL.Query()
	for _, key := range []string{"language", "languages", "lang"} {
		if v := q.Get(key); v != "" {
			raw = append(raw, v)
		}
	}
	for _, hdr := range []string{"X-Router-Language", "X-Router-Languages"} {
		if v := r.Header.Get(hdr); v != "" {
			raw = append(raw, v)
		}
	}
	return router.ResolveLanguages(chatReq, raw)
}

func combineRequestedTags(caps, langs []string) []string {
	if len(caps) == 0 && len(langs) == 0 {
		return nil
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

func setRouterHeaders(w http.ResponseWriter, route db.Route, attempts int, requestedCaps, requestedLangs []string) {
	w.Header().Set("X-Router-Provider", route.ProviderName)
	w.Header().Set("X-Router-Model", route.ModelName)
	w.Header().Set("X-Router-Attempts", fmt.Sprintf("%d", attempts))
	combined := combineRequestedTags(requestedCaps, requestedLangs)
	if len(combined) > 0 {
		w.Header().Set("X-Router-Capabilities", strings.Join(combined, ","))
	}
	if len(requestedLangs) > 0 {
		w.Header().Set("X-Router-Languages", strings.Join(requestedLangs, ","))
	}
}

func writeQuotaError(w http.ResponseWriter, status int, errType, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    errType,
			"code":    code,
		},
	})
}

func estimatePromptTokens(req providers.ChatCompletionRequest) int {
	chars := 0
	for _, m := range req.Messages {
		chars += len(m.Role) + 4
		switch c := m.Content.(type) {
		case string:
			chars += len(c)
		default:
			if b, err := json.Marshal(c); err == nil {
				chars += len(b)
			}
		}
	}
	if req.Tools != nil {
		if b, err := json.Marshal(req.Tools); err == nil {
			chars += len(b)
		}
	}
	est := chars / 4
	if est < 1 {
		est = 1
	}
	return est
}

func (s *Server) enforceKeyLimitsAndBudgets(w http.ResponseWriter, apiKey *db.APIKey, req providers.ChatCompletionRequest) bool {
	if apiKey == nil {
		return true
	}
	if apiKey.BudgetLimitUSD > 0 && apiKey.SpentUSD >= apiKey.BudgetLimitUSD {
		msg := fmt.Sprintf("API key %q exceeded its %s spend budget ($%.4f / $%.4f)",
			apiKey.Name, db.NormalizeBudgetPeriod(apiKey.BudgetPeriod), apiKey.SpentUSD, apiKey.BudgetLimitUSD)
		if s.Health != nil && s.Health.Webhook != nil {
			s.Health.Webhook.NotifyBudgetExceeded(fmt.Sprintf("budget:key:%d", apiKey.ID),
				fmt.Sprintf("Sprouter API Key Budget Exceeded: %s", apiKey.Name), msg)
		}
		writeQuotaError(w, http.StatusTooManyRequests, "insufficient_quota", "budget_exceeded", msg)
		return false
	}
	settings, _ := s.DB.GetSettings()
	if settings != nil && settings.GlobalBudgetLimitUSD > 0 {
		if globalSpent, err := s.DB.GetPeriodGlobalSpend(settings.GlobalBudgetPeriod); err == nil && globalSpent >= settings.GlobalBudgetLimitUSD {
			msg := fmt.Sprintf("Gateway %s spend budget exceeded ($%.4f / $%.4f)",
				db.NormalizeBudgetPeriod(settings.GlobalBudgetPeriod), globalSpent, settings.GlobalBudgetLimitUSD)
			if s.Health != nil && s.Health.Webhook != nil {
				s.Health.Webhook.NotifyBudgetExceeded("budget:global", "Sprouter Global Budget Exceeded", msg)
			}
			writeQuotaError(w, http.StatusTooManyRequests, "insufficient_quota", "global_budget_exceeded", msg)
			return false
		}
	}

	keyBucket := fmt.Sprintf("key:%d", apiKey.ID)
	if apiKey.RPMLimit > 0 && s.KeyRPMLimiter != nil {
		res := s.KeyRPMLimiter.Allow(keyBucket, apiKey.RPMLimit, time.Minute)
		w.Header().Set("X-RateLimit-Limit-Requests", strconv.Itoa(res.Limit))
		w.Header().Set("X-RateLimit-Remaining-Requests", strconv.Itoa(res.Remaining))
		w.Header().Set("X-RateLimit-Reset-Requests", strconv.FormatInt(res.ResetUnix, 10))
		if !res.Allowed {
			auth.WriteRateLimitHeaders(w, res)
			writeQuotaError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "rate_limit_exceeded",
				fmt.Sprintf("RPM limit exceeded for API key %q (%d req/min)", apiKey.Name, apiKey.RPMLimit))
			return false
		}
	}
	if apiKey.TPMLimit > 0 && s.KeyTPMLimiter != nil {
		est := estimatePromptTokens(req)
		res := s.KeyTPMLimiter.Check(keyBucket, est, apiKey.TPMLimit, time.Minute)
		w.Header().Set("X-RateLimit-Limit-Tokens", strconv.Itoa(res.Limit))
		w.Header().Set("X-RateLimit-Remaining-Tokens", strconv.Itoa(res.Remaining))
		w.Header().Set("X-RateLimit-Reset-Tokens", strconv.FormatInt(res.ResetUnix, 10))
		if !res.Allowed {
			auth.WriteRateLimitHeaders(w, res)
			writeQuotaError(w, http.StatusTooManyRequests, "rate_limit_exceeded", "token_rate_limit_exceeded",
				fmt.Sprintf("TPM limit exceeded for API key %q (%d tokens/min)", apiKey.Name, apiKey.TPMLimit))
			return false
		}
	}
	return true
}

func writeRouterError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	errType := "router_error"
	errCode := ""
	var clientErr *router.ClientRequestError
	switch {
	case errors.As(err, &clientErr):
		status = clientErr.StatusCode
		errType = "invalid_request_error"
		errCode = "upstream_client_error"
	case errors.Is(err, router.ErrNoRoutesConfigured):
		status = http.StatusServiceUnavailable
	case errors.Is(err, router.ErrNoMatchingRoutes):
		status = http.StatusBadRequest
		errType = "invalid_request_error"
		errCode = "no_matching_model"
	case errors.Is(err, router.ErrNoMatchingModel):
		status = http.StatusBadRequest
		errType = "invalid_request_error"
		errCode = "model_not_found"
	}
	errBody := map[string]any{
		"message": err.Error(),
		"type":    errType,
	}
	if errCode != "" {
		errBody["code"] = errCode
	}
	writeJSON(w, status, map[string]any{"error": errBody})
}

func (s *Server) handleOpenAIChatCompletions(w http.ResponseWriter, r *http.Request) {
	apiKey, err := s.authenticateAPIKey(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": map[string]any{
				"message": err.Error(),
				"type":    "invalid_request_error",
				"code":    "invalid_api_key",
			},
		})
		return
	}

	var req chatCompletionAPIRequest
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{
				"message": "invalid JSON request body",
				"type":    "invalid_request_error",
			},
		})
		return
	}
	if len(req.Messages) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{
				"message": "messages array is required and cannot be empty",
				"type":    "invalid_request_error",
			},
		})
		return
	}

	if !s.enforceKeyLimitsAndBudgets(w, apiKey, req.ChatCompletionRequest) {
		return
	}

	s.DB.TouchAPIKey(apiKey.ID)
	keyID := apiKey.ID
	reqCaps := extractRequestCapabilities(r, req.Capability, req.UseCase, req.Capabilities, req.ChatCompletionRequest)
	reqLangs := extractRequestLanguages(r, req.Language, req.Languages, req.ChatCompletionRequest)
	s.executeAndRespondChat(w, r, &keyID, nil, req.ChatCompletionRequest, reqCaps, reqLangs)
}

type cachedChatResponse struct {
	BodyJSON         []byte
	Response         providers.ChatCompletionResponse
	RouteID          int64
	ProviderName     string
	ModelName        string
	EstimatedCostUSD float64
}

func resolveResponseCachePolicy(r *http.Request, req providers.ChatCompletionRequest, settings *db.RouterSettings, streamingEffective bool) (bool, time.Duration) {
	if streamingEffective {
		return false, 0
	}
	hdr := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Router-Cache")))
	var enabled bool
	switch hdr {
	case "bypass", "no-cache", "false", "0":
		return false, 0
	case "true", "1":
		enabled = true
	default:
		if settings != nil && settings.ResponseCacheEnabled && (req.Temperature == nil || *req.Temperature == 0) {
			enabled = true
		}
	}
	if !enabled {
		return false, 0
	}

	ttlSec := 300
	if settings != nil && settings.ResponseCacheTTLSec > 0 {
		ttlSec = settings.ResponseCacheTTLSec
	}
	if rawTTL := strings.TrimSpace(r.Header.Get("X-Router-Cache-TTL")); rawTTL != "" {
		if parsed, err := strconv.Atoi(rawTTL); err == nil && parsed > 0 {
			if parsed > 86400 {
				parsed = 86400
			}
			ttlSec = parsed
		}
	}
	return true, time.Duration(ttlSec) * time.Second
}

func buildChatCacheKey(routeIDOverride *int64, req providers.ChatCompletionRequest, requestedCaps, requestedLangs []string) (string, bool) {
	keyInput := struct {
		RouteIDOverride  *int64                 `json:"route_id,omitempty"`
		Model            string                 `json:"model"`
		Messages         []providers.ChatMessage `json:"messages"`
		Temperature      *float64               `json:"temperature,omitempty"`
		TopP             *float64               `json:"top_p,omitempty"`
		MaxTokens        *int                   `json:"max_tokens,omitempty"`
		Stop             any                    `json:"stop,omitempty"`
		PresencePenalty  *float64               `json:"presence_penalty,omitempty"`
		FrequencyPenalty *float64               `json:"frequency_penalty,omitempty"`
		Tools            any                    `json:"tools,omitempty"`
		ToolChoice       any                    `json:"tool_choice,omitempty"`
		ResponseFormat   any                    `json:"response_format,omitempty"`
		Capabilities     []string               `json:"capabilities,omitempty"`
		Languages        []string               `json:"languages,omitempty"`
	}{
		RouteIDOverride:  routeIDOverride,
		Model:            req.Model,
		Messages:         req.Messages,
		Temperature:      req.Temperature,
		TopP:             req.TopP,
		MaxTokens:        req.MaxTokens,
		Stop:             req.Stop,
		PresencePenalty:  req.PresencePenalty,
		FrequencyPenalty: req.FrequencyPenalty,
		Tools:            req.Tools,
		ToolChoice:       req.ToolChoice,
		ResponseFormat:   req.ResponseFormat,
		Capabilities:     requestedCaps,
		Languages:        requestedLangs,
	}
	raw, err := json.Marshal(keyInput)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), true
}

func writeSynthesizedSSE(w http.ResponseWriter, resp *providers.ChatCompletionResponse, route db.Route, attempts int, requestedCaps, requestedLangs []string, cacheHeader string) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	if cacheHeader != "" {
		w.Header().Set("X-Router-Cache", cacheHeader)
	}
	setRouterHeaders(w, route, attempts, requestedCaps, requestedLangs)
	w.WriteHeader(http.StatusOK)

	content := ""
	if len(resp.Choices) > 0 {
		content = providers.ExtractTextContent(resp.Choices[0].Message.Content)
	}
	fr := "stop"
	c1, _ := json.Marshal(providers.ChatCompletionChunk{
		ID:      resp.ID,
		Object:  "chat.completion.chunk",
		Created: resp.Created,
		Model:   resp.Model,
		Choices: []providers.StreamChoice{{Index: 0, Delta: providers.StreamDelta{Role: "assistant", Content: content}}},
	})
	c2, _ := json.Marshal(providers.ChatCompletionChunk{
		ID:      resp.ID,
		Object:  "chat.completion.chunk",
		Created: resp.Created,
		Model:   resp.Model,
		Choices: []providers.StreamChoice{{Index: 0, Delta: providers.StreamDelta{}, FinishReason: &fr}},
		Usage:   resp.Usage,
	})
	_, _ = fmt.Fprintf(w, "data: %s\n\ndata: %s\n\ndata: [DONE]\n\n", c1, c2)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (s *Server) executeAndRespondChat(w http.ResponseWriter, r *http.Request, apiKeyID *int64, routeIDOverride *int64, req providers.ChatCompletionRequest, requestedCaps, requestedLangs []string) {
	if qs := r.URL.Query().Get("stream"); qs != "" {
		if qs == "true" || qs == "1" {
			req.Stream = true
		} else if qs == "false" || qs == "0" {
			req.Stream = false
		}
	}

	settings, _ := s.DB.GetSettings()
	streamingAllowed := settings == nil || settings.StreamingEnabled
	streamingEffective := req.Stream && streamingAllowed

	useCache, cacheTTL := resolveResponseCachePolicy(r, req, settings, streamingEffective)
	var cacheKey string
	if useCache && s.ResponseCache != nil {
		if k, ok := buildChatCacheKey(routeIDOverride, req, requestedCaps, requestedLangs); ok {
			cacheKey = k
			if cached, hit := s.ResponseCache.Get(cacheKey); hit {
				routeMeta := db.Route{
					ID:           cached.RouteID,
					ProviderName: cached.ProviderName,
					ModelName:    cached.ModelName,
				}
				var promptTok, compTok int
				if cached.Response.Usage != nil {
					promptTok = cached.Response.Usage.PromptTokens
					compTok = cached.Response.Usage.CompletionTokens
				}
				routeID := cached.RouteID
				_ = s.DB.InsertRequestLog(db.RequestLog{
					APIKeyID:              apiKeyID,
					RequestedModel:        req.Model,
					RequestedCapabilities: requestedCaps,
					RoutedRouteID:         &routeID,
					ProviderName:          cached.ProviderName,
					ActualModel:           cached.ModelName,
					StatusCode:            http.StatusOK,
					Success:               true,
					Attempts:              0,
					FallbackChain:         []db.FallbackAttempt{},
					LatencyMs:             0,
					PromptTokens:          promptTok,
					CompletionTokens:      compTok,
					CostUSD:               0,
					SavedCostUSD:          cached.EstimatedCostUSD,
					CacheHit:              true,
				})
				w.Header().Set("X-Router-Cost-USD", "0.000000")
				if req.Stream && !streamingAllowed {
					respCopy := cached.Response
					writeSynthesizedSSE(w, &respCopy, routeMeta, 0, requestedCaps, requestedLangs, "HIT")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Router-Cache", "HIT")
				setRouterHeaders(w, routeMeta, 0, requestedCaps, requestedLangs)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(cached.BodyJSON)
				return
			}
		}
	}

	opts := router.RouteOptions{
		PreferredRouteID: routeIDOverride,
		RequestedModel:   req.Model,
		Capabilities:     requestedCaps,
		Languages:        requestedLangs,
	}

	if req.Stream && !streamingAllowed {
		// Upstream streaming disabled by router settings: execute non-streaming and emit OpenAI SSE chunks cleanly
		req.Stream = false
		res, err := s.Engine.ExecuteChatWithOptions(r.Context(), apiKeyID, req, opts)
		if err != nil {
			writeRouterError(w, err)
			return
		}
		if apiKeyID != nil && s.KeyTPMLimiter != nil && res.Response != nil && res.Response.Usage != nil {
			s.KeyTPMLimiter.Record(fmt.Sprintf("key:%d", *apiKeyID), res.Response.Usage.PromptTokens+res.Response.Usage.CompletionTokens)
		}
		w.Header().Set("X-Router-Cost-USD", fmt.Sprintf("%.6f", res.CostUSD))
		cacheHdr := ""
		if useCache && cacheKey != "" && s.ResponseCache != nil && res.Response != nil {
			if bodyBytes, mErr := json.Marshal(res.Response); mErr == nil {
				s.ResponseCache.Set(cacheKey, cachedChatResponse{
					BodyJSON:         bodyBytes,
					Response:         *res.Response,
					RouteID:          res.Route.ID,
					ProviderName:     res.Route.ProviderName,
					ModelName:        res.Route.ModelName,
					EstimatedCostUSD: res.CostUSD,
				}, int64(len(bodyBytes)+256), cacheTTL)
				cacheHdr = "MISS"
			}
		}
		writeSynthesizedSSE(w, res.Response, res.Route, res.Attempts, requestedCaps, requestedLangs, cacheHdr)
		return
	}

	if req.Stream {
		sr, err := s.Engine.ExecuteChatStreamWithOptions(r.Context(), apiKeyID, req, opts)
		if err != nil {
			writeRouterError(w, err)
			return
		}
		defer sr.Stream.Close()

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		setRouterHeaders(w, sr.Route, sr.Attempts, requestedCaps, requestedLangs)
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)

		clientWantsUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage
		writeChunk := func(ch *providers.ChatCompletionChunk) {
			if ch == nil {
				return
			}
			out := *ch
			if !clientWantsUsage {
				if len(out.Choices) == 0 && out.Usage != nil {
					return
				}
				out.Usage = nil
			}
			b, mErr := json.Marshal(&out)
			if mErr != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}

		var promptTok, compTok int
		if sr.Stream.FirstChunk != nil {
			if sr.Stream.FirstChunk.Usage != nil {
				promptTok = sr.Stream.FirstChunk.Usage.PromptTokens
				compTok = sr.Stream.FirstChunk.Usage.CompletionTokens
			}
			writeChunk(sr.Stream.FirstChunk)
		}

		var streamErr error
		for {
			chunk, nErr := sr.Stream.Next()
			if nErr == io.EOF {
				break
			}
			if nErr != nil {
				streamErr = nErr
				break
			}
			if chunk.Usage != nil {
				promptTok = chunk.Usage.PromptTokens
				compTok = chunk.Usage.CompletionTokens
			}
			writeChunk(chunk)
		}

		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}

		totalLat := time.Since(sr.StartTime).Milliseconds()
		routeID := sr.Route.ID
		costUSD := db.CalculateTokenCost(sr.Route.InputCostPer1M, sr.Route.OutputCostPer1M, promptTok, compTok)
		if apiKeyID != nil {
			s.DB.RecordAPIKeyUsage(*apiKeyID, promptTok, compTok, costUSD)
			if s.KeyTPMLimiter != nil && (promptTok+compTok) > 0 {
				s.KeyTPMLimiter.Record(fmt.Sprintf("key:%d", *apiKeyID), promptTok+compTok)
			}
		}
		errMsg := ""
		succ := true
		if streamErr != nil && !errors.Is(streamErr, r.Context().Err()) {
			errMsg = streamErr.Error()
			succ = false
		}
		_ = s.DB.InsertRequestLog(db.RequestLog{
			APIKeyID:              apiKeyID,
			RequestedModel:        req.Model,
			RequestedCapabilities: sr.RequestedCapabilities,
			RoutedRouteID:         &routeID,
			ProviderName:          sr.Route.ProviderName,
			ActualModel:           sr.Route.ModelName,
			StatusCode:            http.StatusOK,
			Success:               succ,
			Attempts:              sr.Attempts,
			FallbackChain:         sr.FallbackChain,
			LatencyMs:             totalLat,
			PromptTokens:          promptTok,
			CompletionTokens:      compTok,
			CostUSD:               costUSD,
			ErrorMessage:          errMsg,
		})
		return
	}

	res, err := s.Engine.ExecuteChatWithOptions(r.Context(), apiKeyID, req, opts)
	if err != nil {
		writeRouterError(w, err)
		return
	}

	if apiKeyID != nil && s.KeyTPMLimiter != nil && res.Response != nil && res.Response.Usage != nil {
		s.KeyTPMLimiter.Record(fmt.Sprintf("key:%d", *apiKeyID), res.Response.Usage.PromptTokens+res.Response.Usage.CompletionTokens)
	}
	w.Header().Set("X-Router-Cost-USD", fmt.Sprintf("%.6f", res.CostUSD))

	if useCache && cacheKey != "" && s.ResponseCache != nil && res.Response != nil {
		if bodyBytes, mErr := json.Marshal(res.Response); mErr == nil {
			s.ResponseCache.Set(cacheKey, cachedChatResponse{
				BodyJSON:         bodyBytes,
				Response:         *res.Response,
				RouteID:          res.Route.ID,
				ProviderName:     res.Route.ProviderName,
				ModelName:        res.Route.ModelName,
				EstimatedCostUSD: res.CostUSD,
			}, int64(len(bodyBytes)+256), cacheTTL)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Router-Cache", "MISS")
			setRouterHeaders(w, res.Route, res.Attempts, requestedCaps, requestedLangs)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(bodyBytes)
			return
		}
	}

	setRouterHeaders(w, res.Route, res.Attempts, requestedCaps, requestedLangs)
	writeJSON(w, http.StatusOK, res.Response)
}

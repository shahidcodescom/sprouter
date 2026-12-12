package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

type anthropicInboundRequest struct {
	Model         string            `json:"model"`
	MaxTokens     int               `json:"max_tokens"`
	System        any               `json:"system"`
	Messages      []json.RawMessage `json:"messages"`
	Temperature   *float64          `json:"temperature"`
	TopP          *float64          `json:"top_p"`
	StopSequences []string          `json:"stop_sequences"`
	Stream        bool              `json:"stream"`
	Tools         []anthropicTool   `json:"tools"`
	ToolChoice    any               `json:"tool_choice"`
	Capability    string            `json:"capability"`
	Capabilities  []string          `json:"capabilities"`
	UseCase       string            `json:"use_case"`
	Language      string            `json:"language"`
	Languages     []string          `json:"languages"`
}

type anthropicTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema any    `json:"input_schema"`
}

type anthropicInboundMsg struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicResponse struct {
	ID           string           `json:"id"`
	Type         string           `json:"type"`
	Role         string           `json:"role"`
	Model        string           `json:"model"`
	Content      []map[string]any `json:"content"`
	StopReason   string           `json:"stop_reason"`
	StopSequence *string          `json:"stop_sequence"`
	Usage        anthropicUsage   `json:"usage"`
}

type anthropicUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

func writeAnthropicError(w http.ResponseWriter, status int, errType, msg string) {
	writeJSON(w, status, map[string]any{
		"type": "error",
		"error": map[string]any{
			"type":    errType,
			"message": msg,
		},
	})
}

func writeAnthropicRouterError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	errType := "api_error"
	var clientErr *router.ClientRequestError
	switch {
	case errors.As(err, &clientErr):
		status = clientErr.StatusCode
		errType = "invalid_request_error"
	case errors.Is(err, router.ErrNoRoutesConfigured):
		status = http.StatusServiceUnavailable
		errType = "overloaded_error"
	case errors.Is(err, router.ErrNoMatchingRoutes), errors.Is(err, router.ErrNoMatchingModel):
		status = http.StatusBadRequest
		errType = "invalid_request_error"
	}
	writeAnthropicError(w, status, errType, err.Error())
}

func extractAnthropicSystemText(sys any) string {
	switch v := sys.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok && txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n\n")
	default:
		return ""
	}
}

func extractAnthropicBlockText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if txt, ok := m["text"].(string); ok && txt != "" {
					parts = append(parts, txt)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		if content == nil {
			return ""
		}
		b, _ := json.Marshal(content)
		return string(b)
	}
}

func convertAnthropicToOpenAIRequest(req anthropicInboundRequest) (providers.ChatCompletionRequest, error) {
	var messages []providers.ChatMessage
	if sysTxt := extractAnthropicSystemText(req.System); strings.TrimSpace(sysTxt) != "" {
		messages = append(messages, providers.ChatMessage{
			Role:    "system",
			Content: sysTxt,
		})
	}

	for _, rawMsg := range req.Messages {
		var m anthropicInboundMsg
		if err := json.Unmarshal(rawMsg, &m); err != nil {
			return providers.ChatCompletionRequest{}, errors.New("invalid message object")
		}
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role != "assistant" {
			role = "user"
		}

		if s, ok := m.Content.(string); ok {
			messages = append(messages, providers.ChatMessage{Role: role, Content: s})
			continue
		}

		arr, ok := m.Content.([]any)
		if !ok {
			messages = append(messages, providers.ChatMessage{Role: role, Content: extractAnthropicBlockText(m.Content)})
			continue
		}

		var contentParts []any
		var toolCalls []map[string]any
		var toolResults []providers.ChatMessage

		for _, item := range arr {
			block, ok := item.(map[string]any)
			if !ok {
				continue
			}
			bType, _ := block["type"].(string)
			switch bType {
			case "text":
				if txt, _ := block["text"].(string); txt != "" {
					contentParts = append(contentParts, map[string]any{"type": "text", "text": txt})
				}
			case "image":
				if src, ok := block["source"].(map[string]any); ok {
					srcType, _ := src["type"].(string)
					if srcType == "base64" {
						mime, _ := src["media_type"].(string)
						if mime == "" {
							mime = "image/png"
						}
						data, _ := src["data"].(string)
						if data != "" {
							contentParts = append(contentParts, map[string]any{
								"type":      "image_url",
								"image_url": map[string]any{"url": fmt.Sprintf("data:%s;base64,%s", mime, data)},
							})
						}
					} else if srcType == "url" {
						if u, _ := src["url"].(string); u != "" {
							contentParts = append(contentParts, map[string]any{
								"type":      "image_url",
								"image_url": map[string]any{"url": u},
							})
						}
					}
				}
			case "document":
				if src, ok := block["source"].(map[string]any); ok {
					srcType, _ := src["type"].(string)
					if srcType == "base64" {
						mime, _ := src["media_type"].(string)
						if mime == "" {
							mime = "application/pdf"
						}
						data, _ := src["data"].(string)
						if data != "" {
							contentParts = append(contentParts, map[string]any{
								"type": "file",
								"file": map[string]any{
									"filename":  "document.pdf",
									"file_data": fmt.Sprintf("data:%s;base64,%s", mime, data),
								},
							})
						}
					} else if srcType == "url" {
						if u, _ := src["url"].(string); u != "" {
							contentParts = append(contentParts, map[string]any{
								"type": "file",
								"file": map[string]any{"filename": "document.pdf", "file_data": u},
							})
						}
					}
				}
			case "tool_use":
				id, _ := block["id"].(string)
				name, _ := block["name"].(string)
				argsBytes, _ := json.Marshal(block["input"])
				if len(argsBytes) == 0 {
					argsBytes = []byte("{}")
				}
				toolCalls = append(toolCalls, map[string]any{
					"id":   id,
					"type": "function",
					"function": map[string]any{
						"name":      name,
						"arguments": string(argsBytes),
					},
				})
			case "tool_result":
				tuid, _ := block["tool_use_id"].(string)
				toolResults = append(toolResults, providers.ChatMessage{
					Role:       "tool",
					ToolCallID: tuid,
					Content:    extractAnthropicBlockText(block["content"]),
				})
			}
		}

		for _, tr := range toolResults {
			messages = append(messages, tr)
		}
		if len(contentParts) > 0 || len(toolCalls) > 0 {
			var finalContent any = ""
			if len(contentParts) == 1 {
				if p0, ok := contentParts[0].(map[string]any); ok && p0["type"] == "text" {
					finalContent = p0["text"]
				} else {
					finalContent = contentParts
				}
			} else if len(contentParts) > 1 {
				finalContent = contentParts
			}
			msg := providers.ChatMessage{
				Role:    role,
				Content: finalContent,
			}
			if len(toolCalls) > 0 {
				msg.ToolCalls = toolCalls
			}
			messages = append(messages, msg)
		}
	}

	out := providers.ChatCompletionRequest{
		Model:       strings.TrimSpace(req.Model),
		Messages:    messages,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stream:      req.Stream,
	}
	if out.Model == "" {
		out.Model = "router-auto"
	}
	if req.MaxTokens > 0 {
		mt := req.MaxTokens
		out.MaxTokens = &mt
	}
	if len(req.StopSequences) > 0 {
		out.Stop = req.StopSequences
	}
	if len(req.Tools) > 0 {
		oaiTools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			if strings.TrimSpace(t.Name) == "" {
				continue
			}
			params := t.InputSchema
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			oaiTools = append(oaiTools, map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        t.Name,
					"description": t.Description,
					"parameters":  params,
				},
			})
		}
		if len(oaiTools) > 0 {
			out.Tools = oaiTools
		}
	}
	if req.ToolChoice != nil {
		if tcMap, ok := req.ToolChoice.(map[string]any); ok {
			tcType, _ := tcMap["type"].(string)
			switch strings.ToLower(strings.TrimSpace(tcType)) {
			case "auto":
				out.ToolChoice = "auto"
			case "any":
				out.ToolChoice = "required"
			case "none":
				out.ToolChoice = "none"
			case "tool":
				if name, _ := tcMap["name"].(string); name != "" {
					out.ToolChoice = map[string]any{
						"type":     "function",
						"function": map[string]any{"name": name},
					}
				}
			}
		}
	}
	return out, nil
}

func mapOpenAIFinishToAnthropic(reason string) string {
	switch reason {
	case "length":
		return "max_tokens"
	case "tool_calls":
		return "tool_use"
	default:
		return "end_turn"
	}
}

func convertOpenAIResponseToAnthropic(resp *providers.ChatCompletionResponse, actualModel string) anthropicResponse {
	contentBlocks := make([]map[string]any, 0, 2)
	stopReason := "end_turn"
	if resp != nil && len(resp.Choices) > 0 {
		ch := resp.Choices[0]
		stopReason = mapOpenAIFinishToAnthropic(ch.FinishReason)
		if txt := providers.ExtractTextContent(ch.Message.Content); txt != "" {
			contentBlocks = append(contentBlocks, map[string]any{
				"type": "text",
				"text": txt,
			})
		}
		if ch.Message.ToolCalls != nil {
			if b, err := json.Marshal(ch.Message.ToolCalls); err == nil {
				var tcs []struct {
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				}
				if json.Unmarshal(b, &tcs) == nil {
					for i, tc := range tcs {
						id := tc.ID
						if id == "" {
							id = fmt.Sprintf("toolu_%d_%d", time.Now().UnixNano(), i)
						}
						var inp any = map[string]any{}
						if strings.TrimSpace(tc.Function.Arguments) != "" {
							var parsed any
							if json.Unmarshal([]byte(tc.Function.Arguments), &parsed) == nil {
								inp = parsed
							}
						}
						contentBlocks = append(contentBlocks, map[string]any{
							"type":  "tool_use",
							"id":    id,
							"name":  tc.Function.Name,
							"input": inp,
						})
					}
					if len(tcs) > 0 {
						stopReason = "tool_use"
					}
				}
			}
		}
	}
	if len(contentBlocks) == 0 {
		contentBlocks = append(contentBlocks, map[string]any{"type": "text", "text": ""})
	}
	var usage anthropicUsage
	if resp != nil && resp.Usage != nil {
		usage.InputTokens = resp.Usage.PromptTokens
		usage.OutputTokens = resp.Usage.CompletionTokens
	}
	id := ""
	if resp != nil && resp.ID != "" {
		id = resp.ID
	} else {
		id = fmt.Sprintf("msg_%d", time.Now().UnixNano())
	}
	model := actualModel
	if model == "" && resp != nil {
		model = resp.Model
	}
	return anthropicResponse{
		ID:         id,
		Type:       "message",
		Role:       "assistant",
		Model:      model,
		Content:    contentBlocks,
		StopReason: stopReason,
		Usage:      usage,
	}
}

func writeAnthropicSSEEvent(w http.ResponseWriter, flusher http.Flusher, event string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	if flusher != nil {
		flusher.Flush()
	}
}

func (s *Server) handleAnthropicCountTokens(w http.ResponseWriter, r *http.Request) {
	if _, err := s.authenticateAPIKey(r); err != nil {
		writeAnthropicError(w, http.StatusUnauthorized, "authentication_error", err.Error())
		return
	}
	var req anthropicInboundRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "invalid JSON request body")
		return
	}
	chatReq, err := convertAnthropicToOpenAIRequest(req)
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{
		"input_tokens": estimatePromptTokens(chatReq),
	})
}

func (s *Server) handleAnthropicMessages(w http.ResponseWriter, r *http.Request) {
	apiKey, err := s.authenticateAPIKey(r)
	if err != nil {
		writeAnthropicError(w, http.StatusUnauthorized, "authentication_error", err.Error())
		return
	}

	var req anthropicInboundRequest
	if err := decodeJSON(r, &req); err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "invalid JSON request body")
		return
	}
	if len(req.Messages) == 0 {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", "messages array is required and cannot be empty")
		return
	}

	chatReq, err := convertAnthropicToOpenAIRequest(req)
	if err != nil {
		writeAnthropicError(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	if !s.enforceKeyLimitsAndBudgets(w, apiKey, chatReq) {
		return
	}

	s.DB.TouchAPIKey(apiKey.ID)
	keyID := apiKey.ID
	reqCaps := extractRequestCapabilities(r, req.Capability, req.UseCase, req.Capabilities, chatReq)
	reqLangs := extractRequestLanguages(r, req.Language, req.Languages, chatReq)

	if qs := r.URL.Query().Get("stream"); qs != "" {
		if qs == "true" || qs == "1" {
			chatReq.Stream = true
		} else if qs == "false" || qs == "0" {
			chatReq.Stream = false
		}
	}

	settings, _ := s.DB.GetSettings()
	streamingAllowed := settings == nil || settings.StreamingEnabled
	streamingEffective := chatReq.Stream && streamingAllowed

	useCache, cacheTTL := resolveResponseCachePolicy(r, chatReq, settings, streamingEffective)
	var cacheKey string
	if useCache && s.ResponseCache != nil {
		if k, ok := buildChatCacheKey(nil, chatReq, reqCaps, reqLangs); ok {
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
					APIKeyID:              &keyID,
					RequestedModel:        chatReq.Model,
					RequestedCapabilities: reqCaps,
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
				respCopy := cached.Response
				anthResp := convertOpenAIResponseToAnthropic(&respCopy, cached.ModelName)
				w.Header().Set("X-Router-Cache", "HIT")
				w.Header().Set("X-Router-Cost-USD", "0.000000")
				setRouterHeaders(w, routeMeta, 0, reqCaps, reqLangs)
				if chatReq.Stream && !streamingAllowed {
					writeSynthesizedAnthropicSSE(w, anthResp)
					return
				}
				writeJSON(w, http.StatusOK, anthResp)
				return
			}
		}
	}

	opts := router.RouteOptions{
		RequestedModel: chatReq.Model,
		Capabilities:   reqCaps,
		Languages:      reqLangs,
	}

	if chatReq.Stream && streamingAllowed {
		sr, err := s.Engine.ExecuteChatStreamWithOptions(r.Context(), &keyID, chatReq, opts)
		if err != nil {
			writeAnthropicRouterError(w, err)
			return
		}
		defer sr.Stream.Close()

		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		setRouterHeaders(w, sr.Route, sr.Attempts, reqCaps, reqLangs)
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)
		msgID := fmt.Sprintf("msg_%d", time.Now().UnixNano())
		writeAnthropicSSEEvent(w, flusher, "message_start", map[string]any{
			"type": "message_start",
			"message": map[string]any{
				"id":            msgID,
				"type":          "message",
				"role":          "assistant",
				"model":         sr.Route.ModelName,
				"content":       []any{},
				"stop_reason":   nil,
				"stop_sequence": nil,
				"usage":         map[string]int{"input_tokens": 0, "output_tokens": 0},
			},
		})

		nextBlockIdx := 0
		thinkingBlockIdx := -1
		textBlockIdx := -1
		toolBlockIdx := map[int]int{}
		closeThinking := func() {
			if thinkingBlockIdx >= 0 {
				writeAnthropicSSEEvent(w, flusher, "content_block_stop", map[string]any{
					"type":  "content_block_stop",
					"index": thinkingBlockIdx,
				})
				thinkingBlockIdx = -1
			}
		}
		closeText := func() {
			if textBlockIdx >= 0 {
				writeAnthropicSSEEvent(w, flusher, "content_block_stop", map[string]any{
					"type":  "content_block_stop",
					"index": textBlockIdx,
				})
				textBlockIdx = -1
			}
		}

		var promptTok, compTok int
		stopReason := "end_turn"

		processChunk := func(ch *providers.ChatCompletionChunk) {
			if ch == nil {
				return
			}
			if ch.Usage != nil {
				promptTok = ch.Usage.PromptTokens
				compTok = ch.Usage.CompletionTokens
			}
			if len(ch.Choices) == 0 {
				return
			}
			choice := ch.Choices[0]
			if choice.FinishReason != nil && *choice.FinishReason != "" {
				stopReason = mapOpenAIFinishToAnthropic(*choice.FinishReason)
			}
			reasoning := choice.Delta.ReasoningContent
			if reasoning == "" {
				reasoning = choice.Delta.Reasoning
			}
			if reasoning != "" {
				if thinkingBlockIdx < 0 {
					thinkingBlockIdx = nextBlockIdx
					nextBlockIdx++
					writeAnthropicSSEEvent(w, flusher, "content_block_start", map[string]any{
						"type":          "content_block_start",
						"index":         thinkingBlockIdx,
						"content_block": map[string]any{"type": "thinking", "thinking": ""},
					})
				}
				writeAnthropicSSEEvent(w, flusher, "content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": thinkingBlockIdx,
					"delta": map[string]any{"type": "thinking_delta", "thinking": reasoning},
				})
			}
			if choice.Delta.Content != "" {
				closeThinking()
				if textBlockIdx < 0 {
					textBlockIdx = nextBlockIdx
					nextBlockIdx++
					writeAnthropicSSEEvent(w, flusher, "content_block_start", map[string]any{
						"type":          "content_block_start",
						"index":         textBlockIdx,
						"content_block": map[string]any{"type": "text", "text": ""},
					})
				}
				writeAnthropicSSEEvent(w, flusher, "content_block_delta", map[string]any{
					"type":  "content_block_delta",
					"index": textBlockIdx,
					"delta": map[string]any{"type": "text_delta", "text": choice.Delta.Content},
				})
			}
			if choice.Delta.ToolCalls != nil {
				closeThinking()
				closeText()
				if b, mErr := json.Marshal(choice.Delta.ToolCalls); mErr == nil {
					var deltas []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					}
					if json.Unmarshal(b, &deltas) == nil {
						for _, d := range deltas {
							bIdx, exists := toolBlockIdx[d.Index]
							if !exists {
								bIdx = nextBlockIdx
								nextBlockIdx++
								toolBlockIdx[d.Index] = bIdx
								tcID := d.ID
								if tcID == "" {
									tcID = fmt.Sprintf("toolu_%d_%d", time.Now().UnixNano(), d.Index)
								}
								writeAnthropicSSEEvent(w, flusher, "content_block_start", map[string]any{
									"type":  "content_block_start",
									"index": bIdx,
									"content_block": map[string]any{
										"type":  "tool_use",
										"id":    tcID,
										"name":  d.Function.Name,
										"input": map[string]any{},
									},
								})
							}
							if d.Function.Arguments != "" {
								writeAnthropicSSEEvent(w, flusher, "content_block_delta", map[string]any{
									"type":  "content_block_delta",
									"index": bIdx,
									"delta": map[string]any{
										"type":         "input_json_delta",
										"partial_json": d.Function.Arguments,
									},
								})
							}
						}
					}
				}
			}
		}

		if sr.Stream.FirstChunk != nil {
			processChunk(sr.Stream.FirstChunk)
		}
		var streamErr error
		for {
			ch, nErr := sr.Stream.Next()
			if nErr == io.EOF {
				break
			}
			if nErr != nil {
				streamErr = nErr
				break
			}
			processChunk(ch)
		}

		closeThinking()
		closeText()
		for _, bIdx := range toolBlockIdx {
			writeAnthropicSSEEvent(w, flusher, "content_block_stop", map[string]any{
				"type":  "content_block_stop",
				"index": bIdx,
			})
		}
		if len(toolBlockIdx) > 0 {
			stopReason = "tool_use"
		}
		writeAnthropicSSEEvent(w, flusher, "message_delta", map[string]any{
			"type": "message_delta",
			"delta": map[string]any{
				"stop_reason":   stopReason,
				"stop_sequence": nil,
			},
			"usage": map[string]int{
				"input_tokens":  promptTok,
				"output_tokens": compTok,
			},
		})
		writeAnthropicSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})

		totalLat := time.Since(sr.StartTime).Milliseconds()
		routeID := sr.Route.ID
		costUSD := db.CalculateTokenCost(sr.Route.InputCostPer1M, sr.Route.OutputCostPer1M, promptTok, compTok)
		s.DB.RecordAPIKeyUsage(keyID, promptTok, compTok, costUSD)
		if s.KeyTPMLimiter != nil && (promptTok+compTok) > 0 {
			s.KeyTPMLimiter.Record(fmt.Sprintf("key:%d", keyID), promptTok+compTok)
		}
		errMsg := ""
		succ := true
		if streamErr != nil && !errors.Is(streamErr, r.Context().Err()) {
			errMsg = streamErr.Error()
			succ = false
		}
		_ = s.DB.InsertRequestLog(db.RequestLog{
			APIKeyID:              &keyID,
			RequestedModel:        chatReq.Model,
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

	// Non-streaming (or streaming disabled in router settings)
	wantSynthesizedSSE := chatReq.Stream && !streamingAllowed
	chatReq.Stream = false
	res, err := s.Engine.ExecuteChatWithOptions(r.Context(), &keyID, chatReq, opts)
	if err != nil {
		writeAnthropicRouterError(w, err)
		return
	}

	if s.KeyTPMLimiter != nil && res.Response != nil && res.Response.Usage != nil {
		s.KeyTPMLimiter.Record(fmt.Sprintf("key:%d", keyID), res.Response.Usage.PromptTokens+res.Response.Usage.CompletionTokens)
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
			w.Header().Set("X-Router-Cache", "MISS")
		}
	}

	anthResp := convertOpenAIResponseToAnthropic(res.Response, res.Route.ModelName)
	setRouterHeaders(w, res.Route, res.Attempts, reqCaps, reqLangs)
	if wantSynthesizedSSE {
		writeSynthesizedAnthropicSSE(w, anthResp)
		return
	}
	writeJSON(w, http.StatusOK, anthResp)
}

func writeSynthesizedAnthropicSSE(w http.ResponseWriter, resp anthropicResponse) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	flusher, _ := w.(http.Flusher)
	writeAnthropicSSEEvent(w, flusher, "message_start", map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            resp.ID,
			"type":          "message",
			"role":          "assistant",
			"model":         resp.Model,
			"content":       []any{},
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         map[string]int{"input_tokens": resp.Usage.InputTokens, "output_tokens": 0},
		},
	})
	for idx, block := range resp.Content {
		bType, _ := block["type"].(string)
		if bType == "tool_use" {
			writeAnthropicSSEEvent(w, flusher, "content_block_start", map[string]any{
				"type":  "content_block_start",
				"index": idx,
				"content_block": map[string]any{
					"type":  "tool_use",
					"id":    block["id"],
					"name":  block["name"],
					"input": map[string]any{},
				},
			})
			inpBytes, _ := json.Marshal(block["input"])
			writeAnthropicSSEEvent(w, flusher, "content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": idx,
				"delta": map[string]any{"type": "input_json_delta", "partial_json": string(inpBytes)},
			})
		} else {
			txt, _ := block["text"].(string)
			writeAnthropicSSEEvent(w, flusher, "content_block_start", map[string]any{
				"type":          "content_block_start",
				"index":         idx,
				"content_block": map[string]any{"type": "text", "text": ""},
			})
			writeAnthropicSSEEvent(w, flusher, "content_block_delta", map[string]any{
				"type":  "content_block_delta",
				"index": idx,
				"delta": map[string]any{"type": "text_delta", "text": txt},
			})
		}
		writeAnthropicSSEEvent(w, flusher, "content_block_stop", map[string]any{
			"type":  "content_block_stop",
			"index": idx,
		})
	}
	writeAnthropicSSEEvent(w, flusher, "message_delta", map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": resp.StopReason, "stop_sequence": nil},
		"usage": map[string]int{"input_tokens": resp.Usage.InputTokens, "output_tokens": resp.Usage.OutputTokens},
	})
	writeAnthropicSSEEvent(w, flusher, "message_stop", map[string]any{"type": "message_stop"})
}

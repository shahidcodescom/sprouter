package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type AnthropicAdapter struct {
	Client *http.Client
}

type anthropicSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
}

type anthropicContentBlock struct {
	Type   string           `json:"type"`
	Text   string           `json:"text,omitempty"`
	Source *anthropicSource `json:"source,omitempty"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
	Temperature *float64           `json:"temperature,omitempty"`
	TopP        *float64           `json:"top_p,omitempty"`
	Stream      bool               `json:"stream,omitempty"`
}

func (a *AnthropicAdapter) modelsEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/messages") {
		u = strings.TrimSuffix(u, "/messages")
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/models"
	}
	return u + "/v1/models"
}

func (a *AnthropicAdapter) ListModels(ctx context.Context, cfg ProviderConfig) ([]ModelInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.modelsEndpoint(cfg.BaseURL), nil)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}
	httpReq.Header.Set("x-api-key", cfg.APIKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)

	resp, err := a.Client.Do(httpReq)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: fmt.Sprintf("Network/transport error:\n%v", err)}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: err.Error(), RawResponse: err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, NewHTTPProviderError(resp, body)
	}

	var parsed struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"display_name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "invalid Anthropic models JSON", RawResponse: FormatRawHTTPResponse(resp, body)}
	}

	out := make([]ModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID == "" {
			continue
		}
		dn := m.DisplayName
		if dn == "" {
			dn = m.ID
		}
		out = append(out, ModelInfo{ID: m.ID, DisplayName: dn, OwnedBy: "anthropic"})
	}
	return out, nil
}

func (a *AnthropicAdapter) endpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/messages") {
		return u
	}
	if strings.HasSuffix(u, "/v1") {
		return u + "/messages"
	}
	return u + "/v1/messages"
}

func (a *AnthropicAdapter) translateRequest(cfg ProviderConfig, req ChatCompletionRequest, stream bool) (anthropicRequest, error) {
	var sysParts []string
	var msgs []anthropicMessage
	for _, m := range req.Messages {
		if m.Role == "system" {
			txt := ExtractTextContent(m.Content)
			if txt != "" {
				sysParts = append(sysParts, txt)
			}
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		if s, ok := m.Content.(string); ok {
			msgs = append(msgs, anthropicMessage{Role: role, Content: s})
			continue
		}
		parts := ParseContentParts(m.Content)
		if len(parts) == 0 {
			msgs = append(msgs, anthropicMessage{Role: role, Content: ExtractTextContent(m.Content)})
			continue
		}
		blocks := make([]anthropicContentBlock, 0, len(parts))
		for _, p := range parts {
			switch p.Kind {
			case MediaKindText:
				if p.Text != "" {
					blocks = append(blocks, anthropicContentBlock{Type: "text", Text: p.Text})
				}
			case MediaKindImage:
				if p.Base64Data != "" {
					mime := p.MimeType
					if mime == "" {
						mime = "image/png"
					}
					blocks = append(blocks, anthropicContentBlock{
						Type:   "image",
						Source: &anthropicSource{Type: "base64", MediaType: mime, Data: p.Base64Data},
					})
				} else if p.URL != "" {
					blocks = append(blocks, anthropicContentBlock{
						Type:   "image",
						Source: &anthropicSource{Type: "url", URL: p.URL},
					})
				}
			case MediaKindPDF:
				if p.Base64Data != "" {
					mime := p.MimeType
					if mime == "" {
						mime = "application/pdf"
					}
					blocks = append(blocks, anthropicContentBlock{
						Type:   "document",
						Source: &anthropicSource{Type: "base64", MediaType: mime, Data: p.Base64Data},
					})
				} else if p.URL != "" {
					blocks = append(blocks, anthropicContentBlock{
						Type:   "document",
						Source: &anthropicSource{Type: "url", URL: p.URL},
					})
				}
			case MediaKindAudio, MediaKindVideo:
				msg := fmt.Sprintf("anthropic messages API does not support %s input", p.Kind)
				return anthropicRequest{}, &ProviderError{
					StatusCode:  http.StatusBadRequest,
					Message:     msg,
					RawResponse: msg,
				}
			}
		}
		if len(blocks) == 0 {
			msgs = append(msgs, anthropicMessage{Role: role, Content: ExtractTextContent(m.Content)})
		} else {
			msgs = append(msgs, anthropicMessage{Role: role, Content: blocks})
		}
	}
	maxTok := 4096
	if req.MaxTokens != nil && *req.MaxTokens > 0 {
		maxTok = *req.MaxTokens
	}
	return anthropicRequest{
		Model:       cfg.ModelName,
		MaxTokens:   maxTok,
		System:      strings.Join(sysParts, "\n\n"),
		Messages:    msgs,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Stream:      stream,
	}, nil
}

func mapAnthropicStopReason(reason string) string {
	switch reason {
	case "max_tokens":
		return "length"
	default:
		return "stop"
	}
}

func (a *AnthropicAdapter) buildHTTPRequest(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest, stream bool) (*http.Request, error) {
	ar, err := a.translateRequest(cfg, req, stream)
	if err != nil {
		return nil, err
	}
	payload, err := json.Marshal(ar)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint(cfg.BaseURL), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", cfg.APIKey)
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)
	return httpReq, nil
}

func (a *AnthropicAdapter) Chat(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*ChatCompletionResponse, error) {
	httpReq, err := a.buildHTTPRequest(ctx, cfg, req, false)
	if err != nil {
		if pe, ok := err.(*ProviderError); ok {
			return nil, pe
		}
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}

	resp, err := a.Client.Do(httpReq)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: fmt.Sprintf("Network/transport error:\n%v", err)}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: err.Error(), RawResponse: err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, NewHTTPProviderError(resp, body)
	}

	var ar struct {
		ID         string `json:"id"`
		Model      string `json:"model"`
		StopReason string `json:"stop_reason"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Usage struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &ar); err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "invalid Anthropic JSON", RawResponse: FormatRawHTTPResponse(resp, body)}
	}

	var texts []string
	for _, c := range ar.Content {
		if c.Type == "text" {
			texts = append(texts, c.Text)
		}
	}
	model := ar.Model
	if model == "" {
		model = cfg.ModelName
	}
	id := ar.ID
	if id == "" {
		id = fmt.Sprintf("chatcmpl-anth-%d", time.Now().UnixNano())
	}

	return &ChatCompletionResponse{
		ID:      id,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   model,
		Choices: []ChatChoice{{
			Index:        0,
			Message:      ChatMessage{Role: "assistant", Content: strings.Join(texts, "")},
			FinishReason: mapAnthropicStopReason(ar.StopReason),
		}},
		Usage: &Usage{
			PromptTokens:     ar.Usage.InputTokens,
			CompletionTokens: ar.Usage.OutputTokens,
			TotalTokens:      ar.Usage.InputTokens + ar.Usage.OutputTokens,
		},
	}, nil
}

func (a *AnthropicAdapter) ChatStream(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*StreamHandle, error) {
	httpReq, err := a.buildHTTPRequest(ctx, cfg, req, true)
	if err != nil {
		if pe, ok := err.(*ProviderError); ok {
			return nil, pe
		}
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}

	resp, err := a.Client.Do(httpReq)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: fmt.Sprintf("Network/transport error:\n%v", err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		return nil, NewHTTPProviderError(resp, body)
	}

	reader := bufio.NewReader(resp.Body)
	msgID := fmt.Sprintf("chatcmpl-anth-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	var inputTokens, outputTokens int
	var currentEvent string

	readNext := func() (*ChatCompletionChunk, error) {
		for {
			line, err := reader.ReadString('\n')
			if err != nil && len(line) == 0 {
				if err == io.EOF {
					return nil, io.EOF
				}
				return nil, err
			}
			line = strings.TrimSpace(line)
			if line == "" {
				if err == io.EOF {
					return nil, io.EOF
				}
				continue
			}
			if strings.HasPrefix(line, "event:") {
				currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			var payload map[string]any
			if uErr := json.Unmarshal([]byte(data), &payload); uErr != nil {
				continue
			}
			evType, _ := payload["type"].(string)
			if evType == "" {
				evType = currentEvent
			}

			switch evType {
			case "error":
				return nil, &ProviderError{
					StatusCode:  http.StatusBadGateway,
					Message:     ExtractErrorMessage([]byte(data), "anthropic stream error"),
					RawResponse: data,
				}
			case "message_start":
				if m, ok := payload["message"].(map[string]any); ok {
					if id, ok := m["id"].(string); ok && id != "" {
						msgID = id
					}
					if u, ok := m["usage"].(map[string]any); ok {
						if it, ok := u["input_tokens"].(float64); ok {
							inputTokens = int(it)
						}
					}
				}
				return &ChatCompletionChunk{
					ID:      msgID,
					Object:  "chat.completion.chunk",
					Created: created,
					Model:   cfg.ModelName,
					Choices: []StreamChoice{{Index: 0, Delta: StreamDelta{Role: "assistant"}}},
				}, nil
			case "content_block_delta":
				if d, ok := payload["delta"].(map[string]any); ok {
					if txt, ok := d["text"].(string); ok && txt != "" {
						return &ChatCompletionChunk{
							ID:      msgID,
							Object:  "chat.completion.chunk",
							Created: created,
							Model:   cfg.ModelName,
							Choices: []StreamChoice{{Index: 0, Delta: StreamDelta{Content: txt}}},
						}, nil
					}
				}
			case "message_delta":
				fr := "stop"
				if d, ok := payload["delta"].(map[string]any); ok {
					if sr, ok := d["stop_reason"].(string); ok && sr != "" {
						fr = mapAnthropicStopReason(sr)
					}
				}
				if u, ok := payload["usage"].(map[string]any); ok {
					if ot, ok := u["output_tokens"].(float64); ok {
						outputTokens = int(ot)
					}
				}
				var usage *Usage
				if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
					usage = &Usage{
						PromptTokens:     inputTokens,
						CompletionTokens: outputTokens,
						TotalTokens:      inputTokens + outputTokens,
					}
				}
				return &ChatCompletionChunk{
					ID:      msgID,
					Object:  "chat.completion.chunk",
					Created: created,
					Model:   cfg.ModelName,
					Choices: []StreamChoice{{Index: 0, Delta: StreamDelta{}, FinishReason: &fr}},
					Usage:   usage,
				}, nil
			case "message_stop":
				return nil, io.EOF
			}
		}
	}

	firstChunk, err := readNext()
	if err != nil {
		_ = resp.Body.Close()
		if pe, ok := err.(*ProviderError); ok {
			return nil, pe
		}
		return nil, &ProviderError{StatusCode: http.StatusBadGateway, Message: err.Error(), RawResponse: err.Error()}
	}

	return &StreamHandle{
		FirstChunk: firstChunk,
		nextFn:     readNext,
		closeFn:    resp.Body.Close,
	}, nil
}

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

// OpenAIAdapter supports OpenAI (ChatGPT), OpenRouter, NVIDIA NIM, Ollama (/v1), and Custom OpenAI-compatible endpoints.
type OpenAIAdapter struct {
	Client      *http.Client
	SiteBaseURL string
}

func (a *OpenAIAdapter) modelsEndpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/chat/completions") {
		u = strings.TrimSuffix(u, "/chat/completions")
	}
	if strings.HasSuffix(u, "/models") {
		return u
	}
	if strings.HasSuffix(u, "/v1") || strings.Contains(u, "/v1/") || strings.HasSuffix(u, "/v1beta/openai") {
		return u + "/models"
	}
	return u + "/v1/models"
}

func (a *OpenAIAdapter) ListModels(ctx context.Context, cfg ProviderConfig) ([]ModelInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.modelsEndpoint(cfg.BaseURL), nil)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}
	if cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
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
		// Ollama fallback to native /api/tags if /v1/models is unavailable
		if cfg.ProviderType == "ollama" {
			if tagsModels, ok := a.listOllamaTags(ctx, cfg); ok {
				return tagsModels, nil
			}
		}
		return nil, NewHTTPProviderError(resp, body)
	}

	var parsed struct {
		Data []struct {
			ID      string `json:"id"`
			Name    string `json:"name"`
			OwnedBy string `json:"owned_by"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "invalid models JSON", RawResponse: FormatRawHTTPResponse(resp, body)}
	}

	out := make([]ModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		if m.ID == "" {
			continue
		}
		dn := m.Name
		if dn == "" {
			dn = m.ID
		}
		out = append(out, ModelInfo{
			ID:          m.ID,
			DisplayName: dn,
			OwnedBy:     m.OwnedBy,
		})
	}
	return out, nil
}

func (a *OpenAIAdapter) listOllamaTags(ctx context.Context, cfg ProviderConfig) ([]ModelInfo, bool) {
	u := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	u = strings.TrimSuffix(u, "/v1")
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, u+"/api/tags", nil)
	if err != nil {
		return nil, false
	}
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)
	resp, err := a.Client.Do(httpReq)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, false
	}
	var parsed struct {
		Models []struct {
			Name  string `json:"name"`
			Model string `json:"model"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, false
	}
	out := make([]ModelInfo, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		id := m.Name
		if id == "" {
			id = m.Model
		}
		if id != "" {
			out = append(out, ModelInfo{ID: id, DisplayName: id, OwnedBy: "ollama"})
		}
	}
	return out, true
}

func (a *OpenAIAdapter) endpoint(baseURL string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(u, "/chat/completions") {
		return u
	}
	if strings.HasSuffix(u, "/v1") || strings.Contains(u, "/v1/") || strings.HasSuffix(u, "/v1beta/openai") {
		return u + "/chat/completions"
	}
	return u + "/v1/chat/completions"
}

func (a *OpenAIAdapter) buildHTTPRequest(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest, stream bool) (*http.Request, error) {
	reqCopy := req
	reqCopy.Model = cfg.ModelName
	reqCopy.Stream = stream
	if len(req.Messages) > 0 {
		msgs := make([]ChatMessage, len(req.Messages))
		for i, m := range req.Messages {
			m.Content = NormalizeOpenAIContent(m.Content)
			msgs[i] = m
		}
		reqCopy.Messages = msgs
	}

	payload, err := json.Marshal(reqCopy)
	if err != nil {
		return nil, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.endpoint(cfg.BaseURL), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	if cfg.ProviderType == "openrouter" {
		if _, ok := cfg.ExtraHeaders["HTTP-Referer"]; !ok {
			referer := strings.TrimSpace(a.SiteBaseURL)
			if referer == "" {
				referer = "https://sprouter.local"
			}
			httpReq.Header.Set("HTTP-Referer", referer)
		}
		if _, ok := cfg.ExtraHeaders["X-Title"]; !ok {
			httpReq.Header.Set("X-Title", "Sprouter")
		}
	}
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)
	return httpReq, nil
}

func (a *OpenAIAdapter) Chat(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*ChatCompletionResponse, error) {
	httpReq, err := a.buildHTTPRequest(ctx, cfg, req, false)
	if err != nil {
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

	var parsed ChatCompletionResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{
			StatusCode:  resp.StatusCode,
			Message:     "invalid JSON from provider",
			RawResponse: FormatRawHTTPResponse(resp, body),
		}
	}
	if len(parsed.Choices) == 0 {
		return nil, &ProviderError{
			StatusCode:  resp.StatusCode,
			Message:     "provider returned empty choices",
			RawResponse: FormatRawHTTPResponse(resp, body),
		}
	}
	if parsed.Object == "" {
		parsed.Object = "chat.completion"
	}
	if parsed.Created == 0 {
		parsed.Created = time.Now().Unix()
	}
	if parsed.Model == "" {
		parsed.Model = cfg.ModelName
	}
	return &parsed, nil
}

func (a *OpenAIAdapter) ChatStream(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*StreamHandle, error) {
	httpReq, err := a.buildHTTPRequest(ctx, cfg, req, true)
	if err != nil {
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
			if line == "" || strings.HasPrefix(line, ":") {
				if err == io.EOF {
					return nil, io.EOF
				}
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				// Some providers return plain JSON error body even on 200
				if strings.HasPrefix(line, "{") {
					var errEnvelope map[string]any
					if json.Unmarshal([]byte(line), &errEnvelope) == nil {
						if _, hasErr := errEnvelope["error"]; hasErr {
							return nil, &ProviderError{
								StatusCode:  http.StatusBadGateway,
								Message:     ExtractErrorMessage([]byte(line), "stream error"),
								RawResponse: line,
							}
						}
					}
				}
				if err == io.EOF {
					return nil, io.EOF
				}
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				return nil, io.EOF
			}
			var errCheck map[string]any
			if json.Unmarshal([]byte(data), &errCheck) == nil {
				if _, hasErr := errCheck["error"]; hasErr {
					return nil, &ProviderError{
						StatusCode:  http.StatusBadGateway,
						Message:     ExtractErrorMessage([]byte(data), "stream error"),
						RawResponse: data,
					}
				}
			}
			var chunk ChatCompletionChunk
			if uErr := json.Unmarshal([]byte(data), &chunk); uErr != nil {
				if err == io.EOF {
					return nil, io.EOF
				}
				continue
			}
			if chunk.Object == "" {
				chunk.Object = "chat.completion.chunk"
			}
			if chunk.Created == 0 {
				chunk.Created = time.Now().Unix()
			}
			if chunk.Model == "" {
				chunk.Model = cfg.ModelName
			}
			return &chunk, nil
		}
	}

	// Wait for the first valid chunk before committing HTTP 200 to the downstream client.
	firstChunk, err := readNext()
	if err != nil {
		_ = resp.Body.Close()
		if pe, ok := err.(*ProviderError); ok {
			return nil, pe
		}
		msg := "upstream stream closed before sending any data"
		if err != io.EOF {
			msg = err.Error()
		}
		return nil, &ProviderError{
			StatusCode:  http.StatusBadGateway,
			Message:     msg,
			RawResponse: msg,
		}
	}

	return &StreamHandle{
		FirstChunk: firstChunk,
		nextFn:     readNext,
		closeFn:    resp.Body.Close,
	}, nil
}

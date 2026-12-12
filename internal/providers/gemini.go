package providers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type GeminiAdapter struct {
	Client *http.Client
}

type geminiInlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

type geminiFileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri"`
}

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	Thought    bool              `json:"thought,omitempty"`
	InlineData *geminiInlineData `json:"inlineData,omitempty"`
	FileData   *geminiFileData   `json:"fileData,omitempty"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenConfig struct {
	Temperature     *float64 `json:"temperature,omitempty"`
	TopP            *float64 `json:"topP,omitempty"`
	MaxOutputTokens *int     `json:"maxOutputTokens,omitempty"`
	StopSequences   []string `json:"stopSequences,omitempty"`
}

type geminiRequest struct {
	SystemInstruction *geminiContent   `json:"systemInstruction,omitempty"`
	Contents          []geminiContent  `json:"contents"`
	GenerationConfig  *geminiGenConfig `json:"generationConfig,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata *struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
		TotalTokenCount      int `json:"totalTokenCount"`
	} `json:"usageMetadata"`
}

func (g *GeminiAdapter) modelsEndpoint(baseURL, apiKey string) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(u, "/v1beta") && !strings.HasSuffix(u, "/v1") {
		u += "/v1beta"
	}
	q := url.Values{}
	q.Set("pageSize", "100")
	if apiKey != "" {
		q.Set("key", apiKey)
	}
	return fmt.Sprintf("%s/models?%s", u, q.Encode())
}

func (g *GeminiAdapter) ListModels(ctx context.Context, cfg ProviderConfig) ([]ModelInfo, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, g.modelsEndpoint(cfg.BaseURL, cfg.APIKey), nil)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)

	resp, err := g.Client.Do(httpReq)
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
		Models []struct {
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "invalid Gemini models JSON", RawResponse: FormatRawHTTPResponse(resp, body)}
	}

	out := make([]ModelInfo, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if len(m.SupportedGenerationMethods) > 0 {
			supportsChat := false
			for _, method := range m.SupportedGenerationMethods {
				if method == "generateContent" {
					supportsChat = true
					break
				}
			}
			if !supportsChat {
				continue
			}
		}
		id := strings.TrimPrefix(m.Name, "models/")
		if id == "" {
			continue
		}
		dn := m.DisplayName
		if dn == "" {
			dn = id
		}
		out = append(out, ModelInfo{ID: id, DisplayName: dn, OwnedBy: "google"})
	}
	return out, nil
}

func (g *GeminiAdapter) endpoint(baseURL, modelName, apiKey string, stream bool) string {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if !strings.HasSuffix(u, "/v1beta") && !strings.HasSuffix(u, "/v1") {
		u += "/v1beta"
	}
	model := strings.TrimPrefix(modelName, "models/")
	action := "generateContent"
	q := url.Values{}
	if stream {
		action = "streamGenerateContent"
		q.Set("alt", "sse")
	}
	if apiKey != "" {
		q.Set("key", apiKey)
	}
	full := fmt.Sprintf("%s/models/%s:%s", u, url.PathEscape(model), action)
	if enc := q.Encode(); enc != "" {
		full += "?" + enc
	}
	return full
}

func (g *GeminiAdapter) translateRequest(req ChatCompletionRequest) geminiRequest {
	var sysParts []geminiPart
	var contents []geminiContent
	for _, m := range req.Messages {
		if m.Role == "system" {
			txt := ExtractTextContent(m.Content)
			if txt != "" {
				sysParts = append(sysParts, geminiPart{Text: txt})
			}
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parsed := ParseContentParts(m.Content)
		if len(parsed) == 0 {
			contents = append(contents, geminiContent{
				Role:  role,
				Parts: []geminiPart{{Text: ExtractTextContent(m.Content)}},
			})
			continue
		}
		parts := make([]geminiPart, 0, len(parsed))
		for _, p := range parsed {
			switch p.Kind {
			case MediaKindText:
				if p.Text != "" {
					parts = append(parts, geminiPart{Text: p.Text})
				}
			case MediaKindImage, MediaKindAudio, MediaKindPDF, MediaKindVideo:
				if p.Base64Data != "" {
					mime := p.MimeType
					if mime == "" {
						switch p.Kind {
						case MediaKindImage:
							mime = "image/png"
						case MediaKindAudio:
							mime = AudioFormatToMime(p.AudioFormat)
						case MediaKindPDF:
							mime = "application/pdf"
						case MediaKindVideo:
							mime = "video/mp4"
						}
					}
					parts = append(parts, geminiPart{
						InlineData: &geminiInlineData{MimeType: mime, Data: p.Base64Data},
					})
				} else if p.URL != "" {
					parts = append(parts, geminiPart{
						FileData: &geminiFileData{MimeType: p.MimeType, FileURI: p.URL},
					})
				}
			}
		}
		if len(parts) == 0 {
			parts = []geminiPart{{Text: ExtractTextContent(m.Content)}}
		}
		contents = append(contents, geminiContent{
			Role:  role,
			Parts: parts,
		})
	}
	var sysInstr *geminiContent
	if len(sysParts) > 0 {
		sysInstr = &geminiContent{Parts: sysParts}
	}

	var gc *geminiGenConfig
	if req.Temperature != nil || req.TopP != nil || req.MaxTokens != nil {
		gc = &geminiGenConfig{
			Temperature:     req.Temperature,
			TopP:            req.TopP,
			MaxOutputTokens: req.MaxTokens,
		}
	}
	return geminiRequest{
		SystemInstruction: sysInstr,
		Contents:          contents,
		GenerationConfig:  gc,
	}
}

func mapGeminiFinishReason(r string) string {
	switch r {
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION":
		return "content_filter"
	default:
		return "stop"
	}
}

func (g *GeminiAdapter) Chat(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*ChatCompletionResponse, error) {
	gr := g.translateRequest(req)
	payload, err := json.Marshal(gr)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint(cfg.BaseURL, cfg.ModelName, cfg.APIKey, false), bytes.NewReader(payload))
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)

	resp, err := g.Client.Do(httpReq)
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

	var parsed geminiResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "invalid Gemini JSON", RawResponse: FormatRawHTTPResponse(resp, body)}
	}
	if len(parsed.Candidates) == 0 {
		return nil, &ProviderError{StatusCode: resp.StatusCode, Message: "Gemini returned no candidates", RawResponse: FormatRawHTTPResponse(resp, body)}
	}

	var texts []string
	for _, p := range parsed.Candidates[0].Content.Parts {
		if !p.Thought && p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	var usage *Usage
	if parsed.UsageMetadata != nil {
		usage = &Usage{
			PromptTokens:     parsed.UsageMetadata.PromptTokenCount,
			CompletionTokens: parsed.UsageMetadata.CandidatesTokenCount,
			TotalTokens:      parsed.UsageMetadata.TotalTokenCount,
		}
	}

	return &ChatCompletionResponse{
		ID:      fmt.Sprintf("chatcmpl-gem-%d", time.Now().UnixNano()),
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   cfg.ModelName,
		Choices: []ChatChoice{{
			Index:        0,
			Message:      ChatMessage{Role: "assistant", Content: strings.Join(texts, "")},
			FinishReason: mapGeminiFinishReason(parsed.Candidates[0].FinishReason),
		}},
		Usage: usage,
	}, nil
}

func (g *GeminiAdapter) ChatStream(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*StreamHandle, error) {
	gr := g.translateRequest(req)
	payload, err := json.Marshal(gr)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.endpoint(cfg.BaseURL, cfg.ModelName, cfg.APIKey, true), bytes.NewReader(payload))
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: err.Error()}
	}
	httpReq.Header.Set("Content-Type", "application/json")
	ApplyExtraHeaders(httpReq, cfg.ExtraHeaders)

	resp, err := g.Client.Do(httpReq)
	if err != nil {
		return nil, &ProviderError{Message: err.Error(), RawResponse: fmt.Sprintf("Network/transport error:\n%v", err)}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		_ = resp.Body.Close()
		return nil, NewHTTPProviderError(resp, body)
	}

	reader := bufio.NewReader(resp.Body)
	msgID := fmt.Sprintf("chatcmpl-gem-%d", time.Now().UnixNano())
	created := time.Now().Unix()
	sentRole := false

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
			if line == "" || !strings.HasPrefix(line, "data:") {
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
						Message:     ExtractErrorMessage([]byte(data), "gemini stream error"),
						RawResponse: data,
					}
				}
			}

			var parsed geminiResponse
			if uErr := json.Unmarshal([]byte(data), &parsed); uErr != nil {
				continue
			}
			if len(parsed.Candidates) == 0 {
				continue
			}
			var texts, thoughts []string
			for _, p := range parsed.Candidates[0].Content.Parts {
				if p.Thought {
					thoughts = append(thoughts, p.Text)
				} else {
					texts = append(texts, p.Text)
				}
			}
			txt := strings.Join(texts, "")
			thoughtTxt := strings.Join(thoughts, "")
			delta := StreamDelta{Content: txt, ReasoningContent: thoughtTxt}
			if !sentRole {
				delta.Role = "assistant"
				sentRole = true
			}
			var fr *string
			if parsed.Candidates[0].FinishReason != "" {
				mapped := mapGeminiFinishReason(parsed.Candidates[0].FinishReason)
				fr = &mapped
			}
			var usage *Usage
			if parsed.UsageMetadata != nil && req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
				usage = &Usage{
					PromptTokens:     parsed.UsageMetadata.PromptTokenCount,
					CompletionTokens: parsed.UsageMetadata.CandidatesTokenCount,
					TotalTokens:      parsed.UsageMetadata.TotalTokenCount,
				}
			}
			return &ChatCompletionChunk{
				ID:      msgID,
				Object:  "chat.completion.chunk",
				Created: created,
				Model:   cfg.ModelName,
				Choices: []StreamChoice{{Index: 0, Delta: delta, FinishReason: fr}},
				Usage:   usage,
			}, nil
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

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type ProviderConfig struct {
	ProviderID   int64
	ProviderName string
	ProviderType string
	BaseURL      string
	APIKey       string
	ModelName    string
	ExtraHeaders map[string]string
}

type StreamOptions struct {
	IncludeUsage bool `json:"include_usage,omitempty"`
}

type ChatMessage struct {
	Role       string `json:"role"`
	Content    any    `json:"content"`
	Name       string `json:"name,omitempty"`
	ToolCalls  any    `json:"tool_calls,omitempty"`
	ToolCallID string `json:"tool_call_id,omitempty"`
}

type ChatCompletionRequest struct {
	Model            string         `json:"model"`
	Messages         []ChatMessage  `json:"messages"`
	Temperature      *float64       `json:"temperature,omitempty"`
	TopP             *float64       `json:"top_p,omitempty"`
	MaxTokens        *int           `json:"max_tokens,omitempty"`
	Stream           bool           `json:"stream,omitempty"`
	StreamOptions    *StreamOptions `json:"stream_options,omitempty"`
	Stop             any            `json:"stop,omitempty"`
	PresencePenalty  *float64       `json:"presence_penalty,omitempty"`
	FrequencyPenalty *float64       `json:"frequency_penalty,omitempty"`
	Tools            any            `json:"tools,omitempty"`
	ToolChoice       any            `json:"tool_choice,omitempty"`
	ResponseFormat   any            `json:"response_format,omitempty"`
	User             string         `json:"user,omitempty"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ChatChoice struct {
	Index        int         `json:"index"`
	Message      ChatMessage `json:"message"`
	FinishReason string      `json:"finish_reason"`
}

type ChatCompletionResponse struct {
	ID      string       `json:"id"`
	Object  string       `json:"object"`
	Created int64        `json:"created"`
	Model   string       `json:"model"`
	Choices []ChatChoice `json:"choices"`
	Usage   *Usage       `json:"usage,omitempty"`
}

type StreamDelta struct {
	Role             string `json:"role,omitempty"`
	Content          string `json:"content,omitempty"`
	ReasoningContent string `json:"reasoning_content,omitempty"`
	Reasoning        string `json:"reasoning,omitempty"`
	ToolCalls        any    `json:"tool_calls,omitempty"`
}

type StreamChoice struct {
	Index        int         `json:"index"`
	Delta        StreamDelta `json:"delta"`
	FinishReason *string     `json:"finish_reason"`
}

type ChatCompletionChunk struct {
	ID      string         `json:"id"`
	Object  string         `json:"object"`
	Created int64          `json:"created"`
	Model   string         `json:"model"`
	Choices []StreamChoice `json:"choices"`
	Usage   *Usage         `json:"usage,omitempty"`
}

type StreamHandle struct {
	FirstChunk *ChatCompletionChunk
	nextFn     func() (*ChatCompletionChunk, error)
	closeFn    func() error
}

func (s *StreamHandle) Next() (*ChatCompletionChunk, error) {
	if s.nextFn == nil {
		return nil, io.EOF
	}
	return s.nextFn()
}

func (s *StreamHandle) Close() error {
	if s.closeFn != nil {
		return s.closeFn()
	}
	return nil
}

func WrapStreamClose(inner *StreamHandle, fn func() error) *StreamHandle {
	return &StreamHandle{
		FirstChunk: inner.FirstChunk,
		nextFn:     inner.nextFn,
		closeFn:    fn,
	}
}

type ProviderError struct {
	StatusCode    int
	Message       string
	RawResponse   string
	RetryAfterSec int
}

// ParseRetryAfter extracts a cooldown duration in seconds from HTTP Retry-After
// (integer seconds or HTTP-date) or X-RateLimit-Reset headers.
func ParseRetryAfter(h http.Header) int {
	if h == nil {
		return 0
	}
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
			if sec > 3600 {
				return 3600
			}
			return sec
		}
		if t, err := http.ParseTime(raw); err == nil {
			sec := int(time.Until(t).Seconds()) + 1
			if sec > 0 {
				if sec > 3600 {
					return 3600
				}
				return sec
			}
		}
	}
	return 0
}

// NewHTTPProviderError builds a ProviderError from a non-2xx HTTP response,
// extracting the error message, formatted raw response, and Retry-After seconds.
func NewHTTPProviderError(resp *http.Response, body []byte) *ProviderError {
	return &ProviderError{
		StatusCode:    resp.StatusCode,
		Message:       ExtractErrorMessage(body, http.StatusText(resp.StatusCode)),
		RawResponse:   FormatRawHTTPResponse(resp, body),
		RetryAfterSec: ParseRetryAfter(resp.Header),
	}
}

func (e *ProviderError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Message)
	}
	return e.Message
}

type ModelInfo struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
	OwnedBy     string `json:"owned_by,omitempty"`
}

type Adapter interface {
	Chat(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*ChatCompletionResponse, error)
	ChatStream(ctx context.Context, cfg ProviderConfig, req ChatCompletionRequest) (*StreamHandle, error)
	ListModels(ctx context.Context, cfg ProviderConfig) ([]ModelInfo, error)
}

func ExtractTextContent(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if t, _ := m["type"].(string); t == "text" {
					if txt, ok := m["text"].(string); ok {
						parts = append(parts, txt)
					}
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

func FormatRawHTTPResponse(resp *http.Response, body []byte) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("HTTP %d %s\n", resp.StatusCode, http.StatusText(resp.StatusCode)))
	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "content-type" || lk == "x-request-id" || lk == "retry-after" || strings.HasPrefix(lk, "x-ratelimit") || lk == "date" {
			sb.WriteString(fmt.Sprintf("%s: %s\n", k, strings.Join(vals, ", ")))
		}
	}
	sb.WriteString("\n")
	bodyStr := strings.TrimSpace(string(body))
	if len(bodyStr) > 16384 {
		bodyStr = bodyStr[:16384] + "\n... [truncated]"
	}
	sb.WriteString(bodyStr)
	return sb.String()
}

func ExtractErrorMessage(body []byte, fallback string) string {
	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err == nil {
		if errObj, ok := parsed["error"].(map[string]any); ok {
			if msg, ok := errObj["message"].(string); ok && msg != "" {
				return msg
			}
		}
		if msg, ok := parsed["message"].(string); ok && msg != "" {
			return msg
		}
		if detail, ok := parsed["detail"].(string); ok && detail != "" {
			return detail
		}
	}
	s := strings.TrimSpace(string(body))
	if s != "" {
		if len(s) > 220 {
			s = s[:220] + "..."
		}
		return s
	}
	return fallback
}

func ApplyExtraHeaders(req *http.Request, headers map[string]string) {
	for k, v := range headers {
		if strings.TrimSpace(k) != "" {
			req.Header.Set(k, v)
		}
	}
}

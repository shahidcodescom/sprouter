package providers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGeminiTranslateMultimodalAllMediaTypes(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}]},"finishReason":"STOP"}]}`))
	}))
	defer srv.Close()

	adapter := &GeminiAdapter{Client: srv.Client()}
	req := ChatCompletionRequest{
		Model: "gemini-2.5-flash",
		Messages: []ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "analyze all"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,SU1H"}},
					map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": "QVVE", "format": "mp3"}},
					map[string]any{"type": "file", "file": map[string]any{"filename": "doc.pdf", "file_data": "data:application/pdf;base64,UERG"}},
					map[string]any{"type": "video_url", "video_url": map[string]any{"url": "data:video/mp4;base64,VklE"}},
				},
			},
		},
	}

	resp, err := adapter.Chat(context.Background(), ProviderConfig{
		ProviderType: "gemini",
		BaseURL:      srv.URL + "/v1beta",
		APIKey:       "k",
		ModelName:    "gemini-2.5-flash",
	}, req)
	if err != nil {
		t.Fatalf("gemini multimodal chat failed: %v", err)
	}
	if resp.Choices[0].Message.Content != "ok" {
		t.Fatalf("unexpected response: %+v", resp)
	}

	contents, _ := captured["contents"].([]any)
	if len(contents) != 1 {
		t.Fatalf("expected 1 content, got %d", len(contents))
	}
	parts, _ := contents[0].(map[string]any)["parts"].([]any)
	if len(parts) != 5 {
		t.Fatalf("expected 5 Gemini parts (text+image+audio+pdf+video), got %d: %+v", len(parts), parts)
	}

	checkInline := func(idx int, wantMime, wantData string) {
		p := parts[idx].(map[string]any)
		inl, ok := p["inlineData"].(map[string]any)
		if !ok {
			t.Fatalf("part %d missing inlineData: %+v", idx, p)
		}
		if inl["mimeType"] != wantMime || inl["data"] != wantData {
			t.Fatalf("part %d expected (%s, %s), got (%v, %v)", idx, wantMime, wantData, inl["mimeType"], inl["data"])
		}
	}
	checkInline(1, "image/png", "SU1H")
	checkInline(2, "audio/mpeg", "QVVE")
	checkInline(3, "application/pdf", "UERG")
	checkInline(4, "video/mp4", "VklE")
}

func TestAnthropicTranslateImageAndPDFAndRejectUnsupported(t *testing.T) {
	var captured map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &captured)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m1","model":"claude-3-5-sonnet-latest","stop_reason":"end_turn","content":[{"type":"text","text":"done"}],"usage":{"input_tokens":10,"output_tokens":2}}`))
	}))
	defer srv.Close()

	adapter := &AnthropicAdapter{Client: srv.Client()}
	req := ChatCompletionRequest{
		Model: "claude-3-5-sonnet-latest",
		Messages: []ChatMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "review image and pdf"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/jpeg;base64,SlBH"}},
					map[string]any{"type": "file", "file": map[string]any{"filename": "spec.pdf", "file_data": "data:application/pdf;base64,UERG"}},
				},
			},
		},
	}

	resp, err := adapter.Chat(context.Background(), ProviderConfig{
		ProviderType: "anthropic",
		BaseURL:      srv.URL + "/v1",
		APIKey:       "k",
		ModelName:    "claude-3-5-sonnet-latest",
	}, req)
	if err != nil {
		t.Fatalf("anthropic image+pdf failed: %v", err)
	}
	if resp.Choices[0].Message.Content != "done" {
		t.Fatalf("unexpected response: %+v", resp)
	}

	msgs, _ := captured["messages"].([]any)
	blocks, _ := msgs[0].(map[string]any)["content"].([]any)
	if len(blocks) != 3 {
		t.Fatalf("expected 3 content blocks, got %d: %+v", len(blocks), blocks)
	}
	if blocks[1].(map[string]any)["type"] != "image" {
		t.Fatalf("expected block 1 type image, got %+v", blocks[1])
	}
	docBlock := blocks[2].(map[string]any)
	if docBlock["type"] != "document" {
		t.Fatalf("expected block 2 type document, got %+v", docBlock)
	}
	docSrc := docBlock["source"].(map[string]any)
	if docSrc["type"] != "base64" || docSrc["media_type"] != "application/pdf" || docSrc["data"] != "UERG" {
		t.Fatalf("unexpected document source: %+v", docSrc)
	}

	// Audio/video should fail cleanly with ProviderError so the router can fall back
	_, err = adapter.Chat(context.Background(), ProviderConfig{
		ProviderType: "anthropic",
		BaseURL:      srv.URL + "/v1",
		APIKey:       "k",
		ModelName:    "claude-3-5-sonnet-latest",
	}, ChatCompletionRequest{
		Model: "claude-3-5-sonnet-latest",
		Messages: []ChatMessage{
			{Role: "user", Content: []any{map[string]any{"type": "video_url", "video_url": map[string]any{"url": "data:video/mp4;base64,VklE"}}}},
		},
	})
	if err == nil {
		t.Fatalf("expected ProviderError when sending video to Anthropic")
	}
}

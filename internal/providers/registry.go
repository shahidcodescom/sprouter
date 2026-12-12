package providers

import (
	"net"
	"net/http"
	"time"
)

type ProviderPreset struct {
	Type           string   `json:"type"`
	Label          string   `json:"label"`
	DefaultBaseURL string   `json:"default_base_url"`
	RequiresKey    bool     `json:"requires_key"`
	SampleModels   []string `json:"sample_models"`
}

func Presets() []ProviderPreset {
	return []ProviderPreset{
		{
			Type:           "openai",
			Label:          "OpenAI (ChatGPT)",
			DefaultBaseURL: "https://api.openai.com/v1",
			RequiresKey:    true,
			SampleModels:   []string{"gpt-4o", "gpt-4o-mini", "o3-mini", "gpt-4.1"},
		},
		{
			Type:           "gemini",
			Label:          "Google Gemini",
			DefaultBaseURL: "https://generativelanguage.googleapis.com/v1beta",
			RequiresKey:    true,
			SampleModels:   []string{"gemini-2.5-flash", "gemini-2.5-pro", "gemini-2.0-flash"},
		},
		{
			Type:           "anthropic",
			Label:          "Anthropic Claude",
			DefaultBaseURL: "https://api.anthropic.com/v1",
			RequiresKey:    true,
			SampleModels:   []string{"claude-sonnet-4-20250514", "claude-3-5-sonnet-latest", "claude-3-5-haiku-latest"},
		},
		{
			Type:           "openrouter",
			Label:          "OpenRouter",
			DefaultBaseURL: "https://openrouter.ai/api/v1",
			RequiresKey:    true,
			SampleModels:   []string{"openai/gpt-4o", "anthropic/claude-3.5-sonnet", "meta-llama/llama-3.3-70b-instruct"},
		},
		{
			Type:           "ollama",
			Label:          "Ollama (Local)",
			DefaultBaseURL: "http://localhost:11434/v1",
			RequiresKey:    false,
			SampleModels:   []string{"llama3.2", "qwen2.5:14b", "mistral", "deepseek-r1:8b"},
		},
		{
			Type:           "nvidia",
			Label:          "NVIDIA NIM",
			DefaultBaseURL: "https://integrate.api.nvidia.com/v1",
			RequiresKey:    true,
			SampleModels:   []string{"meta/llama-3.3-70b-instruct", "deepseek-ai/deepseek-r1", "nvidia/llama-3.1-nemotron-70b-instruct"},
		},
		{
			Type:           "custom",
			Label:          "Custom OpenAI-Compatible",
			DefaultBaseURL: "https://api.example.com/v1",
			RequiresKey:    true,
			SampleModels:   []string{"custom-model"},
		},
	}
}

type Registry struct {
	openai    *OpenAIAdapter
	anthropic *AnthropicAdapter
	gemini    *GeminiAdapter
}

func NewRegistry(timeout time.Duration) *Registry {
	// Per-request fallback timeouts are enforced via context on each attempt so
	// dynamic settings changes and streaming handshakes work without cutting off active streams.
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		WriteBufferSize:       32 * 1024,
		ReadBufferSize:        32 * 1024,
	}
	client := &http.Client{
		Timeout:   0,
		Transport: transport,
	}
	return &Registry{
		openai:    &OpenAIAdapter{Client: client},
		anthropic: &AnthropicAdapter{Client: client},
		gemini:    &GeminiAdapter{Client: client},
	}
}

func (r *Registry) SetSiteBaseURL(baseURL string) {
	if r != nil && r.openai != nil {
		r.openai.SiteBaseURL = baseURL
	}
}

func (r *Registry) AdapterFor(providerType string) Adapter {
	switch providerType {
	case "anthropic":
		return r.anthropic
	case "gemini":
		return r.gemini
	default:
		return r.openai
	}
}

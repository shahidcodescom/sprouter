package db

import (
	"math"
	"strings"
	"time"
)

type ModelPricingPreset struct {
	Pattern         string  `json:"pattern"`
	ProviderType    string  `json:"provider_type,omitempty"`
	Label           string  `json:"label"`
	InputCostPer1M  float64 `json:"input_cost_per_1m"`
	OutputCostPer1M float64 `json:"output_cost_per_1m"`
}

// PricingPresets returns reference per-1M token USD rates for common models.
// Operators can override rates per route; local/unknown models default to 0.
func PricingPresets() []ModelPricingPreset {
	return []ModelPricingPreset{
		{Pattern: "gpt-4.1-nano", ProviderType: "openai", Label: "GPT-4.1 Nano", InputCostPer1M: 0.10, OutputCostPer1M: 0.40},
		{Pattern: "gpt-4.1-mini", ProviderType: "openai", Label: "GPT-4.1 Mini", InputCostPer1M: 0.40, OutputCostPer1M: 1.60},
		{Pattern: "gpt-4.1", ProviderType: "openai", Label: "GPT-4.1", InputCostPer1M: 2.00, OutputCostPer1M: 8.00},
		{Pattern: "gpt-4o-mini", ProviderType: "openai", Label: "GPT-4o Mini", InputCostPer1M: 0.15, OutputCostPer1M: 0.60},
		{Pattern: "gpt-4o", ProviderType: "openai", Label: "GPT-4o", InputCostPer1M: 2.50, OutputCostPer1M: 10.00},
		{Pattern: "o3-mini", ProviderType: "openai", Label: "o3-mini", InputCostPer1M: 1.10, OutputCostPer1M: 4.40},
		{Pattern: "o1-mini", ProviderType: "openai", Label: "o1-mini", InputCostPer1M: 1.10, OutputCostPer1M: 4.40},
		{Pattern: "o1", ProviderType: "openai", Label: "o1", InputCostPer1M: 15.00, OutputCostPer1M: 60.00},
		{Pattern: "claude-3-5-haiku", ProviderType: "anthropic", Label: "Claude 3.5 Haiku", InputCostPer1M: 0.80, OutputCostPer1M: 4.00},
		{Pattern: "claude-3-5-sonnet", ProviderType: "anthropic", Label: "Claude 3.5 Sonnet", InputCostPer1M: 3.00, OutputCostPer1M: 15.00},
		{Pattern: "claude-3-7-sonnet", ProviderType: "anthropic", Label: "Claude 3.7 Sonnet", InputCostPer1M: 3.00, OutputCostPer1M: 15.00},
		{Pattern: "claude-sonnet-4", ProviderType: "anthropic", Label: "Claude Sonnet 4", InputCostPer1M: 3.00, OutputCostPer1M: 15.00},
		{Pattern: "claude-opus-4", ProviderType: "anthropic", Label: "Claude Opus 4", InputCostPer1M: 15.00, OutputCostPer1M: 75.00},
		{Pattern: "gemini-2.5-pro", ProviderType: "gemini", Label: "Gemini 2.5 Pro", InputCostPer1M: 1.25, OutputCostPer1M: 10.00},
		{Pattern: "gemini-2.5-flash", ProviderType: "gemini", Label: "Gemini 2.5 Flash", InputCostPer1M: 0.15, OutputCostPer1M: 0.60},
		{Pattern: "gemini-2.0-flash", ProviderType: "gemini", Label: "Gemini 2.0 Flash", InputCostPer1M: 0.10, OutputCostPer1M: 0.40},
		{Pattern: "gemini-1.5-flash", ProviderType: "gemini", Label: "Gemini 1.5 Flash", InputCostPer1M: 0.075, OutputCostPer1M: 0.30},
		{Pattern: "gemini-1.5-pro", ProviderType: "gemini", Label: "Gemini 1.5 Pro", InputCostPer1M: 1.25, OutputCostPer1M: 5.00},
	}
}

// LookupPricingPreset finds the best matching preset for a provider/model name.
func LookupPricingPreset(providerType, modelName string) (ModelPricingPreset, bool) {
	if strings.EqualFold(strings.TrimSpace(providerType), "ollama") {
		return ModelPricingPreset{Pattern: modelName, ProviderType: "ollama", Label: "Ollama (Local)", InputCostPer1M: 0, OutputCostPer1M: 0}, true
	}
	lower := strings.ToLower(strings.TrimSpace(modelName))
	if lower == "" {
		return ModelPricingPreset{}, false
	}
	// Strip provider prefix (e.g. "openai/gpt-4o-mini" -> "gpt-4o-mini")
	if idx := strings.LastIndex(lower, "/"); idx >= 0 && idx+1 < len(lower) {
		lower = lower[idx+1:]
	}
	for _, p := range PricingPresets() {
		if strings.Contains(lower, p.Pattern) {
			return p, true
		}
	}
	return ModelPricingPreset{}, false
}

// CalculateTokenCost computes USD cost from token counts and per-1M USD prices.
func CalculateTokenCost(inputCostPer1M, outputCostPer1M float64, promptTokens, completionTokens int) float64 {
	if promptTokens < 0 {
		promptTokens = 0
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	if inputCostPer1M < 0 {
		inputCostPer1M = 0
	}
	if outputCostPer1M < 0 {
		outputCostPer1M = 0
	}
	cost := (float64(promptTokens)*inputCostPer1M + float64(completionTokens)*outputCostPer1M) / 1_000_000.0
	if math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		return 0
	}
	return math.Round(cost*1e8) / 1e8
}

// NormalizeBudgetPeriod normalizes a budget reset period to "daily", "monthly", or "total".
func NormalizeBudgetPeriod(period string) string {
	switch strings.ToLower(strings.TrimSpace(period)) {
	case "daily", "day":
		return "daily"
	case "total", "lifetime", "all":
		return "total"
	default:
		return "monthly"
	}
}

// CurrentBudgetPeriodStart returns the UTC start timestamp for the active budget window,
// or the zero time for "total" (non-resetting) budgets.
func CurrentBudgetPeriodStart(period string, now time.Time) time.Time {
	now = now.UTC()
	switch NormalizeBudgetPeriod(period) {
	case "daily":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	case "monthly":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	default:
		return time.Time{}
	}
}

// EffectiveKeySpent returns the API key's spend within its active budget period,
// returning 0 if a daily/monthly window has rolled over since BudgetResetAt.
func EffectiveKeySpent(k APIKey, now time.Time) float64 {
	period := NormalizeBudgetPeriod(k.BudgetPeriod)
	if period == "total" {
		return k.SpentUSD
	}
	start := CurrentBudgetPeriodStart(period, now)
	if k.BudgetResetAt == nil || k.BudgetResetAt.UTC().Before(start) {
		return 0
	}
	return k.SpentUSD
}

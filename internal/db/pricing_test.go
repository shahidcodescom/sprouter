package db

import (
	"math"
	"testing"
	"time"
)

func TestPricingAndCostCalculation(t *testing.T) {
	cost := CalculateTokenCost(2.50, 10.00, 1000, 500)
	// 1000 * 2.50 / 1e6 + 500 * 10.00 / 1e6 = 0.0025 + 0.0050 = 0.0075
	if math.Abs(cost-0.0075) > 1e-8 {
		t.Fatalf("expected 0.0075, got %.8f", cost)
	}

	if p, ok := LookupPricingPreset("openai", "gpt-4o-mini"); !ok || p.InputCostPer1M != 0.15 {
		t.Fatalf("expected gpt-4o-mini preset, got %+v ok=%v", p, ok)
	}
	if p, ok := LookupPricingPreset("ollama", "llama3.2"); !ok || p.InputCostPer1M != 0 {
		t.Fatalf("expected ollama $0 preset, got %+v ok=%v", p, ok)
	}
}

func TestAPIKeyBudgetRolloverAndCostSummary(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	u, err := database.CreateUser("Admin", "cost@example.com", "hash", "admin")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	p, err := database.CreateProvider("OpenAI", "openai", "https://api.openai.com/v1", "sk-test", nil, true)
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	rt, err := database.CreateRouteWithPricing(p.ID, "gpt-4o-mini", "GPT-4o Mini", 1, true, 0, []string{"text"}, 0.15, 0.60)
	if err != nil {
		t.Fatalf("create route: %v", err)
	}
	if rt.InputCostPer1M != 0.15 || rt.OutputCostPer1M != 0.60 {
		t.Fatalf("expected route pricing 0.15/0.60, got %v/%v", rt.InputCostPer1M, rt.OutputCostPer1M)
	}

	k, err := database.CreateAPIKeyWithLimits(u.ID, "Budget Key", "sk-gr-1234", "hash-budget-1", 60, 10000, 1.50, "daily")
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if k.RPMLimit != 60 || k.TPMLimit != 10000 || k.BudgetLimitUSD != 1.50 || k.BudgetPeriod != "daily" {
		t.Fatalf("unexpected key limits: %+v", k)
	}

	database.TouchAPIKey(k.ID)
	database.RecordAPIKeyUsage(k.ID, 1000, 2000, 0.75)
	_ = database.InsertRequestLog(RequestLog{
		APIKeyID:         &k.ID,
		RequestedModel:   "router-auto",
		RoutedRouteID:    &rt.ID,
		ProviderName:     p.Name,
		ActualModel:      rt.ModelName,
		StatusCode:       200,
		Success:          true,
		Attempts:         1,
		FallbackChain:    []FallbackAttempt{},
		LatencyMs:        42,
		PromptTokens:     1000,
		CompletionTokens: 2000,
		CostUSD:          0.75,
	})
	_ = database.InsertRequestLog(RequestLog{
		APIKeyID:         &k.ID,
		RequestedModel:   "router-auto",
		RoutedRouteID:    &rt.ID,
		ProviderName:     p.Name,
		ActualModel:      rt.ModelName,
		StatusCode:       200,
		Success:          true,
		Attempts:         0,
		FallbackChain:    []FallbackAttempt{},
		LatencyMs:        0,
		PromptTokens:     1000,
		CompletionTokens: 2000,
		CostUSD:          0,
		SavedCostUSD:     0.75,
		CacheHit:         true,
	})

	fetched, err := database.GetAPIKeyByID(k.ID)
	if err != nil {
		t.Fatalf("get key: %v", err)
	}
	if math.Abs(fetched.SpentUSD-0.75) > 1e-6 || fetched.TotalPromptTokens != 1000 || fetched.TotalCompletionTokens != 2000 {
		t.Fatalf("unexpected usage on key: %+v", fetched)
	}

	// Simulate yesterday's budget_reset_at -> EffectiveKeySpent resets to 0
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	if EffectiveKeySpent(APIKey{BudgetPeriod: "daily", SpentUSD: 0.75, BudgetResetAt: &yesterday}, time.Now().UTC()) != 0 {
		t.Fatalf("expected daily budget to roll over to 0")
	}

	summary, err := database.GetCostSummary(7)
	if err != nil {
		t.Fatalf("get cost summary: %v", err)
	}
	if math.Abs(summary.TotalCostUSD-0.75) > 1e-6 || math.Abs(summary.SavedCostUSD-0.75) > 1e-6 {
		t.Fatalf("unexpected cost summary totals: %+v", summary)
	}
	if len(summary.ByModel) != 1 || summary.ByModel[0].Requests != 2 {
		t.Fatalf("unexpected model breakdown: %+v", summary.ByModel)
	}
	if len(summary.Daily) == 0 {
		t.Fatalf("expected daily points in cost summary")
	}

	// Test UpdateAPIKeyLimits with resetSpend=true
	newLimit := 5.0
	updated, err := database.UpdateAPIKeyLimits(k.ID, nil, nil, nil, &newLimit, nil, true)
	if err != nil {
		t.Fatalf("update key limits: %v", err)
	}
	if updated.BudgetLimitUSD != 5.0 || updated.SpentUSD != 0 {
		t.Fatalf("expected budget=5.0 and spent=0 after reset, got %+v", updated)
	}
}

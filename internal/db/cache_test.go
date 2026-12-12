package db

import (
	"fmt"
	"strings"
	"testing"
)

func TestCacheNeverStoresDecryptedProviderAPIKey(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	secret := "sk-super-secret-provider-key-9999"
	p, err := database.CreateProvider("OpenAI", "openai", "https://api.openai.com/v1", secret, nil, true)
	if err != nil {
		t.Fatalf("create provider: %v", err)
	}
	rt, err := database.CreateRoute(p.ID, "gpt-4o", "GPT-4o", 1, true)
	if err != nil {
		t.Fatalf("create route: %v", err)
	}

	// Warm caches via metadata, full ListRoutes, and PrewarmCaches
	database.PrewarmCaches()
	if _, err := database.ListRoutes(60); err != nil {
		t.Fatalf("ListRoutes: %v", err)
	}

	// Inspect internal route cache directly to verify plaintext API key is NEVER cached
	database.cache.routesMu.RLock()
	if len(database.cache.routes) != 1 {
		database.cache.routesMu.RUnlock()
		t.Fatalf("expected 1 cached route, got %d", len(database.cache.routes))
	}
	cached := database.cache.routes[0].route
	database.cache.routesMu.RUnlock()

	if cached.ProviderAPIKey != "" {
		t.Fatalf("SECURITY VIOLATION: decrypted ProviderAPIKey was cached: %q", cached.ProviderAPIKey)
	}
	if !strings.HasPrefix(cached.ProviderAPIKeyEncrypted, encryptedSecretPrefix) {
		t.Fatalf("expected encrypted key in cache with %q prefix, got %q", encryptedSecretPrefix, cached.ProviderAPIKeyEncrypted)
	}

	// Metadata read keeps ProviderAPIKey empty; DecryptRouteAPIKey decrypts on demand
	meta, err := database.GetRouteMetadata(rt.ID, 60)
	if err != nil {
		t.Fatalf("GetRouteMetadata: %v", err)
	}
	if meta.ProviderAPIKey != "" {
		t.Fatalf("expected empty ProviderAPIKey on metadata route")
	}
	if err := database.DecryptRouteAPIKey(meta); err != nil {
		t.Fatalf("DecryptRouteAPIKey: %v", err)
	}
	if meta.ProviderAPIKey != secret {
		t.Fatalf("expected decrypted key %q, got %q", secret, meta.ProviderAPIKey)
	}
}

func TestAPIKeyCacheAndBatchedTouches(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	u, err := database.CreateUser("Admin", "admin@example.com", "hash", "admin")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	k, err := database.CreateAPIKey(u.ID, "bench-key", "spr_abc", "hash-xyz")
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	// Warm API key cache (hit + negative hit)
	got, err := database.LookupAPIKeyByHash("hash-xyz")
	if err != nil || got.ID != k.ID {
		t.Fatalf("lookup key failed: got=%+v err=%v", got, err)
	}
	if _, err := database.LookupAPIKeyByHash("non-existent"); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Batched touches should flush cleanly on ListAPIKeys()
	for i := 0; i < 25; i++ {
		database.TouchAPIKey(k.ID)
	}
	keys, err := database.ListAPIKeys()
	if err != nil || len(keys) != 1 {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if keys[0].RequestCount != 25 {
		t.Fatalf("expected flushed request_count=25, got %d", keys[0].RequestCount)
	}

	// Toggling key off invalidates cache immediately
	if err := database.ToggleAPIKey(k.ID, false); err != nil {
		t.Fatalf("toggle key: %v", err)
	}
	if _, err := database.LookupAPIKeyByHash("hash-xyz"); err != ErrNotFound {
		t.Fatalf("expected disabled key to miss after toggle, got %v", err)
	}
}

func TestAsyncRequestLogBatchingAndFlush(t *testing.T) {
	database, err := Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	for i := 0; i < 100; i++ {
		if err := database.InsertRequestLog(RequestLog{
			RequestedModel: fmt.Sprintf("model-%d", i),
			StatusCode:     200,
			Success:        true,
			Attempts:       1,
			LatencyMs:      10,
		}); err != nil {
			t.Fatalf("insert log %d: %v", i, err)
		}
	}

	// ListRequestLogs flushes buffered logs automatically
	logs, err := database.ListRequestLogs(200)
	if err != nil {
		t.Fatalf("ListRequestLogs: %v", err)
	}
	if len(logs) != 100 {
		t.Fatalf("expected 100 flushed logs, got %d", len(logs))
	}
}

func BenchmarkListRoutesMetadataCached(b *testing.B) {
	database, err := Open(":memory:")
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	defer database.Close()

	for i := 0; i < 5; i++ {
		p, _ := database.CreateProvider(fmt.Sprintf("P%d", i), "openai", "https://api.openai.com/v1", "sk-secret-benchmark-key", nil, true)
		_, _ = database.CreateRoute(p.ID, fmt.Sprintf("gpt-%d", i), "", i+1, true)
	}
	database.PrewarmCaches()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		routes, err := database.ListRoutesMetadata(60)
		if err != nil || len(routes) != 5 {
			b.Fatalf("unexpected ListRoutesMetadata: %v", err)
		}
	}
}

func BenchmarkLookupAPIKeyCached(b *testing.B) {
	database, err := Open(":memory:")
	if err != nil {
		b.Fatalf("open db: %v", err)
	}
	defer database.Close()

	u, _ := database.CreateUser("Admin", "admin@example.com", "hash", "admin")
	_, _ = database.CreateAPIKey(u.ID, "k1", "spr_1", "hash-bench-1")
	_, _ = database.LookupAPIKeyByHash("hash-bench-1")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := database.LookupAPIKeyByHash("hash-bench-1"); err != nil {
			b.Fatalf("lookup failed: %v", err)
		}
	}
}

package db

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProviderAPIKeysEncryptedAtRest(t *testing.T) {
	database, err := Open(":memory:", "test-encryption-secret")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	secret1 := "sk-live-openai-1234567890abcdef"
	secret2 := "sk-live-openai-updated-9876543210"

	p1, err := database.CreateProvider("OpenAI-1", "openai", "https://api.openai.com/v1", secret1, nil, true)
	if err != nil {
		t.Fatalf("create provider 1: %v", err)
	}
	p2, err := database.CreateProvider("OpenAI-2", "openai", "https://api.openai.com/v1", secret1, nil, true)
	if err != nil {
		t.Fatalf("create provider 2: %v", err)
	}
	pEmpty, err := database.CreateProvider("Ollama", "openai", "http://localhost:11434/v1", "", nil, true)
	if err != nil {
		t.Fatalf("create empty-key provider: %v", err)
	}

	if p1.APIKey != secret1 || !p1.HasAPIKey || p1.APIKeyMasked != MaskSecret(secret1) {
		t.Fatalf("unexpected decrypted provider 1: got key=%q masked=%q has=%v", p1.APIKey, p1.APIKeyMasked, p1.HasAPIKey)
	}
	if pEmpty.APIKey != "" || pEmpty.HasAPIKey || pEmpty.APIKeyMasked != "" {
		t.Fatalf("expected empty key provider to remain empty, got %+v", pEmpty)
	}

	var raw1, raw2, rawEmpty string
	if err := database.Conn.QueryRow(`SELECT api_key FROM providers WHERE id = ?`, p1.ID).Scan(&raw1); err != nil {
		t.Fatalf("query raw key 1: %v", err)
	}
	if err := database.Conn.QueryRow(`SELECT api_key FROM providers WHERE id = ?`, p2.ID).Scan(&raw2); err != nil {
		t.Fatalf("query raw key 2: %v", err)
	}
	if err := database.Conn.QueryRow(`SELECT api_key FROM providers WHERE id = ?`, pEmpty.ID).Scan(&rawEmpty); err != nil {
		t.Fatalf("query raw empty key: %v", err)
	}

	if !strings.HasPrefix(raw1, encryptedSecretPrefix) || raw1 == secret1 || strings.Contains(raw1, secret1) {
		t.Fatalf("expected encrypted prefix and non-plaintext in DB for p1, got %q", raw1)
	}
	if !strings.HasPrefix(raw2, encryptedSecretPrefix) || raw1 == raw2 {
		t.Fatalf("expected distinct ciphertexts with random nonces, got raw1=%q raw2=%q", raw1, raw2)
	}
	if rawEmpty != "" {
		t.Fatalf("expected empty api_key column to stay empty, got %q", rawEmpty)
	}

	// UpdateProvider should encrypt the updated key
	updated, err := database.UpdateProvider(p1.ID, p1.Name, p1.Type, p1.BaseURL, &secret2, nil, true)
	if err != nil {
		t.Fatalf("update provider: %v", err)
	}
	if updated.APIKey != secret2 || updated.APIKeyMasked != MaskSecret(secret2) {
		t.Fatalf("unexpected updated key: %q", updated.APIKey)
	}
	var rawUpdated string
	if err := database.Conn.QueryRow(`SELECT api_key FROM providers WHERE id = ?`, p1.ID).Scan(&rawUpdated); err != nil {
		t.Fatalf("query raw updated key: %v", err)
	}
	if !strings.HasPrefix(rawUpdated, encryptedSecretPrefix) || rawUpdated == secret2 {
		t.Fatalf("expected updated key to be encrypted in DB, got %q", rawUpdated)
	}

	// ListProviders and ListRoutes should return decrypted keys
	list, err := database.ListProviders()
	if err != nil {
		t.Fatalf("list providers: %v", err)
	}
	if len(list) != 3 || list[0].APIKey != secret2 || list[1].APIKey != secret1 {
		t.Fatalf("unexpected listed provider keys: %+v", list)
	}

	if _, err := database.CreateRoute(p1.ID, "gpt-4o", "GPT-4o", 1, true); err != nil {
		t.Fatalf("create route: %v", err)
	}
	routes, err := database.ListRoutes(60)
	if err != nil {
		t.Fatalf("list routes: %v", err)
	}
	if len(routes) != 1 || routes[0].ProviderAPIKey != secret2 {
		t.Fatalf("expected route to carry decrypted provider API key, got %+v", routes)
	}
}

func TestLegacyPlaintextMigrationAndKeyValidation(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")

	// Seed a legacy database with plaintext provider api_key directly via sql.Open
	rawConn, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatalf("open raw sqlite: %v", err)
	}
	d := &DB{Conn: rawConn}
	if err := d.migrate(); err != nil {
		t.Fatalf("migrate raw sqlite: %v", err)
	}
	legacySecret := "sk-legacy-plaintext-9999"
	if _, err := rawConn.Exec(`
		INSERT INTO providers (name, type, base_url, api_key, extra_headers, enabled)
		VALUES ('Legacy', 'openai', 'https://api.openai.com/v1', ?, '{}', 1)
	`, legacySecret); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}
	_ = rawConn.Close()

	// Opening with explicit encryption key should encrypt legacy plaintext row in place
	db1, err := Open(dbPath, "my-prod-key")
	if err != nil {
		t.Fatalf("open migrated db: %v", err)
	}
	if db1.KeyFilePath != "" {
		t.Fatalf("expected no key file when explicit secret is provided, got %q", db1.KeyFilePath)
	}
	var stored string
	if err := db1.Conn.QueryRow(`SELECT api_key FROM providers WHERE name = 'Legacy'`).Scan(&stored); err != nil {
		t.Fatalf("read stored key: %v", err)
	}
	if !strings.HasPrefix(stored, encryptedSecretPrefix) || stored == legacySecret {
		t.Fatalf("expected legacy key to be migrated to encrypted format, got %q", stored)
	}
	p, err := db1.GetProvider(1)
	if err != nil || p.APIKey != legacySecret {
		t.Fatalf("expected decrypted legacy key %q, got %+v err=%v", legacySecret, p, err)
	}
	_ = db1.Close()

	// Reopening with the same key succeeds
	db2, err := Open(dbPath, "my-prod-key")
	if err != nil {
		t.Fatalf("reopen with right key: %v", err)
	}
	p2, err := db2.GetProvider(1)
	if err != nil || p2.APIKey != legacySecret {
		t.Fatalf("expected decrypted key %q on reopen, got %+v err=%v", legacySecret, p2, err)
	}
	_ = db2.Close()

	// Reopening with a wrong key fails decryption cleanly
	dbWrong, err := Open(dbPath, "wrong-key")
	if err != nil {
		t.Fatalf("open with wrong key: %v", err)
	}
	defer dbWrong.Close()
	if _, err := dbWrong.GetProvider(1); err == nil {
		t.Fatalf("expected decryption error with wrong key, got nil")
	}
}

func TestAutoGeneratedKeyFilePersistence(t *testing.T) {
	t.Setenv("API_KEY_ENCRYPTION_KEY", "")
	t.Setenv("ENCRYPTION_KEY", "")

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "auto.db")
	secret := "sk-auto-persisted-123456"

	db1, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open auto db: %v", err)
	}
	if db1.KeyFilePath != dbPath+".key" {
		t.Fatalf("expected key file path %q, got %q", dbPath+".key", db1.KeyFilePath)
	}
	info, err := os.Stat(db1.KeyFilePath)
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 permissions on key file, got %o", info.Mode().Perm())
	}
	if _, err := db1.CreateProvider("Anthropic", "anthropic", "https://api.anthropic.com", secret, nil, true); err != nil {
		t.Fatalf("create provider: %v", err)
	}
	_ = db1.Close()

	db2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen auto db: %v", err)
	}
	defer db2.Close()
	p, err := db2.GetProvider(1)
	if err != nil || p.APIKey != secret {
		t.Fatalf("expected decrypted key %q after restart, got %+v err=%v", secret, p, err)
	}
}

package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadFromFilesDefaultsAndParsing(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	localPath := filepath.Join(dir, ".env.local")

	envContent := `
# Server settings
SERVER_HOST=127.0.0.1
SERVER_PORT=":9090" # inline comment
SITE_BASE_URL="https://router.example.com/"
export DB_PATH='custom.db'
API_KEY_ENCRYPTION_KEY="super-secret-master-key"
SECURE_COOKIE=true
TRUST_PROXY=false
CORS_ALLOWED_ORIGINS="https://app.example.com, http://localhost:5173/"
AUTH_RATE_LIMIT_MAX=25
AUTH_RATE_LIMIT_WINDOW_SEC=120
SESSION_TTL_HOURS=48
REQUEST_TIMEOUT_SEC=90
READ_HEADER_TIMEOUT_SEC=20
SHUTDOWN_TIMEOUT_SEC=30
HEALTH_TICK_FLOOR_SEC=10
`
	if err := os.WriteFile(envPath, []byte(envContent), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	localContent := `
# Local override
PORT=9191
SERVER_PORT=9292
SITE_BASE_URL=http://localhost:9292/
`
	if err := os.WriteFile(localPath, []byte(localContent), 0o600); err != nil {
		t.Fatalf("write .env.local: %v", err)
	}

	cfg := LoadFromFiles(envPath, localPath)
	if cfg.Host != "127.0.0.1" {
		t.Fatalf("expected Host 127.0.0.1, got %q", cfg.Host)
	}
	if cfg.Port != "9292" {
		t.Fatalf("expected Port 9292, got %q", cfg.Port)
	}
	if cfg.SiteBaseURL != "http://localhost:9292" {
		t.Fatalf("expected SiteBaseURL http://localhost:9292, got %q", cfg.SiteBaseURL)
	}
	if cfg.DBPath != "custom.db" {
		t.Fatalf("expected DBPath custom.db, got %q", cfg.DBPath)
	}
	if cfg.APIKeyEncryptionKey != "super-secret-master-key" {
		t.Fatalf("expected APIKeyEncryptionKey super-secret-master-key, got %q", cfg.APIKeyEncryptionKey)
	}
	if !cfg.SecureCookie {
		t.Fatalf("expected SecureCookie true")
	}
	if cfg.TrustProxy {
		t.Fatalf("expected TrustProxy false")
	}
	wantCORS := []string{"https://app.example.com", "http://localhost:5173"}
	if !reflect.DeepEqual(cfg.CORSAllowedOrigins, wantCORS) {
		t.Fatalf("expected CORSAllowedOrigins %v, got %v", wantCORS, cfg.CORSAllowedOrigins)
	}
	if cfg.AuthRateLimitMax != 25 || cfg.AuthRateLimitWindowS != 120 {
		t.Fatalf("unexpected rate limit: %d / %d", cfg.AuthRateLimitMax, cfg.AuthRateLimitWindowS)
	}
	if cfg.SessionTTLHours != 48 || cfg.RequestTimeoutSec != 90 || cfg.ReadHeaderTimeoutSec != 20 || cfg.ShutdownTimeoutSec != 30 || cfg.HealthTickFloorSec != 10 {
		t.Fatalf("unexpected timeouts: %+v", cfg)
	}
	if cfg.ListenAddr() != "127.0.0.1:9292" {
		t.Fatalf("expected ListenAddr 127.0.0.1:9292, got %q", cfg.ListenAddr())
	}
	if cfg.EffectiveBaseURL() != "http://localhost:9292" {
		t.Fatalf("expected EffectiveBaseURL http://localhost:9292, got %q", cfg.EffectiveBaseURL())
	}
}

func TestOSEnvOverridesEnvFilesAndAliases(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("SERVER_PORT=9090\nBASE_URL=https://from-file.example.com/\n"), 0o600); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	t.Setenv("PORT", "7070")
	t.Setenv("SITE_BASE_URL", "https://from-os.example.com/")

	cfg := LoadFromFiles(envPath)
	if cfg.Port != "7070" {
		t.Fatalf("expected OS PORT=7070 to override .env SERVER_PORT=9090, got %q", cfg.Port)
	}
	if cfg.SiteBaseURL != "https://from-os.example.com" {
		t.Fatalf("expected OS SITE_BASE_URL to override .env BASE_URL, got %q", cfg.SiteBaseURL)
	}
}

func TestLoadViaEnvFileVarAndHelpers(t *testing.T) {
	dir := t.TempDir()
	customEnv := filepath.Join(dir, "prod.env")
	if err := os.WriteFile(customEnv, []byte("HOST=0.0.0.0\nPORT=8181\nSITE_BASE_URL=\"https://ai.example.com/#frag\"\n"), 0o600); err != nil {
		t.Fatalf("write custom env: %v", err)
	}

	t.Setenv("ENV_FILE", customEnv)
	cfg := Load()
	if cfg.ListenAddr() != "0.0.0.0:8181" {
		t.Fatalf("expected ListenAddr 0.0.0.0:8181, got %q", cfg.ListenAddr())
	}
	if cfg.SiteBaseURL != "https://ai.example.com/#frag" {
		t.Fatalf("expected quoted # preserved in SiteBaseURL, got %q", cfg.SiteBaseURL)
	}

	// EffectiveBaseURL falls back to localhost when Host is 0.0.0.0 and SiteBaseURL is empty
	emptyURLCfg := Config{Host: "0.0.0.0", Port: "8181"}
	if emptyURLCfg.EffectiveBaseURL() != "http://localhost:8181" {
		t.Fatalf("expected http://localhost:8181, got %q", emptyURLCfg.EffectiveBaseURL())
	}
}

package db

import (
	"crypto/cipher"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type DB struct {
	Conn        *sql.DB
	aead        cipher.AEAD
	KeyFilePath string
	cache       *dbCache
}

func Open(path string, encryptionSecret ...string) (*DB, error) {
	secret := ""
	if len(encryptionSecret) > 0 {
		secret = encryptionSecret[0]
	}
	key, keyFilePath, err := resolveEncryptionKey(path, secret)
	if err != nil {
		return nil, fmt.Errorf("resolve encryption key: %w", err)
	}
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-16000)&_pragma=temp_store(MEMORY)&_pragma=foreign_keys(ON)", path)
	if path == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(ON)"
	}
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent reads well in WAL mode, and keeping max open conns small prevents lock contention.
	conn.SetMaxOpenConns(1)
	conn.SetConnMaxLifetime(time.Hour)

	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	d := &DB{
		Conn:        conn,
		aead:        aead,
		KeyFilePath: keyFilePath,
	}
	if err := d.migrate(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	if err := d.migrateLegacyProviderKeys(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("encrypt legacy provider keys: %w", err)
	}
	d.cache = newDBCache(d)
	return d, nil
}

func (d *DB) Close() error {
	if d.cache != nil {
		d.cache.stop()
	}
	return d.Conn.Close()
}

// InvalidateRoutesCache clears the cached route/provider snapshot.
func (d *DB) InvalidateRoutesCache() {
	if d != nil && d.cache != nil {
		d.cache.invalidateRoutes()
	}
}

// InvalidateAllCaches clears all in-memory DB caches (routes, settings, API keys, sessions).
func (d *DB) InvalidateAllCaches() {
	if d == nil || d.cache == nil {
		return
	}
	d.cache.invalidateRoutes()
	d.cache.invalidateSettings()
	d.cache.invalidateKeys()
	d.cache.invalidateProfiles()
	d.cache.invalidateGlobalSpend()
	d.cache.purgeExpiredSessions()
}

// PrewarmCaches loads hot-path settings, route metadata (with encrypted keys only),
// and API key hashes into memory so the first incoming request avoids cold DB latency.
func (d *DB) PrewarmCaches() {
	if d == nil {
		return
	}
	if settings, err := d.GetSettings(); err == nil {
		_, _ = d.ListRoutesMetadata(settings.AlertThresholdSec)
	} else {
		_, _ = d.ListRoutesMetadata(60)
	}
	_, _ = d.LookupAPIKeyByHash("")
}

// FlushLogs waits for any buffered async request logs to commit to SQLite.
func (d *DB) FlushLogs() {
	if d != nil && d.cache != nil {
		d.cache.flushLogs()
	}
}

func (d *DB) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	email TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT 'admin',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at DATETIME NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);

CREATE TABLE IF NOT EXISTS providers (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	type TEXT NOT NULL,
	base_url TEXT NOT NULL,
	api_key TEXT NOT NULL DEFAULT '',
	extra_headers TEXT NOT NULL DEFAULT '{}',
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS routes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	provider_id INTEGER NOT NULL REFERENCES providers(id) ON DELETE CASCADE,
	model_name TEXT NOT NULL,
	display_name TEXT NOT NULL DEFAULT '',
	priority INTEGER NOT NULL,
	timeout_sec INTEGER NOT NULL DEFAULT 0,
	capabilities TEXT NOT NULL DEFAULT '[]',
	input_cost_per_1m REAL NOT NULL DEFAULT 0,
	output_cost_per_1m REAL NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	status TEXT NOT NULL DEFAULT 'healthy',
	failure_count INTEGER NOT NULL DEFAULT 0,
	consecutive_failures INTEGER NOT NULL DEFAULT 0,
	last_error TEXT NOT NULL DEFAULT '',
	last_raw_response TEXT NOT NULL DEFAULT '',
	failed_at DATETIME,
	ignored_until DATETIME,
	cooldown_until DATETIME,
	last_error_class TEXT NOT NULL DEFAULT '',
	alert_dismissed_at DATETIME,
	alert_notified_at DATETIME,
	last_checked_at DATETIME,
	last_success_at DATETIME,
	avg_latency_ms INTEGER NOT NULL DEFAULT 0,
	speed_latency_ms INTEGER NOT NULL DEFAULT 0,
	speed_rank INTEGER NOT NULL DEFAULT 0,
	speed_checked_at DATETIME,
	total_requests INTEGER NOT NULL DEFAULT 0,
	total_failures INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_routes_priority ON routes(priority);

CREATE TABLE IF NOT EXISTS api_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	key_prefix TEXT NOT NULL,
	key_hash TEXT NOT NULL UNIQUE,
	enabled INTEGER NOT NULL DEFAULT 1,
	rpm_limit INTEGER NOT NULL DEFAULT 0,
	tpm_limit INTEGER NOT NULL DEFAULT 0,
	budget_limit_usd REAL NOT NULL DEFAULT 0,
	budget_period TEXT NOT NULL DEFAULT 'monthly',
	spent_usd REAL NOT NULL DEFAULT 0,
	budget_reset_at DATETIME,
	total_prompt_tokens INTEGER NOT NULL DEFAULT 0,
	total_completion_tokens INTEGER NOT NULL DEFAULT 0,
	total_spent_usd REAL NOT NULL DEFAULT 0,
	last_used_at DATETIME,
	request_count INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS router_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	routing_mode TEXT NOT NULL DEFAULT 'priority',
	pinned_route_id INTEGER REFERENCES routes(id) ON DELETE SET NULL,
	auto_routing_enabled INTEGER NOT NULL DEFAULT 0,
	speed_check_interval_sec INTEGER NOT NULL DEFAULT 60,
	health_check_interval_sec INTEGER NOT NULL DEFAULT 30,
	alert_threshold_sec INTEGER NOT NULL DEFAULT 60,
	request_timeout_sec INTEGER NOT NULL DEFAULT 60,
	log_retention_sec INTEGER NOT NULL DEFAULT 86400,
	streaming_enabled INTEGER NOT NULL DEFAULT 1,
	auth_rate_limit_max INTEGER NOT NULL DEFAULT 10,
	auth_rate_limit_window_sec INTEGER NOT NULL DEFAULT 60,
	response_cache_enabled INTEGER NOT NULL DEFAULT 0,
	response_cache_ttl_sec INTEGER NOT NULL DEFAULT 300,
	global_budget_limit_usd REAL NOT NULL DEFAULT 0,
	global_budget_period TEXT NOT NULL DEFAULT 'monthly',
	strict_model_routing INTEGER NOT NULL DEFAULT 0,
	webhook_url TEXT NOT NULL DEFAULT '',
	webhook_events TEXT NOT NULL DEFAULT '["outage","recovered","budget"]',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT OR IGNORE INTO router_settings (id) VALUES (1);

CREATE TABLE IF NOT EXISTS request_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	api_key_id INTEGER REFERENCES api_keys(id) ON DELETE SET NULL,
	requested_model TEXT NOT NULL,
	requested_capabilities TEXT NOT NULL DEFAULT '[]',
	routed_route_id INTEGER REFERENCES routes(id) ON DELETE SET NULL,
	provider_name TEXT NOT NULL DEFAULT '',
	actual_model TEXT NOT NULL DEFAULT '',
	status_code INTEGER NOT NULL,
	success INTEGER NOT NULL,
	attempts INTEGER NOT NULL DEFAULT 1,
	fallback_chain TEXT NOT NULL DEFAULT '[]',
	latency_ms INTEGER NOT NULL DEFAULT 0,
	prompt_tokens INTEGER NOT NULL DEFAULT 0,
	completion_tokens INTEGER NOT NULL DEFAULT 0,
	cost_usd REAL NOT NULL DEFAULT 0,
	saved_cost_usd REAL NOT NULL DEFAULT 0,
	cache_hit INTEGER NOT NULL DEFAULT 0,
	error_message TEXT NOT NULL DEFAULT '',
	raw_response TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_request_logs_created ON request_logs(created_at DESC);

CREATE TABLE IF NOT EXISTS health_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	route_id INTEGER NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
	event_type TEXT NOT NULL,
	message TEXT NOT NULL DEFAULT '',
	raw_response TEXT NOT NULL DEFAULT '',
	latency_ms INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_health_events_created ON health_events(created_at DESC);

CREATE TABLE IF NOT EXISTS speed_checks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	route_id INTEGER NOT NULL REFERENCES routes(id) ON DELETE CASCADE,
	latency_ms INTEGER NOT NULL DEFAULT 0,
	rank INTEGER NOT NULL DEFAULT 0,
	success INTEGER NOT NULL DEFAULT 1,
	error_message TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX IF NOT EXISTS idx_speed_checks_created ON speed_checks(created_at DESC);

CREATE TABLE IF NOT EXISTS routing_profiles (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	description TEXT NOT NULL DEFAULT '',
	strategy TEXT NOT NULL DEFAULT 'priority',
	route_ids TEXT NOT NULL DEFAULT '[]',
	capabilities TEXT NOT NULL DEFAULT '[]',
	languages TEXT NOT NULL DEFAULT '[]',
	strict INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`
	if _, err := d.Conn.Exec(schema); err != nil {
		return err
	}
	// Idempotent column migrations for existing databases
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN timeout_sec INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN log_retention_sec INTEGER NOT NULL DEFAULT 86400`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN ignored_until DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN alert_dismissed_at DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN capabilities TEXT NOT NULL DEFAULT '[]'`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN streaming_enabled INTEGER NOT NULL DEFAULT 1`)
	_, _ = d.Conn.Exec(`ALTER TABLE request_logs ADD COLUMN requested_capabilities TEXT NOT NULL DEFAULT '[]'`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN speed_latency_ms INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN speed_rank INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN speed_checked_at DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN auto_routing_enabled INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN speed_check_interval_sec INTEGER NOT NULL DEFAULT 60`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN response_cache_enabled INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN response_cache_ttl_sec INTEGER NOT NULL DEFAULT 300`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN input_cost_per_1m REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN output_cost_per_1m REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN rpm_limit INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN tpm_limit INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN budget_limit_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN budget_period TEXT NOT NULL DEFAULT 'monthly'`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN spent_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN budget_reset_at DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN total_prompt_tokens INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN total_completion_tokens INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE api_keys ADD COLUMN total_spent_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN global_budget_limit_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN global_budget_period TEXT NOT NULL DEFAULT 'monthly'`)
	_, _ = d.Conn.Exec(`ALTER TABLE request_logs ADD COLUMN cost_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE request_logs ADD COLUMN saved_cost_usd REAL NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE request_logs ADD COLUMN cache_hit INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN strict_model_routing INTEGER NOT NULL DEFAULT 0`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN cooldown_until DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN last_error_class TEXT NOT NULL DEFAULT ''`)
	_, _ = d.Conn.Exec(`ALTER TABLE routes ADD COLUMN alert_notified_at DATETIME`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN webhook_url TEXT NOT NULL DEFAULT ''`)
	_, _ = d.Conn.Exec(`ALTER TABLE router_settings ADD COLUMN webhook_events TEXT NOT NULL DEFAULT '["outage","recovered","budget"]'`)
	return nil
}

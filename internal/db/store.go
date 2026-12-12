package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

type User struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Email        string    `json:"email"`
	PasswordHash string    `json:"-"`
	Role         string    `json:"role"`
	CreatedAt    time.Time `json:"created_at"`
}

type Provider struct {
	ID           int64             `json:"id"`
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	BaseURL      string            `json:"base_url"`
	APIKey       string            `json:"-"`
	APIKeyMasked string            `json:"api_key_masked"`
	HasAPIKey    bool              `json:"has_api_key"`
	ExtraHeaders map[string]string `json:"extra_headers"`
	Enabled      bool              `json:"enabled"`
	CreatedAt    time.Time         `json:"created_at"`
	UpdatedAt    time.Time         `json:"updated_at"`
}

type Route struct {
	ID                  int64      `json:"id"`
	ProviderID          int64      `json:"provider_id"`
	ProviderName        string     `json:"provider_name"`
	ProviderType        string     `json:"provider_type"`
	ProviderBaseURL         string            `json:"provider_base_url,omitempty"`
	ProviderAPIKey          string            `json:"-"`
	ProviderAPIKeyEncrypted string            `json:"-"`
	ProviderHeaders         map[string]string `json:"-"`
	ProviderEnabled     bool       `json:"provider_enabled"`
	ModelName           string     `json:"model_name"`
	DisplayName         string     `json:"display_name"`
	Priority            int        `json:"priority"`
	TimeoutSec          int        `json:"timeout_sec"`
	Capabilities        []string   `json:"capabilities"`
	InputCostPer1M      float64    `json:"input_cost_per_1m"`
	OutputCostPer1M     float64    `json:"output_cost_per_1m"`
	Enabled             bool       `json:"enabled"`
	Status              string     `json:"status"` // healthy | failed
	FailureCount        int        `json:"failure_count"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastError           string     `json:"last_error"`
	LastRawResponse     string     `json:"last_raw_response"`
	LastErrorClass      string     `json:"last_error_class"`
	FailedAt            *time.Time `json:"failed_at"`
	IgnoredUntil        *time.Time `json:"ignored_until"`
	IgnoreRemainingSec  int64      `json:"ignore_remaining_sec"`
	IsIgnored           bool       `json:"is_ignored"`
	CooldownUntil       *time.Time `json:"cooldown_until"`
	CooldownRemainingSec int64     `json:"cooldown_remaining_sec"`
	IsCoolingDown       bool       `json:"is_cooling_down"`
	AlertDismissed      bool       `json:"alert_dismissed"`
	AlertNotified       bool       `json:"-"`
	LastCheckedAt       *time.Time `json:"last_checked_at"`
	LastSuccessAt       *time.Time `json:"last_success_at"`
	AvgLatencyMs        int64      `json:"avg_latency_ms"`
	SpeedLatencyMs      int64      `json:"speed_latency_ms"`
	SpeedRank           int        `json:"speed_rank"`
	SpeedCheckedAt      *time.Time `json:"speed_checked_at"`
	TotalRequests       int64      `json:"total_requests"`
	TotalFailures       int64      `json:"total_failures"`
	DownSeconds         int64      `json:"down_seconds"`
	IsAlerting          bool       `json:"is_alerting"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type APIKey struct {
	ID                    int64      `json:"id"`
	UserID                int64      `json:"user_id"`
	Name                  string     `json:"name"`
	KeyPrefix             string     `json:"key_prefix"`
	KeyHash               string     `json:"-"`
	Enabled               bool       `json:"enabled"`
	RPMLimit              int        `json:"rpm_limit"`
	TPMLimit              int        `json:"tpm_limit"`
	BudgetLimitUSD        float64    `json:"budget_limit_usd"`
	BudgetPeriod          string     `json:"budget_period"`
	SpentUSD              float64    `json:"spent_usd"`
	BudgetResetAt         *time.Time `json:"budget_reset_at"`
	TotalPromptTokens     int64      `json:"total_prompt_tokens"`
	TotalCompletionTokens int64      `json:"total_completion_tokens"`
	TotalSpentUSD         float64    `json:"total_spent_usd"`
	LastUsedAt            *time.Time `json:"last_used_at"`
	RequestCount          int64      `json:"request_count"`
	CreatedAt             time.Time  `json:"created_at"`
}

type RouterSettings struct {
	RoutingMode             string    `json:"routing_mode"` // priority | pinned | cheapest
	PinnedRouteID           *int64    `json:"pinned_route_id"`
	AutoRoutingEnabled      bool      `json:"auto_routing_enabled"`
	SpeedCheckIntervalSec   int       `json:"speed_check_interval_sec"`
	HealthCheckIntervalSec  int       `json:"health_check_interval_sec"`
	AlertThresholdSec       int       `json:"alert_threshold_sec"`
	RequestTimeoutSec       int       `json:"request_timeout_sec"`
	LogRetentionSec         int       `json:"log_retention_sec"`
	StreamingEnabled        bool      `json:"streaming_enabled"`
	AuthRateLimitMax        int       `json:"auth_rate_limit_max"`
	AuthRateLimitWindowSec  int       `json:"auth_rate_limit_window_sec"`
	ResponseCacheEnabled    bool      `json:"response_cache_enabled"`
	ResponseCacheTTLSec     int       `json:"response_cache_ttl_sec"`
	GlobalBudgetLimitUSD    float64   `json:"global_budget_limit_usd"`
	GlobalBudgetPeriod      string    `json:"global_budget_period"`
	StrictModelRouting      bool      `json:"strict_model_routing"`
	WebhookURL              string    `json:"webhook_url"`
	WebhookEvents           []string  `json:"webhook_events"`
	UpdatedAt               time.Time `json:"updated_at"`
}

type RoutingProfile struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Strategy     string    `json:"strategy"` // priority | fastest | cheapest
	RouteIDs     []int64   `json:"route_ids"`
	Capabilities []string  `json:"capabilities"`
	Languages    []string  `json:"languages"`
	Strict       bool      `json:"strict"`
	Enabled      bool      `json:"enabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type FallbackAttempt struct {
	RouteID      int64  `json:"route_id"`
	ProviderName string `json:"provider_name"`
	ProviderType string `json:"provider_type"`
	ModelName    string `json:"model_name"`
	Success      bool   `json:"success"`
	StatusCode   int    `json:"status_code"`
	LatencyMs    int64  `json:"latency_ms"`
	ErrorClass   string `json:"error_class,omitempty"`
	Error        string `json:"error,omitempty"`
	RawResponse  string `json:"raw_response,omitempty"`
}

type RequestLog struct {
	ID                    int64             `json:"id"`
	APIKeyID              *int64            `json:"api_key_id"`
	RequestedModel        string            `json:"requested_model"`
	RequestedCapabilities []string          `json:"requested_capabilities"`
	RoutedRouteID         *int64            `json:"routed_route_id"`
	ProviderName     string            `json:"provider_name"`
	ActualModel      string            `json:"actual_model"`
	StatusCode       int               `json:"status_code"`
	Success          bool              `json:"success"`
	Attempts         int               `json:"attempts"`
	FallbackChain    []FallbackAttempt `json:"fallback_chain"`
	LatencyMs        int64             `json:"latency_ms"`
	PromptTokens     int               `json:"prompt_tokens"`
	CompletionTokens int               `json:"completion_tokens"`
	CostUSD          float64           `json:"cost_usd"`
	SavedCostUSD     float64           `json:"saved_cost_usd"`
	CacheHit         bool              `json:"cache_hit"`
	ErrorMessage     string            `json:"error_message"`
	RawResponse      string            `json:"raw_response"`
	CreatedAt        time.Time         `json:"created_at"`
}

type HealthEvent struct {
	ID           int64     `json:"id"`
	RouteID      int64     `json:"route_id"`
	ProviderName string    `json:"provider_name"`
	ModelName    string    `json:"model_name"`
	EventType    string    `json:"event_type"`
	Message      string    `json:"message"`
	RawResponse  string    `json:"raw_response"`
	LatencyMs    int64     `json:"latency_ms"`
	CreatedAt    time.Time `json:"created_at"`
}

type SpeedCheck struct {
	ID           int64     `json:"id"`
	RouteID      int64     `json:"route_id"`
	ProviderName string    `json:"provider_name"`
	ModelName    string    `json:"model_name"`
	LatencyMs    int64     `json:"latency_ms"`
	Rank         int       `json:"rank"`
	Success      bool      `json:"success"`
	ErrorMessage string    `json:"error_message"`
	CreatedAt    time.Time `json:"created_at"`
}

type SpeedCheckInput struct {
	RouteID      int64
	LatencyMs    int64
	Rank         int
	Success      bool
	ErrorMessage string
}

type DashboardStats struct {
	TotalRequests         int64   `json:"total_requests"`
	SuccessfulReqs        int64   `json:"successful_requests"`
	FailedReqs            int64   `json:"failed_requests"`
	FailoversTriggered    int64   `json:"failovers_triggered"`
	SuccessRate           float64 `json:"success_rate"`
	AvgLatencyMs          int64   `json:"avg_latency_ms"`
	HealthyRoutes         int     `json:"healthy_routes"`
	FailingRoutes         int     `json:"failing_routes"`
	DisabledRoutes        int     `json:"disabled_routes"`
	ActiveAlerts          int     `json:"active_alerts"`
	TotalPromptTokens     int64   `json:"total_prompt_tokens"`
	TotalCompletionTokens int64   `json:"total_completion_tokens"`
	TotalCostUSD          float64 `json:"total_cost_usd"`
	PeriodCostUSD         float64 `json:"period_cost_usd"`
	SavedCostUSD          float64 `json:"saved_cost_usd"`
}

type ModelCostBreakdown struct {
	RouteID          *int64  `json:"route_id"`
	ProviderName     string  `json:"provider_name"`
	ModelName        string  `json:"model_name"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	SavedCostUSD     float64 `json:"saved_cost_usd"`
}

type KeyCostBreakdown struct {
	KeyID                 int64   `json:"key_id"`
	Name                  string  `json:"name"`
	KeyPrefix             string  `json:"key_prefix"`
	Enabled               bool    `json:"enabled"`
	RPMLimit              int     `json:"rpm_limit"`
	TPMLimit              int     `json:"tpm_limit"`
	BudgetLimitUSD        float64 `json:"budget_limit_usd"`
	BudgetPeriod          string  `json:"budget_period"`
	SpentUSD              float64 `json:"spent_usd"`
	TotalSpentUSD         float64 `json:"total_spent_usd"`
	TotalPromptTokens     int64   `json:"total_prompt_tokens"`
	TotalCompletionTokens int64   `json:"total_completion_tokens"`
	RequestCount          int64   `json:"request_count"`
}

type DailyCostPoint struct {
	Date             string  `json:"date"`
	Requests         int64   `json:"requests"`
	PromptTokens     int64   `json:"prompt_tokens"`
	CompletionTokens int64   `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	SavedCostUSD     float64 `json:"saved_cost_usd"`
}

type CostSummary struct {
	TotalCostUSD          float64              `json:"total_cost_usd"`
	PeriodCostUSD         float64              `json:"period_cost_usd"`
	Period                string               `json:"period"`
	GlobalBudgetLimitUSD  float64              `json:"global_budget_limit_usd"`
	TodayCostUSD          float64              `json:"today_cost_usd"`
	SavedCostUSD          float64              `json:"saved_cost_usd"`
	TotalPromptTokens     int64                `json:"total_prompt_tokens"`
	TotalCompletionTokens int64                `json:"total_completion_tokens"`
	ByModel               []ModelCostBreakdown `json:"by_model"`
	ByKey                 []KeyCostBreakdown   `json:"by_key"`
	Daily                 []DailyCostPoint     `json:"daily"`
}

func MaskSecret(s string) string {
	if s == "" {
		return ""
	}
	if len(s) <= 2 {
		return "••••"
	}
	if len(s) <= 8 {
		return "••••" + s[len(s)-2:]
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

func parseTimeNull(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time.UTC()
	return &t
}

// --- Users & Sessions ---

func (d *DB) CountUsers() (int, error) {
	var c int
	err := d.Conn.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&c)
	return c, err
}

func (d *DB) CreateUser(name, email, passwordHash, role string) (*User, error) {
	res, err := d.Conn.Exec(
		`INSERT INTO users (name, email, password_hash, role) VALUES (?, ?, ?, ?)`,
		name, email, passwordHash, role,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return d.GetUserByID(id)
}

func (d *DB) GetUserByEmail(email string) (*User, error) {
	u := &User{}
	err := d.Conn.QueryRow(
		`SELECT id, name, email, password_hash, role, created_at FROM users WHERE email = ?`,
		email,
	).Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (d *DB) GetUserByID(id int64) (*User, error) {
	u := &User{}
	err := d.Conn.QueryRow(
		`SELECT id, name, email, password_hash, role, created_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

func (d *DB) ListUsers() ([]User, error) {
	rows, err := d.Conn.Query(`SELECT id, name, email, role, created_at FROM users ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	users := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (d *DB) UpdateUserPassword(id int64, passwordHash string) error {
	res, err := d.Conn.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, passwordHash, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteUser(id int64) error {
	res, err := d.Conn.Exec(`DELETE FROM users WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) CreateSession(tokenHash string, userID int64, expiresAt time.Time) error {
	_, err := d.Conn.Exec(
		`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (?, ?, ?)`,
		tokenHash, userID, expiresAt.UTC(),
	)
	return err
}

func (d *DB) GetUserBySession(tokenHash string) (*User, error) {
	if u, ok := d.cache.getSession(tokenHash); ok {
		return u, nil
	}
	u := &User{}
	var expiresAt time.Time
	err := d.Conn.QueryRow(`
		SELECT u.id, u.name, u.email, u.password_hash, u.role, u.created_at, s.expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > CURRENT_TIMESTAMP
	`, tokenHash).Scan(&u.ID, &u.Name, &u.Email, &u.PasswordHash, &u.Role, &u.CreatedAt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d.cache.setSession(tokenHash, *u, expiresAt.UTC())
	return u, nil
}

func (d *DB) DeleteSession(tokenHash string) error {
	d.cache.deleteSession(tokenHash)
	_, err := d.Conn.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *DB) PurgeExpiredSessions() error {
	d.cache.purgeExpiredSessions()
	_, err := d.Conn.Exec(`DELETE FROM sessions WHERE expires_at <= CURRENT_TIMESTAMP`)
	return err
}

// --- Providers ---

func (d *DB) ListProviders() ([]Provider, error) {
	rows, err := d.Conn.Query(`
		SELECT id, name, type, base_url, api_key, extra_headers, enabled, created_at, updated_at
		FROM providers ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]Provider, 0)
	for rows.Next() {
		var p Provider
		var rawKey string
		var headersJSON string
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.Type, &p.BaseURL, &rawKey, &headersJSON, &enabled, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		decryptedKey, err := d.decryptSecret(rawKey)
		if err != nil {
			return nil, err
		}
		p.APIKey = decryptedKey
		p.Enabled = enabled == 1
		p.HasAPIKey = p.APIKey != ""
		p.APIKeyMasked = MaskSecret(p.APIKey)
		p.ExtraHeaders = map[string]string{}
		_ = json.Unmarshal([]byte(headersJSON), &p.ExtraHeaders)
		list = append(list, p)
	}
	return list, rows.Err()
}

func (d *DB) GetProvider(id int64) (*Provider, error) {
	var p Provider
	var rawKey string
	var headersJSON string
	var enabled int
	err := d.Conn.QueryRow(`
		SELECT id, name, type, base_url, api_key, extra_headers, enabled, created_at, updated_at
		FROM providers WHERE id = ?
	`, id).Scan(&p.ID, &p.Name, &p.Type, &p.BaseURL, &rawKey, &headersJSON, &enabled, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	decryptedKey, err := d.decryptSecret(rawKey)
	if err != nil {
		return nil, err
	}
	p.APIKey = decryptedKey
	p.Enabled = enabled == 1
	p.HasAPIKey = p.APIKey != ""
	p.APIKeyMasked = MaskSecret(p.APIKey)
	p.ExtraHeaders = map[string]string{}
	_ = json.Unmarshal([]byte(headersJSON), &p.ExtraHeaders)
	return &p, nil
}

func (d *DB) CreateProvider(name, pType, baseURL, apiKey string, extraHeaders map[string]string, enabled bool) (*Provider, error) {
	if extraHeaders == nil {
		extraHeaders = map[string]string{}
	}
	hb, _ := json.Marshal(extraHeaders)
	en := 0
	if enabled {
		en = 1
	}
	encryptedKey, err := d.encryptSecret(apiKey)
	if err != nil {
		return nil, err
	}
	res, err := d.Conn.Exec(`
		INSERT INTO providers (name, type, base_url, api_key, extra_headers, enabled)
		VALUES (?, ?, ?, ?, ?, ?)
	`, name, pType, baseURL, encryptedKey, string(hb), en)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	d.cache.invalidateRoutes()
	return d.GetProvider(id)
}

func (d *DB) UpdateProvider(id int64, name, pType, baseURL string, apiKey *string, extraHeaders map[string]string, enabled bool) (*Provider, error) {
	existing, err := d.GetProvider(id)
	if err != nil {
		return nil, err
	}
	finalKey := existing.APIKey
	if apiKey != nil {
		finalKey = *apiKey
	}
	encryptedKey, err := d.encryptSecret(finalKey)
	if err != nil {
		return nil, err
	}
	if extraHeaders == nil {
		extraHeaders = map[string]string{}
	}
	hb, _ := json.Marshal(extraHeaders)
	en := 0
	if enabled {
		en = 1
	}
	_, err = d.Conn.Exec(`
		UPDATE providers
		SET name = ?, type = ?, base_url = ?, api_key = ?, extra_headers = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, name, pType, baseURL, encryptedKey, string(hb), en, id)
	if err != nil {
		return nil, err
	}
	d.cache.invalidateRoutes()
	return d.GetProvider(id)
}

func (d *DB) DeleteProvider(id int64) error {
	res, err := d.Conn.Exec(`DELETE FROM providers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateRoutes()
	return nil
}

// --- Routes (Fallback Queue Models) ---

// ListRoutesMetadata returns all routes using the in-memory snapshot cache
// without decrypting provider API keys. Encrypted ciphertext is retained in
// ProviderAPIKeyEncrypted so callers can decrypt only the selected route on demand.
func (d *DB) ListRoutesMetadata(alertThresholdSec int) ([]Route, error) {
	if cached, ok := d.cache.getRoutes(alertThresholdSec); ok {
		return cached, nil
	}

	rows, err := d.Conn.Query(`
		SELECT
			r.id, r.provider_id, p.name, p.type, p.base_url, p.api_key, p.extra_headers, p.enabled,
			r.model_name, r.display_name, r.priority, r.timeout_sec, r.capabilities,
			r.input_cost_per_1m, r.output_cost_per_1m, r.enabled, r.status,
			r.failure_count, r.consecutive_failures, r.last_error, r.last_raw_response, r.last_error_class,
			r.failed_at, r.ignored_until, r.cooldown_until, r.alert_dismissed_at, r.alert_notified_at, r.last_checked_at, r.last_success_at,
			r.avg_latency_ms, r.speed_latency_ms, r.speed_rank, r.speed_checked_at,
			r.total_requests, r.total_failures,
			r.created_at, r.updated_at
		FROM routes r
		JOIN providers p ON p.id = r.provider_id
		ORDER BY r.priority ASC, r.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now().UTC()
	cachedItems := make([]cachedRoute, 0)
	list := make([]Route, 0)
	for rows.Next() {
		var rt Route
		var pEnabled, rEnabled int
		var headersJSON, capsJSON string
		var failedAt, ignoredUntil, cooldownUntil, alertDismissedAt, alertNotifiedAt, lastChecked, lastSuccess, speedChecked sql.NullTime
		if err := rows.Scan(
			&rt.ID, &rt.ProviderID, &rt.ProviderName, &rt.ProviderType, &rt.ProviderBaseURL, &rt.ProviderAPIKeyEncrypted, &headersJSON, &pEnabled,
			&rt.ModelName, &rt.DisplayName, &rt.Priority, &rt.TimeoutSec, &capsJSON,
			&rt.InputCostPer1M, &rt.OutputCostPer1M, &rEnabled, &rt.Status,
			&rt.FailureCount, &rt.ConsecutiveFailures, &rt.LastError, &rt.LastRawResponse, &rt.LastErrorClass,
			&failedAt, &ignoredUntil, &cooldownUntil, &alertDismissedAt, &alertNotifiedAt, &lastChecked, &lastSuccess,
			&rt.AvgLatencyMs, &rt.SpeedLatencyMs, &rt.SpeedRank, &speedChecked,
			&rt.TotalRequests, &rt.TotalFailures,
			&rt.CreatedAt, &rt.UpdatedAt,
		); err != nil {
			return nil, err
		}
		rt.ProviderEnabled = pEnabled == 1
		rt.Enabled = rEnabled == 1
		rt.ProviderHeaders = map[string]string{}
		_ = json.Unmarshal([]byte(headersJSON), &rt.ProviderHeaders)
		var parsedCaps []string
		_ = json.Unmarshal([]byte(capsJSON), &parsedCaps)
		rt.Capabilities = NormalizeCapabilities(parsedCaps)
		rt.FailedAt = parseTimeNull(failedAt)
		rt.IgnoredUntil = parseTimeNull(ignoredUntil)
		rt.CooldownUntil = parseTimeNull(cooldownUntil)
		rt.LastCheckedAt = parseTimeNull(lastChecked)
		rt.LastSuccessAt = parseTimeNull(lastSuccess)
		rt.SpeedCheckedAt = parseTimeNull(speedChecked)
		dismissedAt := parseTimeNull(alertDismissedAt)
		notifiedAt := parseTimeNull(alertNotifiedAt)

		cachedItems = append(cachedItems, cachedRoute{
			route:            cloneRoute(rt),
			alertDismissedAt: cloneTimePtr(dismissedAt),
			alertNotifiedAt:  cloneTimePtr(notifiedAt),
		})
		computeRouteTimeFields(&rt, dismissedAt, notifiedAt, alertThresholdSec, now)
		list = append(list, rt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	d.cache.setRoutes(cachedItems)
	return list, nil
}

// DecryptRouteAPIKey decrypts rt.ProviderAPIKeyEncrypted into rt.ProviderAPIKey on demand.
func (d *DB) DecryptRouteAPIKey(rt *Route) error {
	if rt == nil || rt.ProviderAPIKey != "" || rt.ProviderAPIKeyEncrypted == "" {
		return nil
	}
	decryptedKey, err := d.decryptSecret(rt.ProviderAPIKeyEncrypted)
	if err != nil {
		return err
	}
	rt.ProviderAPIKey = decryptedKey
	return nil
}

// ListRoutes returns all routes with provider API keys decrypted on demand.
// Prefer ListRoutesMetadata + DecryptRouteAPIKey when only metadata or a single route key is needed.
func (d *DB) ListRoutes(alertThresholdSec int) ([]Route, error) {
	list, err := d.ListRoutesMetadata(alertThresholdSec)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if err := d.DecryptRouteAPIKey(&list[i]); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (d *DB) GetRouteMetadata(id int64, alertThresholdSec int) (*Route, error) {
	routes, err := d.ListRoutesMetadata(alertThresholdSec)
	if err != nil {
		return nil, err
	}
	for i := range routes {
		if routes[i].ID == id {
			return &routes[i], nil
		}
	}
	return nil, ErrNotFound
}

func (d *DB) GetRoute(id int64, alertThresholdSec int) (*Route, error) {
	rt, err := d.GetRouteMetadata(id, alertThresholdSec)
	if err != nil {
		return nil, err
	}
	if err := d.DecryptRouteAPIKey(rt); err != nil {
		return nil, err
	}
	return rt, nil
}

func (d *DB) CreateRoute(providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec ...int) (*Route, error) {
	tSec := 0
	if len(timeoutSec) > 0 && timeoutSec[0] > 0 {
		tSec = timeoutSec[0]
	}
	return d.CreateRouteWithCapabilities(providerID, modelName, displayName, priority, enabled, tSec, nil)
}

func (d *DB) CreateRouteWithCapabilities(providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec int, capabilities []string) (*Route, error) {
	return d.CreateRouteWithPricing(providerID, modelName, displayName, priority, enabled, timeoutSec, capabilities, 0, 0)
}

func (d *DB) CreateRouteWithPricing(providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec int, capabilities []string, inputCostPer1M, outputCostPer1M float64) (*Route, error) {
	if _, err := d.GetProvider(providerID); err != nil {
		return nil, err
	}
	if priority <= 0 {
		var maxP sql.NullInt64
		_ = d.Conn.QueryRow(`SELECT MAX(priority) FROM routes`).Scan(&maxP)
		priority = int(maxP.Int64) + 1
	}
	if displayName == "" {
		displayName = modelName
	}
	tSec := 0
	if timeoutSec > 0 {
		tSec = timeoutSec
	}
	if inputCostPer1M < 0 {
		inputCostPer1M = 0
	}
	if outputCostPer1M < 0 {
		outputCostPer1M = 0
	}
	en := 0
	if enabled {
		en = 1
	}
	normCaps := NormalizeCapabilities(capabilities)
	capsBytes, _ := json.Marshal(normCaps)
	res, err := d.Conn.Exec(`
		INSERT INTO routes (provider_id, model_name, display_name, priority, timeout_sec, capabilities, input_cost_per_1m, output_cost_per_1m, enabled, status)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'healthy')
	`, providerID, modelName, displayName, priority, tSec, string(capsBytes), inputCostPer1M, outputCostPer1M, en)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	d.cache.invalidateRoutes()
	return d.GetRoute(id, 60)
}

func (d *DB) UpdateRoute(id int64, providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec ...int) (*Route, error) {
	tSec := 0
	if len(timeoutSec) > 0 && timeoutSec[0] > 0 {
		tSec = timeoutSec[0]
	}
	return d.UpdateRouteWithCapabilities(id, providerID, modelName, displayName, priority, enabled, tSec, nil)
}

func (d *DB) UpdateRouteWithCapabilities(id int64, providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec int, capabilities *[]string) (*Route, error) {
	return d.UpdateRouteWithPricing(id, providerID, modelName, displayName, priority, enabled, timeoutSec, capabilities, nil, nil)
}

func (d *DB) UpdateRouteWithPricing(id int64, providerID int64, modelName, displayName string, priority int, enabled bool, timeoutSec int, capabilities *[]string, inputCostPer1M, outputCostPer1M *float64) (*Route, error) {
	if _, err := d.GetProvider(providerID); err != nil {
		return nil, err
	}
	existing, err := d.GetRoute(id, 60)
	if err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = modelName
	}
	tSec := 0
	if timeoutSec > 0 {
		tSec = timeoutSec
	}
	finalInCost := existing.InputCostPer1M
	if inputCostPer1M != nil {
		if *inputCostPer1M >= 0 {
			finalInCost = *inputCostPer1M
		} else {
			finalInCost = 0
		}
	}
	finalOutCost := existing.OutputCostPer1M
	if outputCostPer1M != nil {
		if *outputCostPer1M >= 0 {
			finalOutCost = *outputCostPer1M
		} else {
			finalOutCost = 0
		}
	}
	en := 0
	if enabled {
		en = 1
	}
	finalCaps := existing.Capabilities
	if capabilities != nil {
		finalCaps = NormalizeCapabilities(*capabilities)
	}
	capsBytes, _ := json.Marshal(finalCaps)
	res, err := d.Conn.Exec(`
		UPDATE routes
		SET provider_id = ?, model_name = ?, display_name = ?, priority = ?, timeout_sec = ?, capabilities = ?, input_cost_per_1m = ?, output_cost_per_1m = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, providerID, modelName, displayName, priority, tSec, string(capsBytes), finalInCost, finalOutCost, en, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	d.cache.invalidateRoutes()
	return d.GetRoute(id, 60)
}

func (d *DB) ReorderRoutes(orderedIDs []int64) error {
	tx, err := d.Conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	for idx, id := range orderedIDs {
		if _, err := tx.Exec(`UPDATE routes SET priority = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, idx+1, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) DeleteRoute(id int64) error {
	res, err := d.Conn.Exec(`DELETE FROM routes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) MarkRouteFailed(routeID int64, errMsg, rawResp string, fromHealthCheck bool) error {
	return d.MarkRouteFailedWithClass(routeID, "provider_error", errMsg, rawResp, fromHealthCheck)
}

func (d *DB) MarkRouteFailedWithClass(routeID int64, errClass, errMsg, rawResp string, fromHealthCheck bool) error {
	now := time.Now().UTC()
	var currentStatus string
	var currentFailedAt sql.NullTime
	err := d.Conn.QueryRow(`SELECT status, failed_at FROM routes WHERE id = ?`, routeID).Scan(&currentStatus, &currentFailedAt)
	if err != nil {
		return err
	}

	failedAt := now
	if currentStatus == "failed" && currentFailedAt.Valid {
		failedAt = currentFailedAt.Time.UTC()
	}
	if errClass == "" {
		errClass = "provider_error"
	}

	_, err = d.Conn.Exec(`
		UPDATE routes
		SET status = 'failed',
		    failure_count = failure_count + 1,
		    consecutive_failures = consecutive_failures + 1,
		    total_requests = total_requests + CASE WHEN ? THEN 0 ELSE 1 END,
		    total_failures = total_failures + CASE WHEN ? THEN 0 ELSE 1 END,
		    last_error = ?,
		    last_raw_response = ?,
		    last_error_class = ?,
		    cooldown_until = NULL,
		    failed_at = ?,
		    last_checked_at = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, fromHealthCheck, fromHealthCheck, errMsg, rawResp, errClass, failedAt, now, routeID)
	if err != nil {
		return err
	}

	eventType := "failed"
	if fromHealthCheck {
		eventType = "probe_failed"
	}
	if currentStatus != "failed" || fromHealthCheck {
		_, _ = d.Conn.Exec(`
			INSERT INTO health_events (route_id, event_type, message, raw_response, latency_ms)
			VALUES (?, ?, ?, ?, 0)
		`, routeID, eventType, errMsg, rawResp)
	}
	d.cache.invalidateRoutes()
	return nil
}

// MarkRouteCooldown places a healthy route into a temporary rate-limit cooldown
// without marking it failed or triggering outage alerts.
func (d *DB) MarkRouteCooldown(routeID int64, cooldownSec int, errMsg, rawResp string) error {
	if cooldownSec <= 0 {
		cooldownSec = 15
	}
	now := time.Now().UTC()
	until := now.Add(time.Duration(cooldownSec) * time.Second)
	res, err := d.Conn.Exec(`
		UPDATE routes
		SET total_requests = total_requests + 1,
		    total_failures = total_failures + 1,
		    last_error = ?,
		    last_raw_response = ?,
		    last_error_class = 'rate_limit',
		    cooldown_until = ?,
		    last_checked_at = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, errMsg, rawResp, until, now, routeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, _ = d.Conn.Exec(`
		INSERT INTO health_events (route_id, event_type, message, raw_response, latency_ms)
		VALUES (?, 'rate_limited', ?, ?, 0)
	`, routeID, fmt.Sprintf("Rate limited (%ds cooldown): %s", cooldownSec, errMsg), rawResp)
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) MarkRouteHealthy(routeID int64, latencyMs int64, fromHealthCheck bool) error {
	now := time.Now().UTC()
	// Fast path: when route is already healthy, update stats in a single SQL statement
	// and update the cached snapshot in place without forcing a full routes cache reload.
	res, err := d.Conn.Exec(`
		UPDATE routes
		SET consecutive_failures = 0,
		    last_error = '',
		    last_error_class = '',
		    cooldown_until = NULL,
		    last_success_at = ?,
		    last_checked_at = ?,
		    avg_latency_ms = CASE WHEN total_requests > 0 AND avg_latency_ms > 0 THEN (avg_latency_ms * 4 + ?) / 5 ELSE ? END,
		    total_requests = total_requests + CASE WHEN ? THEN 0 ELSE 1 END,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND status = 'healthy'
	`, now, now, latencyMs, latencyMs, fromHealthCheck, routeID)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 1 {
			if !d.cache.updateHealthyRouteInPlace(routeID, latencyMs, fromHealthCheck, now) {
				d.cache.invalidateRoutes()
			}
			return nil
		}
	}

	var prevStatus string
	var prevAvg int64
	var totalReqs int64
	err = d.Conn.QueryRow(`SELECT status, avg_latency_ms, total_requests FROM routes WHERE id = ?`, routeID).
		Scan(&prevStatus, &prevAvg, &totalReqs)
	if err != nil {
		return err
	}

	newAvg := latencyMs
	if totalReqs > 0 && prevAvg > 0 {
		newAvg = (prevAvg*4 + latencyMs) / 5
	}

	_, err = d.Conn.Exec(`
		UPDATE routes
		SET status = 'healthy',
		    consecutive_failures = 0,
		    failed_at = NULL,
		    ignored_until = NULL,
		    cooldown_until = NULL,
		    alert_dismissed_at = NULL,
		    alert_notified_at = NULL,
		    last_error = '',
		    last_error_class = '',
		    last_success_at = ?,
		    last_checked_at = ?,
		    avg_latency_ms = ?,
		    total_requests = total_requests + CASE WHEN ? THEN 0 ELSE 1 END,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, now, now, newAvg, fromHealthCheck, routeID)
	if err != nil {
		return err
	}

	if prevStatus == "failed" {
		_, _ = d.Conn.Exec(`
			INSERT INTO health_events (route_id, event_type, message, raw_response, latency_ms)
			VALUES (?, 'recovered', 'Model passed health check and was restored to active pool', '', ?)
		`, routeID, latencyMs)
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) MarkRouteAlertNotified(routeID int64) error {
	res, err := d.Conn.Exec(`UPDATE routes SET alert_notified_at = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, time.Now().UTC(), routeID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) DismissRouteAlert(routeID int64) error {
	res, err := d.Conn.Exec(`UPDATE routes SET alert_dismissed_at = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, time.Now().UTC(), routeID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) SetRouteIgnore(routeID int64, durationSec int64) error {
	var until any = nil
	if durationSec > 0 {
		until = time.Now().UTC().Add(time.Duration(durationSec) * time.Second)
	}
	res, err := d.Conn.Exec(`UPDATE routes SET ignored_until = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, until, routeID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateRoutes()
	return nil
}

// --- API Keys ---

func (d *DB) CreateAPIKey(userID int64, name, keyPrefix, keyHash string) (*APIKey, error) {
	return d.CreateAPIKeyWithLimits(userID, name, keyPrefix, keyHash, 0, 0, 0, "monthly")
}

func (d *DB) CreateAPIKeyWithLimits(userID int64, name, keyPrefix, keyHash string, rpmLimit, tpmLimit int, budgetLimitUSD float64, budgetPeriod string) (*APIKey, error) {
	if rpmLimit < 0 {
		rpmLimit = 0
	}
	if tpmLimit < 0 {
		tpmLimit = 0
	}
	if budgetLimitUSD < 0 {
		budgetLimitUSD = 0
	}
	period := NormalizeBudgetPeriod(budgetPeriod)
	now := time.Now().UTC()
	var resetAt any = nil
	if period != "total" {
		resetAt = CurrentBudgetPeriodStart(period, now)
	}
	res, err := d.Conn.Exec(`
		INSERT INTO api_keys (user_id, name, key_prefix, key_hash, enabled, rpm_limit, tpm_limit, budget_limit_usd, budget_period, budget_reset_at)
		VALUES (?, ?, ?, ?, 1, ?, ?, ?, ?, ?)
	`, userID, name, keyPrefix, keyHash, rpmLimit, tpmLimit, budgetLimitUSD, period, resetAt)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	d.cache.invalidateKeys()
	return d.GetAPIKeyByID(id)
}

func (d *DB) UpdateAPIKeyLimits(id int64, name *string, rpmLimit, tpmLimit *int, budgetLimitUSD *float64, budgetPeriod *string, resetSpend bool) (*APIKey, error) {
	d.cache.flushAPIKeyTouches()
	existing, err := d.GetAPIKeyByID(id)
	if err != nil {
		return nil, err
	}
	finalName := existing.Name
	if name != nil && *name != "" {
		finalName = *name
	}
	finalRPM := existing.RPMLimit
	if rpmLimit != nil {
		if *rpmLimit < 0 {
			finalRPM = 0
		} else {
			finalRPM = *rpmLimit
		}
	}
	finalTPM := existing.TPMLimit
	if tpmLimit != nil {
		if *tpmLimit < 0 {
			finalTPM = 0
		} else {
			finalTPM = *tpmLimit
		}
	}
	finalBudget := existing.BudgetLimitUSD
	if budgetLimitUSD != nil {
		if *budgetLimitUSD < 0 {
			finalBudget = 0
		} else {
			finalBudget = *budgetLimitUSD
		}
	}
	finalPeriod := NormalizeBudgetPeriod(existing.BudgetPeriod)
	if budgetPeriod != nil {
		finalPeriod = NormalizeBudgetPeriod(*budgetPeriod)
	}
	now := time.Now().UTC()
	var spentSQL = `spent_usd`
	var resetVal any = existing.BudgetResetAt
	if resetSpend {
		spentSQL = `0`
		if finalPeriod != "total" {
			s := CurrentBudgetPeriodStart(finalPeriod, now)
			resetVal = s
		} else {
			resetVal = now
		}
	} else if finalPeriod != "total" {
		start := CurrentBudgetPeriodStart(finalPeriod, now)
		if existing.BudgetResetAt == nil || existing.BudgetResetAt.UTC().Before(start) {
			spentSQL = `0`
			resetVal = start
		}
	}
	query := fmt.Sprintf(`
		UPDATE api_keys
		SET name = ?, rpm_limit = ?, tpm_limit = ?, budget_limit_usd = ?, budget_period = ?, spent_usd = %s, budget_reset_at = ?
		WHERE id = ?
	`, spentSQL)
	if _, err := d.Conn.Exec(query, finalName, finalRPM, finalTPM, finalBudget, finalPeriod, resetVal, id); err != nil {
		return nil, err
	}
	d.cache.invalidateKeys()
	return d.GetAPIKeyByID(id)
}

func scanAPIKeyRow(scanner interface{ Scan(...any) error }, now time.Time) (APIKey, error) {
	var k APIKey
	var enabled int
	var lastUsed, resetAt sql.NullTime
	err := scanner.Scan(
		&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &enabled,
		&k.RPMLimit, &k.TPMLimit, &k.BudgetLimitUSD, &k.BudgetPeriod,
		&k.SpentUSD, &resetAt, &k.TotalPromptTokens, &k.TotalCompletionTokens, &k.TotalSpentUSD,
		&lastUsed, &k.RequestCount, &k.CreatedAt,
	)
	if err != nil {
		return k, err
	}
	k.Enabled = enabled == 1
	k.BudgetPeriod = NormalizeBudgetPeriod(k.BudgetPeriod)
	k.LastUsedAt = parseTimeNull(lastUsed)
	k.BudgetResetAt = parseTimeNull(resetAt)
	k.SpentUSD = EffectiveKeySpent(k, now)
	return k, nil
}

const apiKeySelectCols = `id, user_id, name, key_prefix, key_hash, enabled, rpm_limit, tpm_limit, budget_limit_usd, budget_period, spent_usd, budget_reset_at, total_prompt_tokens, total_completion_tokens, total_spent_usd, last_used_at, request_count, created_at`

func (d *DB) GetAPIKeyByID(id int64) (*APIKey, error) {
	d.cache.flushAPIKeyTouches()
	row := d.Conn.QueryRow(`SELECT `+apiKeySelectCols+` FROM api_keys WHERE id = ?`, id)
	k, err := scanAPIKeyRow(row, time.Now().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

func (d *DB) LookupAPIKeyByHash(keyHash string) (*APIKey, error) {
	if cached, hit := d.cache.lookupAPIKey(keyHash); hit {
		if cached == nil {
			return nil, ErrNotFound
		}
		return cached, nil
	}

	if d.cache != nil {
		rows, err := d.Conn.Query(`SELECT ` + apiKeySelectCols + ` FROM api_keys WHERE enabled = 1`)
		if err != nil {
			return nil, err
		}
		err = d.cache.setAPIKeys(rows)
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
		if cached, hit := d.cache.lookupAPIKey(keyHash); hit {
			if cached == nil {
				return nil, ErrNotFound
			}
			return cached, nil
		}
	}

	row := d.Conn.QueryRow(`SELECT `+apiKeySelectCols+` FROM api_keys WHERE key_hash = ? AND enabled = 1`, keyHash)
	k, err := scanAPIKeyRow(row, time.Now().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &k, nil
}

func (d *DB) TouchAPIKey(id int64) {
	if d.cache != nil {
		d.cache.recordKeyTouch(id)
		return
	}
	_, _ = d.Conn.Exec(`
		UPDATE api_keys SET last_used_at = CURRENT_TIMESTAMP, request_count = request_count + 1 WHERE id = ?
	`, id)
}

func (d *DB) RecordAPIKeyUsage(id int64, promptTokens, completionTokens int, costUSD float64) {
	if id <= 0 {
		return
	}
	if d.cache != nil {
		d.cache.recordKeyUsage(id, promptTokens, completionTokens, costUSD)
		return
	}
	now := time.Now().UTC()
	var period string
	var resetAt sql.NullTime
	if err := d.Conn.QueryRow(`SELECT budget_period, budget_reset_at FROM api_keys WHERE id = ?`, id).Scan(&period, &resetAt); err != nil {
		return
	}
	normPeriod := NormalizeBudgetPeriod(period)
	periodStart := CurrentBudgetPeriodStart(normPeriod, now)
	if normPeriod != "total" && (!resetAt.Valid || resetAt.Time.UTC().Before(periodStart)) {
		_, _ = d.Conn.Exec(`
			UPDATE api_keys
			SET total_prompt_tokens = total_prompt_tokens + ?,
			    total_completion_tokens = total_completion_tokens + ?,
			    spent_usd = ?,
			    total_spent_usd = total_spent_usd + ?,
			    budget_reset_at = ?
			WHERE id = ?
		`, promptTokens, completionTokens, costUSD, costUSD, periodStart, id)
		return
	}
	_, _ = d.Conn.Exec(`
		UPDATE api_keys
		SET total_prompt_tokens = total_prompt_tokens + ?,
		    total_completion_tokens = total_completion_tokens + ?,
		    spent_usd = spent_usd + ?,
		    total_spent_usd = total_spent_usd + ?
		WHERE id = ?
	`, promptTokens, completionTokens, costUSD, costUSD, id)
}

func (d *DB) ListAPIKeys() ([]APIKey, error) {
	d.cache.flushAPIKeyTouches()
	rows, err := d.Conn.Query(`SELECT ` + apiKeySelectCols + ` FROM api_keys ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := time.Now().UTC()
	list := make([]APIKey, 0)
	for rows.Next() {
		k, err := scanAPIKeyRow(rows, now)
		if err != nil {
			return nil, err
		}
		list = append(list, k)
	}
	return list, rows.Err()
}

func (d *DB) ToggleAPIKey(id int64, enabled bool) error {
	en := 0
	if enabled {
		en = 1
	}
	res, err := d.Conn.Exec(`UPDATE api_keys SET enabled = ? WHERE id = ?`, en, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateKeys()
	return nil
}

func (d *DB) DeleteAPIKey(id int64) error {
	res, err := d.Conn.Exec(`DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateKeys()
	return nil
}

// --- Settings ---

func (d *DB) GetSettings() (*RouterSettings, error) {
	if cached := d.cache.getSettings(); cached != nil {
		return cached, nil
	}
	var s RouterSettings
	var pinned sql.NullInt64
	var streamingEn, autoRoutingEn, respCacheEn, strictModelEn int
	var webhookEventsJSON string
	err := d.Conn.QueryRow(`
		SELECT routing_mode, pinned_route_id, auto_routing_enabled, speed_check_interval_sec,
		       health_check_interval_sec, alert_threshold_sec, request_timeout_sec,
		       log_retention_sec, streaming_enabled, auth_rate_limit_max, auth_rate_limit_window_sec,
		       response_cache_enabled, response_cache_ttl_sec, global_budget_limit_usd, global_budget_period,
		       strict_model_routing, webhook_url, webhook_events, updated_at
		FROM router_settings WHERE id = 1
	`).Scan(
		&s.RoutingMode, &pinned, &autoRoutingEn, &s.SpeedCheckIntervalSec,
		&s.HealthCheckIntervalSec, &s.AlertThresholdSec,
		&s.RequestTimeoutSec, &s.LogRetentionSec, &streamingEn, &s.AuthRateLimitMax, &s.AuthRateLimitWindowSec,
		&respCacheEn, &s.ResponseCacheTTLSec, &s.GlobalBudgetLimitUSD, &s.GlobalBudgetPeriod,
		&strictModelEn, &s.WebhookURL, &webhookEventsJSON, &s.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	s.AutoRoutingEnabled = autoRoutingEn == 1
	s.StreamingEnabled = streamingEn == 1
	s.ResponseCacheEnabled = respCacheEn == 1
	s.StrictModelRouting = strictModelEn == 1
	s.WebhookURL = strings.TrimSpace(s.WebhookURL)
	var parsedWebhookEvents []string
	_ = json.Unmarshal([]byte(webhookEventsJSON), &parsedWebhookEvents)
	s.WebhookEvents = NormalizeWebhookEvents(parsedWebhookEvents)
	s.GlobalBudgetPeriod = NormalizeBudgetPeriod(s.GlobalBudgetPeriod)
	if s.GlobalBudgetLimitUSD < 0 {
		s.GlobalBudgetLimitUSD = 0
	}
	if s.ResponseCacheTTLSec <= 0 {
		s.ResponseCacheTTLSec = 300
	}
	if s.SpeedCheckIntervalSec < 5 {
		s.SpeedCheckIntervalSec = 60
	}
	if pinned.Valid {
		v := pinned.Int64
		s.PinnedRouteID = &v
	}
	d.cache.setSettings(&s)
	return &s, nil
}

func NormalizeWebhookEvents(events []string) []string {
	if events == nil {
		return []string{"outage", "recovered", "budget"}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(events))
	for _, ev := range events {
		norm := strings.ToLower(strings.TrimSpace(ev))
		switch norm {
		case "outage", "recovered", "budget":
			if !seen[norm] {
				seen[norm] = true
				out = append(out, norm)
			}
		}
	}
	return out
}

func (d *DB) UpdateSettings(s RouterSettings) (*RouterSettings, error) {
	if s.RoutingMode != "priority" && s.RoutingMode != "pinned" && s.RoutingMode != "cheapest" {
		s.RoutingMode = "priority"
	}
	if s.GlobalBudgetLimitUSD < 0 {
		s.GlobalBudgetLimitUSD = 0
	}
	s.GlobalBudgetPeriod = NormalizeBudgetPeriod(s.GlobalBudgetPeriod)
	if s.SpeedCheckIntervalSec <= 0 {
		s.SpeedCheckIntervalSec = 60
	} else if s.SpeedCheckIntervalSec < 5 {
		s.SpeedCheckIntervalSec = 5
	}
	if s.HealthCheckIntervalSec < 5 {
		s.HealthCheckIntervalSec = 5
	}
	if s.AlertThresholdSec < 5 {
		s.AlertThresholdSec = 5
	}
	if s.RequestTimeoutSec < 1 {
		s.RequestTimeoutSec = 1
	}
	if s.LogRetentionSec < 0 {
		s.LogRetentionSec = 0
	}
	if s.AuthRateLimitMax < 1 {
		s.AuthRateLimitMax = 5
	}
	if s.AuthRateLimitWindowSec < 10 {
		s.AuthRateLimitWindowSec = 10
	}
	if s.ResponseCacheTTLSec <= 0 {
		s.ResponseCacheTTLSec = 300
	}
	var pinned any = nil
	if s.PinnedRouteID != nil {
		pinned = *s.PinnedRouteID
	}
	autoRoutingEn := 0
	if s.AutoRoutingEnabled {
		autoRoutingEn = 1
	}
	streamEn := 0
	if s.StreamingEnabled {
		streamEn = 1
	}
	respCacheEn := 0
	if s.ResponseCacheEnabled {
		respCacheEn = 1
	}
	strictModelEn := 0
	if s.StrictModelRouting {
		strictModelEn = 1
	}
	s.WebhookURL = strings.TrimSpace(s.WebhookURL)
	s.WebhookEvents = NormalizeWebhookEvents(s.WebhookEvents)
	webhookEventsBytes, _ := json.Marshal(s.WebhookEvents)
	_, err := d.Conn.Exec(`
		UPDATE router_settings
		SET routing_mode = ?,
		    pinned_route_id = ?,
		    auto_routing_enabled = ?,
		    speed_check_interval_sec = ?,
		    health_check_interval_sec = ?,
		    alert_threshold_sec = ?,
		    request_timeout_sec = ?,
		    log_retention_sec = ?,
		    streaming_enabled = ?,
		    auth_rate_limit_max = ?,
		    auth_rate_limit_window_sec = ?,
		    response_cache_enabled = ?,
		    response_cache_ttl_sec = ?,
		    global_budget_limit_usd = ?,
		    global_budget_period = ?,
		    strict_model_routing = ?,
		    webhook_url = ?,
		    webhook_events = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = 1
	`, s.RoutingMode, pinned, autoRoutingEn, s.SpeedCheckIntervalSec, s.HealthCheckIntervalSec, s.AlertThresholdSec, s.RequestTimeoutSec, s.LogRetentionSec, streamEn, s.AuthRateLimitMax, s.AuthRateLimitWindowSec, respCacheEn, s.ResponseCacheTTLSec, s.GlobalBudgetLimitUSD, s.GlobalBudgetPeriod, strictModelEn, s.WebhookURL, string(webhookEventsBytes))
	if err != nil {
		return nil, err
	}
	d.cache.invalidateSettings()
	d.cache.invalidateGlobalSpend()
	return d.GetSettings()
}

// --- Routing Profiles (Virtual Model Aliases) ---

func NormalizeProfileName(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func NormalizeProfileStrategy(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "fastest", "speed", "auto":
		return "fastest"
	case "cheapest", "cost", "lowest_cost":
		return "cheapest"
	default:
		return "priority"
	}
}

func (d *DB) ListRoutingProfiles() ([]RoutingProfile, error) {
	if cached, ok := d.cache.getProfiles(); ok {
		return cached, nil
	}
	rows, err := d.Conn.Query(`
		SELECT id, name, description, strategy, route_ids, capabilities, languages, strict, enabled, created_at, updated_at
		FROM routing_profiles
		ORDER BY name ASC, id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]RoutingProfile, 0)
	for rows.Next() {
		var p RoutingProfile
		var routeIDsJSON, capsJSON, langsJSON string
		var strictInt, enabledInt int
		if err := rows.Scan(
			&p.ID, &p.Name, &p.Description, &p.Strategy, &routeIDsJSON, &capsJSON, &langsJSON,
			&strictInt, &enabledInt, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return nil, err
		}
		p.Strategy = NormalizeProfileStrategy(p.Strategy)
		p.Strict = strictInt == 1
		p.Enabled = enabledInt == 1
		p.RouteIDs = []int64{}
		_ = json.Unmarshal([]byte(routeIDsJSON), &p.RouteIDs)
		var rawCaps, rawLangs []string
		_ = json.Unmarshal([]byte(capsJSON), &rawCaps)
		_ = json.Unmarshal([]byte(langsJSON), &rawLangs)
		p.Capabilities = NormalizeCapabilities(rawCaps)
		p.Languages = NormalizeLanguages(rawLangs)
		list = append(list, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	d.cache.setProfiles(list)
	return list, nil
}

func (d *DB) GetRoutingProfile(id int64) (*RoutingProfile, error) {
	list, err := d.ListRoutingProfiles()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			cp := list[i]
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func (d *DB) GetRoutingProfileByName(name string) (*RoutingProfile, error) {
	norm := NormalizeProfileName(name)
	if norm == "" {
		return nil, ErrNotFound
	}
	list, err := d.ListRoutingProfiles()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if strings.EqualFold(list[i].Name, norm) {
			cp := list[i]
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

func sanitizeRouteIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return []int64{}
	}
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (d *DB) CreateRoutingProfile(p RoutingProfile) (*RoutingProfile, error) {
	p.Name = NormalizeProfileName(p.Name)
	if p.Name == "" {
		return nil, errors.New("profile name is required")
	}
	switch p.Name {
	case "router-auto", "router-fastest", "router-cheapest", "auto":
		return nil, fmt.Errorf("profile name %q is reserved", p.Name)
	}
	p.Description = strings.TrimSpace(p.Description)
	p.Strategy = NormalizeProfileStrategy(p.Strategy)
	p.RouteIDs = sanitizeRouteIDs(p.RouteIDs)
	p.Capabilities = NormalizeCapabilities(p.Capabilities)
	p.Languages = NormalizeLanguages(p.Languages)

	routeBytes, _ := json.Marshal(p.RouteIDs)
	capsBytes, _ := json.Marshal(p.Capabilities)
	langsBytes, _ := json.Marshal(p.Languages)
	strictInt := 0
	if p.Strict {
		strictInt = 1
	}
	enabledInt := 0
	if p.Enabled {
		enabledInt = 1
	}
	res, err := d.Conn.Exec(`
		INSERT INTO routing_profiles (name, description, strategy, route_ids, capabilities, languages, strict, enabled)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, p.Name, p.Description, p.Strategy, string(routeBytes), string(capsBytes), string(langsBytes), strictInt, enabledInt)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	d.cache.invalidateProfiles()
	return d.GetRoutingProfile(id)
}

func (d *DB) UpdateRoutingProfile(id int64, p RoutingProfile) (*RoutingProfile, error) {
	p.Name = NormalizeProfileName(p.Name)
	if p.Name == "" {
		return nil, errors.New("profile name is required")
	}
	switch p.Name {
	case "router-auto", "router-fastest", "router-cheapest", "auto":
		return nil, fmt.Errorf("profile name %q is reserved", p.Name)
	}
	p.Description = strings.TrimSpace(p.Description)
	p.Strategy = NormalizeProfileStrategy(p.Strategy)
	p.RouteIDs = sanitizeRouteIDs(p.RouteIDs)
	p.Capabilities = NormalizeCapabilities(p.Capabilities)
	p.Languages = NormalizeLanguages(p.Languages)

	routeBytes, _ := json.Marshal(p.RouteIDs)
	capsBytes, _ := json.Marshal(p.Capabilities)
	langsBytes, _ := json.Marshal(p.Languages)
	strictInt := 0
	if p.Strict {
		strictInt = 1
	}
	enabledInt := 0
	if p.Enabled {
		enabledInt = 1
	}
	res, err := d.Conn.Exec(`
		UPDATE routing_profiles
		SET name = ?, description = ?, strategy = ?, route_ids = ?, capabilities = ?, languages = ?, strict = ?, enabled = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`, p.Name, p.Description, p.Strategy, string(routeBytes), string(capsBytes), string(langsBytes), strictInt, enabledInt, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}
	d.cache.invalidateProfiles()
	return d.GetRoutingProfile(id)
}

func (d *DB) DeleteRoutingProfile(id int64) error {
	res, err := d.Conn.Exec(`DELETE FROM routing_profiles WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	d.cache.invalidateProfiles()
	return nil
}

// --- Logs & Health Events & Stats ---

func (d *DB) InsertRequestLog(l RequestLog) error {
	if d.cache != nil && l.CostUSD > 0 {
		d.cache.addGlobalSpend(l.CostUSD, time.Now().UTC())
	}
	if d.cache != nil && d.cache.enqueueLog(l) {
		return nil
	}
	return d.insertRequestLogSync(l)
}

func (d *DB) insertRequestLogSync(l RequestLog) error {
	chainBytes, _ := json.Marshal(l.FallbackChain)
	reqCaps := NormalizeCapabilities(l.RequestedCapabilities)
	reqCapsBytes, _ := json.Marshal(reqCaps)
	succ := 0
	if l.Success {
		succ = 1
	}
	cHit := 0
	if l.CacheHit {
		cHit = 1
	}
	_, err := d.Conn.Exec(`
		INSERT INTO request_logs (
			api_key_id, requested_model, requested_capabilities, routed_route_id, provider_name, actual_model,
			status_code, success, attempts, fallback_chain, latency_ms,
			prompt_tokens, completion_tokens, cost_usd, saved_cost_usd, cache_hit, error_message, raw_response
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, l.APIKeyID, l.RequestedModel, string(reqCapsBytes), l.RoutedRouteID, l.ProviderName, l.ActualModel,
		l.StatusCode, succ, l.Attempts, string(chainBytes), l.LatencyMs,
		l.PromptTokens, l.CompletionTokens, l.CostUSD, l.SavedCostUSD, cHit, l.ErrorMessage, l.RawResponse)
	return err
}

func (d *DB) ListRequestLogs(limit int) ([]RequestLog, error) {
	d.FlushLogs()
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.Conn.Query(`
		SELECT id, api_key_id, requested_model, requested_capabilities, routed_route_id, provider_name, actual_model,
		       status_code, success, attempts, fallback_chain, latency_ms,
		       prompt_tokens, completion_tokens, cost_usd, saved_cost_usd, cache_hit, error_message, raw_response, created_at
		FROM request_logs
		ORDER BY id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]RequestLog, 0)
	for rows.Next() {
		var l RequestLog
		var apiKeyID, routedID sql.NullInt64
		var succ, cHit int
		var chainJSON, capsJSON string
		if err := rows.Scan(
			&l.ID, &apiKeyID, &l.RequestedModel, &capsJSON, &routedID, &l.ProviderName, &l.ActualModel,
			&l.StatusCode, &succ, &l.Attempts, &chainJSON, &l.LatencyMs,
			&l.PromptTokens, &l.CompletionTokens, &l.CostUSD, &l.SavedCostUSD, &cHit, &l.ErrorMessage, &l.RawResponse, &l.CreatedAt,
		); err != nil {
			return nil, err
		}
		if apiKeyID.Valid {
			v := apiKeyID.Int64
			l.APIKeyID = &v
		}
		if routedID.Valid {
			v := routedID.Int64
			l.RoutedRouteID = &v
		}
		l.Success = succ == 1
		l.CacheHit = cHit == 1
		l.FallbackChain = []FallbackAttempt{}
		_ = json.Unmarshal([]byte(chainJSON), &l.FallbackChain)
		var parsedCaps []string
		_ = json.Unmarshal([]byte(capsJSON), &parsedCaps)
		l.RequestedCapabilities = NormalizeCapabilities(parsedCaps)
		list = append(list, l)
	}
	return list, rows.Err()
}

func (d *DB) ListHealthEvents(limit int) ([]HealthEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.Conn.Query(`
		SELECT h.id, h.route_id, p.name, r.model_name, h.event_type, h.message, h.raw_response, h.latency_ms, h.created_at
		FROM health_events h
		JOIN routes r ON r.id = h.route_id
		JOIN providers p ON p.id = r.provider_id
		ORDER BY h.id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]HealthEvent, 0)
	for rows.Next() {
		var e HealthEvent
		if err := rows.Scan(&e.ID, &e.RouteID, &e.ProviderName, &e.ModelName, &e.EventType, &e.Message, &e.RawResponse, &e.LatencyMs, &e.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

func (d *DB) GetPeriodGlobalSpend(period string) (float64, error) {
	normPeriod := NormalizeBudgetPeriod(period)
	now := time.Now().UTC()
	periodStart := CurrentBudgetPeriodStart(normPeriod, now)

	if d.cache != nil {
		d.cache.globalSpendMu.Lock()
		gs := d.cache.globalSpend
		if gs.loaded && gs.period == normPeriod && (normPeriod == "total" || !gs.periodStart.Before(periodStart)) {
			val := gs.spentUSD
			d.cache.globalSpendMu.Unlock()
			return val, nil
		}
		d.cache.globalSpendMu.Unlock()
	}

	d.FlushLogs()
	var spent float64
	var err error
	if normPeriod == "total" {
		err = d.Conn.QueryRow(`SELECT COALESCE(SUM(cost_usd), 0) FROM request_logs`).Scan(&spent)
	} else {
		err = d.Conn.QueryRow(`SELECT COALESCE(SUM(cost_usd), 0) FROM request_logs WHERE created_at >= ?`, periodStart.Format("2006-01-02 15:04:05")).Scan(&spent)
	}
	if err != nil {
		return 0, err
	}

	if d.cache != nil {
		d.cache.globalSpendMu.Lock()
		d.cache.globalSpend = cachedGlobalSpend{
			period:      normPeriod,
			periodStart: periodStart,
			spentUSD:    spent,
			loaded:      true,
		}
		d.cache.globalSpendMu.Unlock()
	}
	return spent, nil
}

func (d *DB) GetDashboardStats(alertThresholdSec int) (*DashboardStats, error) {
	d.FlushLogs()
	st := &DashboardStats{}
	var avgLat sql.NullFloat64
	err := d.Conn.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN success = 1 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN success = 0 THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN attempts > 1 THEN 1 ELSE 0 END), 0),
			AVG(CASE WHEN success = 1 THEN latency_ms END),
			COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0),
			COALESCE(SUM(cost_usd), 0),
			COALESCE(SUM(saved_cost_usd), 0)
		FROM request_logs
	`).Scan(
		&st.TotalRequests, &st.SuccessfulReqs, &st.FailedReqs, &st.FailoversTriggered, &avgLat,
		&st.TotalPromptTokens, &st.TotalCompletionTokens, &st.TotalCostUSD, &st.SavedCostUSD,
	)
	if err != nil {
		return nil, fmt.Errorf("stats query: %w", err)
	}
	if settings, sErr := d.GetSettings(); sErr == nil {
		if pCost, pErr := d.GetPeriodGlobalSpend(settings.GlobalBudgetPeriod); pErr == nil {
			st.PeriodCostUSD = pCost
		}
	}
	if st.TotalRequests > 0 {
		st.SuccessRate = float64(st.SuccessfulReqs) * 100.0 / float64(st.TotalRequests)
	} else {
		st.SuccessRate = 100.0
	}
	if avgLat.Valid {
		st.AvgLatencyMs = int64(avgLat.Float64)
	}

	routes, err := d.ListRoutesMetadata(alertThresholdSec)
	if err != nil {
		return nil, err
	}
	for _, r := range routes {
		if !r.Enabled || !r.ProviderEnabled {
			st.DisabledRoutes++
			continue
		}
		if r.Status == "failed" {
			st.FailingRoutes++
			if r.IsAlerting {
				st.ActiveAlerts++
			}
		} else {
			st.HealthyRoutes++
		}
	}
	return st, nil
}

func (d *DB) GetCostSummary(days int) (*CostSummary, error) {
	d.FlushLogs()
	d.cache.flushAPIKeyTouches()
	if days <= 0 || days > 90 {
		days = 14
	}
	settings, err := d.GetSettings()
	if err != nil {
		return nil, err
	}
	period := NormalizeBudgetPeriod(settings.GlobalBudgetPeriod)
	summary := &CostSummary{
		Period:               period,
		GlobalBudgetLimitUSD: settings.GlobalBudgetLimitUSD,
		ByModel:              make([]ModelCostBreakdown, 0),
		ByKey:                make([]KeyCostBreakdown, 0),
		Daily:                make([]DailyCostPoint, 0),
	}

	if err := d.Conn.QueryRow(`
		SELECT
			COALESCE(SUM(cost_usd), 0),
			COALESCE(SUM(saved_cost_usd), 0),
			COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0)
		FROM request_logs
	`).Scan(&summary.TotalCostUSD, &summary.SavedCostUSD, &summary.TotalPromptTokens, &summary.TotalCompletionTokens); err != nil {
		return nil, err
	}

	if periodCost, err := d.GetPeriodGlobalSpend(period); err == nil {
		summary.PeriodCostUSD = periodCost
	}
	todayStart := CurrentBudgetPeriodStart("daily", time.Now().UTC()).Format("2006-01-02 15:04:05")
	_ = d.Conn.QueryRow(`SELECT COALESCE(SUM(cost_usd), 0) FROM request_logs WHERE created_at >= ?`, todayStart).Scan(&summary.TodayCostUSD)

	modelRows, err := d.Conn.Query(`
		SELECT
			routed_route_id,
			provider_name,
			actual_model,
			COUNT(*),
			COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0),
			COALESCE(SUM(cost_usd), 0),
			COALESCE(SUM(saved_cost_usd), 0)
		FROM request_logs
		WHERE actual_model != ''
		GROUP BY routed_route_id, provider_name, actual_model
		ORDER BY SUM(cost_usd) DESC, COUNT(*) DESC
		LIMIT 50
	`)
	if err != nil {
		return nil, err
	}
	for modelRows.Next() {
		var m ModelCostBreakdown
		var rid sql.NullInt64
		if err := modelRows.Scan(&rid, &m.ProviderName, &m.ModelName, &m.Requests, &m.PromptTokens, &m.CompletionTokens, &m.CostUSD, &m.SavedCostUSD); err != nil {
			_ = modelRows.Close()
			return nil, err
		}
		if rid.Valid {
			v := rid.Int64
			m.RouteID = &v
		}
		summary.ByModel = append(summary.ByModel, m)
	}
	_ = modelRows.Close()

	keys, err := d.ListAPIKeys()
	if err == nil {
		for _, k := range keys {
			summary.ByKey = append(summary.ByKey, KeyCostBreakdown{
				KeyID:                 k.ID,
				Name:                  k.Name,
				KeyPrefix:             k.KeyPrefix,
				Enabled:               k.Enabled,
				RPMLimit:              k.RPMLimit,
				TPMLimit:              k.TPMLimit,
				BudgetLimitUSD:        k.BudgetLimitUSD,
				BudgetPeriod:          k.BudgetPeriod,
				SpentUSD:              k.SpentUSD,
				TotalSpentUSD:         k.TotalSpentUSD,
				TotalPromptTokens:     k.TotalPromptTokens,
				TotalCompletionTokens: k.TotalCompletionTokens,
				RequestCount:          k.RequestCount,
			})
		}
	}

	since := time.Now().UTC().AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	dailyRows, err := d.Conn.Query(`
		SELECT
			substr(created_at, 1, 10) AS day,
			COUNT(*),
			COALESCE(SUM(prompt_tokens), 0),
			COALESCE(SUM(completion_tokens), 0),
			COALESCE(SUM(cost_usd), 0),
			COALESCE(SUM(saved_cost_usd), 0)
		FROM request_logs
		WHERE substr(created_at, 1, 10) >= ?
		GROUP BY day
		ORDER BY day ASC
	`, since)
	if err != nil {
		return nil, err
	}
	for dailyRows.Next() {
		var p DailyCostPoint
		if err := dailyRows.Scan(&p.Date, &p.Requests, &p.PromptTokens, &p.CompletionTokens, &p.CostUSD, &p.SavedCostUSD); err != nil {
			_ = dailyRows.Close()
			return nil, err
		}
		summary.Daily = append(summary.Daily, p)
	}
	_ = dailyRows.Close()

	return summary, nil
}

func (d *DB) RecordSpeedCheckResults(results []SpeedCheckInput) error {
	now := time.Now().UTC()
	tx, err := d.Conn.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// Reset all existing ranks first so disabled, failed, or removed routes are unranked (rank = 0)
	if _, err := tx.Exec(`UPDATE routes SET speed_rank = 0`); err != nil {
		return err
	}

	for _, res := range results {
		succ := 0
		rank := 0
		if res.Success {
			succ = 1
			rank = res.Rank
		}
		if _, err := tx.Exec(`
			UPDATE routes
			SET speed_latency_ms = ?,
			    speed_rank = ?,
			    speed_checked_at = ?,
			    updated_at = CURRENT_TIMESTAMP
			WHERE id = ?
		`, res.LatencyMs, rank, now, res.RouteID); err != nil {
			return err
		}
		if _, err := tx.Exec(`
			INSERT INTO speed_checks (route_id, latency_ms, rank, success, error_message)
			VALUES (?, ?, ?, ?, ?)
		`, res.RouteID, res.LatencyMs, rank, succ, res.ErrorMessage); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	d.cache.invalidateRoutes()
	return nil
}

func (d *DB) ListSpeedChecks(limit int) ([]SpeedCheck, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := d.Conn.Query(`
		SELECT s.id, s.route_id, p.name, r.model_name, s.latency_ms, s.rank, s.success, s.error_message, s.created_at
		FROM speed_checks s
		JOIN routes r ON r.id = s.route_id
		JOIN providers p ON p.id = r.provider_id
		ORDER BY s.id DESC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]SpeedCheck, 0)
	for rows.Next() {
		var sc SpeedCheck
		var succ int
		if err := rows.Scan(&sc.ID, &sc.RouteID, &sc.ProviderName, &sc.ModelName, &sc.LatencyMs, &sc.Rank, &succ, &sc.ErrorMessage, &sc.CreatedAt); err != nil {
			return nil, err
		}
		sc.Success = succ == 1
		list = append(list, sc)
	}
	return list, rows.Err()
}

func (d *DB) PurgeOldLogsAndEvents(retentionSec int) (int64, int64, error) {
	d.FlushLogs()
	if retentionSec <= 0 {
		return 0, 0, nil
	}
	offset := fmt.Sprintf("-%d seconds", retentionSec)

	evRes, err := d.Conn.Exec(`DELETE FROM health_events WHERE created_at <= datetime('now', ?)`, offset)
	if err != nil {
		return 0, 0, err
	}
	deletedEvents, _ := evRes.RowsAffected()

	logRes, err := d.Conn.Exec(`DELETE FROM request_logs WHERE created_at <= datetime('now', ?)`, offset)
	if err != nil {
		return deletedEvents, 0, err
	}
	deletedLogs, _ := logRes.RowsAffected()

	_, _ = d.Conn.Exec(`DELETE FROM speed_checks WHERE created_at <= datetime('now', ?)`, offset)
	d.cache.invalidateGlobalSpend()

	return deletedEvents, deletedLogs, nil
}

func (d *DB) ClearAllLogsAndEvents() (int64, int64, error) {
	d.FlushLogs()
	evRes, err := d.Conn.Exec(`DELETE FROM health_events`)
	if err != nil {
		return 0, 0, err
	}
	deletedEvents, _ := evRes.RowsAffected()

	logRes, err := d.Conn.Exec(`DELETE FROM request_logs`)
	if err != nil {
		return deletedEvents, 0, err
	}
	deletedLogs, _ := logRes.RowsAffected()

	_, _ = d.Conn.Exec(`DELETE FROM speed_checks`)
	d.cache.invalidateGlobalSpend()

	return deletedEvents, deletedLogs, nil
}

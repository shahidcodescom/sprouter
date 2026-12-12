package db

import (
	"database/sql"
	"encoding/json"
	"sync"
	"time"
)

type cachedRoute struct {
	route            Route // ProviderAPIKey is always ""; ProviderAPIKeyEncrypted holds ciphertext only
	alertDismissedAt *time.Time
	alertNotifiedAt  *time.Time
}

type cachedSession struct {
	user      User
	expiresAt time.Time
}

type pendingTouch struct {
	count            int64
	lastUsed         time.Time
	promptTokens     int64
	completionTokens int64
	costUSD          float64
}

type cachedGlobalSpend struct {
	period      string
	periodStart time.Time
	spentUSD    float64
	loaded      bool
}

// dbCache provides thread-safe, in-process caching and write batching for hot-path
// database operations so single-binary deployments avoid SQLite lock contention.
// Provider API keys are cached only in their encrypted form and decrypted on demand.
type dbCache struct {
	db *DB

	settingsMu sync.RWMutex
	settings   *RouterSettings

	routesMu sync.RWMutex
	routes   []cachedRoute

	keysMu     sync.RWMutex
	keysByHash map[string]APIKey

	profilesMu sync.RWMutex
	profiles   []RoutingProfile

	sessMu   sync.RWMutex
	sessions map[string]cachedSession

	touchMu        sync.Mutex
	pendingTouches map[int64]pendingTouch

	globalSpendMu sync.Mutex
	globalSpend   cachedGlobalSpend

	logQueue     chan RequestLog
	flushLogsReq chan chan struct{}

	stopCh chan struct{}
	doneCh chan struct{}
	once   sync.Once
}

func newDBCache(d *DB) *dbCache {
	c := &dbCache{
		db:             d,
		sessions:       make(map[string]cachedSession),
		pendingTouches: make(map[int64]pendingTouch),
		logQueue:       make(chan RequestLog, 2048),
		flushLogsReq:   make(chan chan struct{}),
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
	}
	go c.runWorkers()
	return c
}

func (c *dbCache) stop() {
	c.once.Do(func() {
		close(c.stopCh)
		<-c.doneCh
	})
}

func (c *dbCache) runWorkers() {
	defer close(c.doneCh)
	touchTicker := time.NewTicker(2 * time.Second)
	logTicker := time.NewTicker(250 * time.Millisecond)
	defer touchTicker.Stop()
	defer logTicker.Stop()

	batch := make([]RequestLog, 0, 64)
	flushBatch := func() {
		if len(batch) == 0 {
			return
		}
		c.writeLogBatch(batch)
		batch = batch[:0]
	}

	for {
		select {
		case item := <-c.logQueue:
			batch = append(batch, item)
			if len(batch) >= 64 {
				flushBatch()
			}
		case ack := <-c.flushLogsReq:
		drain:
			for {
				select {
				case item := <-c.logQueue:
					batch = append(batch, item)
					if len(batch) >= 64 {
						flushBatch()
					}
				default:
					break drain
				}
			}
			flushBatch()
			close(ack)
		case <-logTicker.C:
			flushBatch()
		case <-touchTicker.C:
			c.flushAPIKeyTouches()
		case <-c.stopCh:
		drainStop:
			for {
				select {
				case item := <-c.logQueue:
					batch = append(batch, item)
					if len(batch) >= 64 {
						flushBatch()
					}
				default:
					break drainStop
				}
			}
			flushBatch()
			c.flushAPIKeyTouches()
			return
		}
	}
}

func (c *dbCache) writeLogBatch(batch []RequestLog) {
	if len(batch) == 0 || c.db == nil || c.db.Conn == nil {
		return
	}
	if len(batch) == 1 {
		_ = c.db.insertRequestLogSync(batch[0])
		return
	}

	tx, err := c.db.Conn.Begin()
	if err != nil {
		for _, item := range batch {
			_ = c.db.insertRequestLogSync(item)
		}
		return
	}
	stmt, err := tx.Prepare(`
		INSERT INTO request_logs (
			api_key_id, requested_model, requested_capabilities, routed_route_id, provider_name, actual_model,
			status_code, success, attempts, fallback_chain, latency_ms,
			prompt_tokens, completion_tokens, cost_usd, saved_cost_usd, cache_hit, error_message, raw_response
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		for _, item := range batch {
			_ = c.db.insertRequestLogSync(item)
		}
		return
	}
	defer stmt.Close()

	for _, l := range batch {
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
		_, _ = stmt.Exec(
			l.APIKeyID, l.RequestedModel, string(reqCapsBytes), l.RoutedRouteID, l.ProviderName, l.ActualModel,
			l.StatusCode, succ, l.Attempts, string(chainBytes), l.LatencyMs,
			l.PromptTokens, l.CompletionTokens, l.CostUSD, l.SavedCostUSD, cHit, l.ErrorMessage, l.RawResponse,
		)
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
	}
}

func (c *dbCache) flushLogs() {
	if c == nil {
		return
	}
	ack := make(chan struct{})
	select {
	case c.flushLogsReq <- ack:
		<-ack
	case <-c.doneCh:
	}
}

func (c *dbCache) enqueueLog(l RequestLog) bool {
	if c == nil {
		return false
	}
	select {
	case <-c.stopCh:
		return false
	default:
	}
	select {
	case c.logQueue <- l:
		return true
	default:
		return false
	}
}

func (c *dbCache) recordKeyTouch(id int64) {
	if c == nil || id <= 0 {
		return
	}
	now := time.Now().UTC()
	c.touchMu.Lock()
	pt := c.pendingTouches[id]
	pt.count++
	pt.lastUsed = now
	c.pendingTouches[id] = pt
	c.touchMu.Unlock()
}

func (c *dbCache) recordKeyUsage(id int64, promptTokens, completionTokens int, costUSD float64) {
	if c == nil || id <= 0 {
		return
	}
	now := time.Now().UTC()
	c.touchMu.Lock()
	pt := c.pendingTouches[id]
	if pt.lastUsed.IsZero() {
		pt.lastUsed = now
	}
	if promptTokens > 0 {
		pt.promptTokens += int64(promptTokens)
	}
	if completionTokens > 0 {
		pt.completionTokens += int64(completionTokens)
	}
	if costUSD > 0 {
		pt.costUSD += costUSD
	}
	c.pendingTouches[id] = pt
	c.touchMu.Unlock()

	// Update cached API key immediately so concurrent budget checks see current spend without DB roundtrips.
	c.keysMu.Lock()
	if c.keysByHash != nil {
		for hash, k := range c.keysByHash {
			if k.ID != id {
				continue
			}
			period := NormalizeBudgetPeriod(k.BudgetPeriod)
			start := CurrentBudgetPeriodStart(period, now)
			if period != "total" && (k.BudgetResetAt == nil || k.BudgetResetAt.UTC().Before(start)) {
				k.SpentUSD = 0
				s := start
				k.BudgetResetAt = &s
			}
			if promptTokens > 0 {
				k.TotalPromptTokens += int64(promptTokens)
			}
			if completionTokens > 0 {
				k.TotalCompletionTokens += int64(completionTokens)
			}
			if costUSD > 0 {
				k.SpentUSD += costUSD
				k.TotalSpentUSD += costUSD
			}
			c.keysByHash[hash] = k
		}
	}
	c.keysMu.Unlock()
}

func (c *dbCache) addGlobalSpend(costUSD float64, now time.Time) {
	if c == nil || costUSD <= 0 {
		return
	}
	c.globalSpendMu.Lock()
	if c.globalSpend.loaded {
		start := CurrentBudgetPeriodStart(c.globalSpend.period, now)
		if c.globalSpend.period != "total" && c.globalSpend.periodStart.Before(start) {
			c.globalSpend.periodStart = start
			c.globalSpend.spentUSD = 0
		}
		c.globalSpend.spentUSD += costUSD
	}
	c.globalSpendMu.Unlock()
}

func (c *dbCache) invalidateGlobalSpend() {
	if c == nil {
		return
	}
	c.globalSpendMu.Lock()
	c.globalSpend = cachedGlobalSpend{}
	c.globalSpendMu.Unlock()
}

func (c *dbCache) flushAPIKeyTouches() {
	if c == nil || c.db == nil || c.db.Conn == nil {
		return
	}
	c.touchMu.Lock()
	if len(c.pendingTouches) == 0 {
		c.touchMu.Unlock()
		return
	}
	snapshot := c.pendingTouches
	c.pendingTouches = make(map[int64]pendingTouch)
	c.touchMu.Unlock()

	now := time.Now().UTC()
	tx, err := c.db.Conn.Begin()
	if err != nil {
		return
	}

	for id, pt := range snapshot {
		var period string
		var resetAt sql.NullTime
		if err := tx.QueryRow(`SELECT budget_period, budget_reset_at FROM api_keys WHERE id = ?`, id).Scan(&period, &resetAt); err != nil {
			continue
		}
		normPeriod := NormalizeBudgetPeriod(period)
		periodStart := CurrentBudgetPeriodStart(normPeriod, now)
		needReset := normPeriod != "total" && (!resetAt.Valid || resetAt.Time.UTC().Before(periodStart))
		if needReset {
			_, _ = tx.Exec(`
				UPDATE api_keys
				SET last_used_at = ?,
				    request_count = request_count + ?,
				    total_prompt_tokens = total_prompt_tokens + ?,
				    total_completion_tokens = total_completion_tokens + ?,
				    spent_usd = ?,
				    total_spent_usd = total_spent_usd + ?,
				    budget_reset_at = ?
				WHERE id = ?
			`, pt.lastUsed, pt.count, pt.promptTokens, pt.completionTokens, pt.costUSD, pt.costUSD, periodStart, id)
		} else {
			_, _ = tx.Exec(`
				UPDATE api_keys
				SET last_used_at = ?,
				    request_count = request_count + ?,
				    total_prompt_tokens = total_prompt_tokens + ?,
				    total_completion_tokens = total_completion_tokens + ?,
				    spent_usd = spent_usd + ?,
				    total_spent_usd = total_spent_usd + ?
				WHERE id = ?
			`, pt.lastUsed, pt.count, pt.promptTokens, pt.completionTokens, pt.costUSD, pt.costUSD, id)
		}
	}
	if err := tx.Commit(); err != nil {
		_ = tx.Rollback()
		return
	}

	c.keysMu.Lock()
	if c.keysByHash != nil {
		for hash, k := range c.keysByHash {
			if pt, ok := snapshot[k.ID]; ok {
				k.RequestCount += pt.count
				ts := pt.lastUsed
				k.LastUsedAt = &ts
				c.keysByHash[hash] = k
			}
		}
	}
	c.keysMu.Unlock()
}

func cloneSettings(s *RouterSettings) *RouterSettings {
	if s == nil {
		return nil
	}
	cp := *s
	if s.PinnedRouteID != nil {
		v := *s.PinnedRouteID
		cp.PinnedRouteID = &v
	}
	if s.WebhookEvents != nil {
		evs := make([]string, len(s.WebhookEvents))
		copy(evs, s.WebhookEvents)
		cp.WebhookEvents = evs
	}
	return &cp
}

func (c *dbCache) getSettings() *RouterSettings {
	if c == nil {
		return nil
	}
	c.settingsMu.RLock()
	s := cloneSettings(c.settings)
	c.settingsMu.RUnlock()
	return s
}

func (c *dbCache) setSettings(s *RouterSettings) {
	if c == nil {
		return
	}
	c.settingsMu.Lock()
	c.settings = cloneSettings(s)
	c.settingsMu.Unlock()
}

func (c *dbCache) invalidateSettings() {
	if c == nil {
		return
	}
	c.settingsMu.Lock()
	c.settings = nil
	c.settingsMu.Unlock()
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	cp := *t
	return &cp
}

func cloneRoute(src Route) Route {
	cp := src
	cp.ProviderAPIKey = "" // never carry or cache plaintext API key across clones
	if src.ProviderHeaders != nil {
		hdrs := make(map[string]string, len(src.ProviderHeaders))
		for k, v := range src.ProviderHeaders {
			hdrs[k] = v
		}
		cp.ProviderHeaders = hdrs
	}
	if src.Capabilities != nil {
		caps := make([]string, len(src.Capabilities))
		copy(caps, src.Capabilities)
		cp.Capabilities = caps
	}
	cp.FailedAt = cloneTimePtr(src.FailedAt)
	cp.IgnoredUntil = cloneTimePtr(src.IgnoredUntil)
	cp.CooldownUntil = cloneTimePtr(src.CooldownUntil)
	cp.LastCheckedAt = cloneTimePtr(src.LastCheckedAt)
	cp.LastSuccessAt = cloneTimePtr(src.LastSuccessAt)
	cp.SpeedCheckedAt = cloneTimePtr(src.SpeedCheckedAt)
	return cp
}

func computeRouteTimeFields(rt *Route, alertDismissedAt, alertNotifiedAt *time.Time, alertThresholdSec int, now time.Time) {
	rt.IsIgnored = false
	rt.IgnoreRemainingSec = 0
	if rt.IgnoredUntil != nil && rt.IgnoredUntil.After(now) {
		rt.IsIgnored = true
		rt.IgnoreRemainingSec = int64(rt.IgnoredUntil.Sub(now).Seconds())
		if rt.IgnoreRemainingSec < 1 {
			rt.IgnoreRemainingSec = 1
		}
	}
	rt.IsCoolingDown = false
	rt.CooldownRemainingSec = 0
	if rt.CooldownUntil != nil && rt.CooldownUntil.After(now) {
		rt.IsCoolingDown = true
		rt.CooldownRemainingSec = int64(rt.CooldownUntil.Sub(now).Seconds())
		if rt.CooldownRemainingSec < 1 {
			rt.CooldownRemainingSec = 1
		}
	}
	rt.AlertDismissed = false
	if alertDismissedAt != nil && (rt.FailedAt == nil || !alertDismissedAt.Before(*rt.FailedAt)) {
		rt.AlertDismissed = true
	}
	rt.AlertNotified = false
	if alertNotifiedAt != nil && rt.FailedAt != nil && !alertNotifiedAt.Before(*rt.FailedAt) {
		rt.AlertNotified = true
	}
	rt.DownSeconds = 0
	rt.IsAlerting = false
	if rt.Status == "failed" && rt.FailedAt != nil && rt.Enabled && rt.ProviderEnabled {
		rt.DownSeconds = int64(now.Sub(*rt.FailedAt).Seconds())
		if rt.DownSeconds < 0 {
			rt.DownSeconds = 0
		}
		if !rt.IsIgnored && !rt.AlertDismissed && alertThresholdSec >= 0 && rt.DownSeconds >= int64(alertThresholdSec) {
			rt.IsAlerting = true
		}
	}
}

func (c *dbCache) getRoutes(alertThresholdSec int) ([]Route, bool) {
	if c == nil {
		return nil, false
	}
	c.routesMu.RLock()
	if c.routes == nil {
		c.routesMu.RUnlock()
		return nil, false
	}
	now := time.Now().UTC()
	out := make([]Route, len(c.routes))
	for i := range c.routes {
		rt := cloneRoute(c.routes[i].route)
		computeRouteTimeFields(&rt, c.routes[i].alertDismissedAt, c.routes[i].alertNotifiedAt, alertThresholdSec, now)
		out[i] = rt
	}
	c.routesMu.RUnlock()
	return out, true
}

func (c *dbCache) setRoutes(items []cachedRoute) {
	if c == nil {
		return
	}
	copied := make([]cachedRoute, len(items))
	for i := range items {
		copied[i] = cachedRoute{
			route:            cloneRoute(items[i].route),
			alertDismissedAt: cloneTimePtr(items[i].alertDismissedAt),
			alertNotifiedAt:  cloneTimePtr(items[i].alertNotifiedAt),
		}
	}
	c.routesMu.Lock()
	c.routes = copied
	c.routesMu.Unlock()
}

func (c *dbCache) invalidateRoutes() {
	if c == nil {
		return
	}
	c.routesMu.Lock()
	c.routes = nil
	c.routesMu.Unlock()
}

// updateHealthyRouteInPlace keeps the routes cache warm across steady-state inference
// requests instead of forcing a full SQLite reload on every completion.
func (c *dbCache) updateHealthyRouteInPlace(routeID int64, latencyMs int64, fromHealthCheck bool, now time.Time) bool {
	if c == nil {
		return false
	}
	c.routesMu.Lock()
	defer c.routesMu.Unlock()
	if c.routes == nil {
		return false
	}
	for i := range c.routes {
		rt := &c.routes[i].route
		if rt.ID != routeID {
			continue
		}
		if rt.Status != "healthy" {
			return false
		}
		if rt.TotalRequests > 0 && rt.AvgLatencyMs > 0 {
			rt.AvgLatencyMs = (rt.AvgLatencyMs*4 + latencyMs) / 5
		} else {
			rt.AvgLatencyMs = latencyMs
		}
		if !fromHealthCheck {
			rt.TotalRequests++
		}
		tSuccess := now
		tChecked := now
		rt.LastSuccessAt = &tSuccess
		rt.LastCheckedAt = &tChecked
		rt.CooldownUntil = nil
		rt.IsCoolingDown = false
		rt.CooldownRemainingSec = 0
		rt.LastError = ""
		rt.LastErrorClass = ""
		rt.UpdatedAt = now
		return true
	}
	return false
}

func (c *dbCache) invalidateKeys() {
	if c == nil {
		return
	}
	c.keysMu.Lock()
	c.keysByHash = nil
	c.keysMu.Unlock()
}

func (c *dbCache) lookupAPIKey(keyHash string) (*APIKey, bool) {
	if c == nil {
		return nil, false
	}
	c.keysMu.RLock()
	if c.keysByHash == nil {
		c.keysMu.RUnlock()
		return nil, false
	}
	k, ok := c.keysByHash[keyHash]
	c.keysMu.RUnlock()
	if !ok {
		return nil, true // cache hit (negative): key does not exist or is disabled
	}
	cp := k
	cp.LastUsedAt = cloneTimePtr(k.LastUsedAt)
	cp.BudgetResetAt = cloneTimePtr(k.BudgetResetAt)
	cp.SpentUSD = EffectiveKeySpent(cp, time.Now().UTC())
	return &cp, true
}

func (c *dbCache) setAPIKeys(rows *sql.Rows) error {
	if c == nil {
		return nil
	}
	m := make(map[string]APIKey)
	now := time.Now().UTC()
	for rows.Next() {
		var k APIKey
		var enabled int
		var lastUsed, resetAt sql.NullTime
		if err := rows.Scan(
			&k.ID, &k.UserID, &k.Name, &k.KeyPrefix, &k.KeyHash, &enabled,
			&k.RPMLimit, &k.TPMLimit, &k.BudgetLimitUSD, &k.BudgetPeriod,
			&k.SpentUSD, &resetAt, &k.TotalPromptTokens, &k.TotalCompletionTokens, &k.TotalSpentUSD,
			&lastUsed, &k.RequestCount, &k.CreatedAt,
		); err != nil {
			return err
		}
		k.Enabled = enabled == 1
		k.BudgetPeriod = NormalizeBudgetPeriod(k.BudgetPeriod)
		k.LastUsedAt = parseTimeNull(lastUsed)
		k.BudgetResetAt = parseTimeNull(resetAt)
		k.SpentUSD = EffectiveKeySpent(k, now)
		m[k.KeyHash] = k
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.keysMu.Lock()
	c.keysByHash = m
	c.keysMu.Unlock()
	return nil
}

func (c *dbCache) getSession(tokenHash string) (*User, bool) {
	if c == nil {
		return nil, false
	}
	now := time.Now().UTC()
	c.sessMu.RLock()
	entry, ok := c.sessions[tokenHash]
	c.sessMu.RUnlock()
	if !ok {
		return nil, false
	}
	if !entry.expiresAt.After(now) {
		c.sessMu.Lock()
		delete(c.sessions, tokenHash)
		c.sessMu.Unlock()
		return nil, false
	}
	u := entry.user
	return &u, true
}

func (c *dbCache) setSession(tokenHash string, u User, expiresAt time.Time) {
	if c == nil {
		return
	}
	now := time.Now().UTC()
	c.sessMu.Lock()
	if len(c.sessions) >= 4096 {
		for k, v := range c.sessions {
			if !v.expiresAt.After(now) {
				delete(c.sessions, k)
			}
		}
		if len(c.sessions) >= 4096 {
			c.sessions = make(map[string]cachedSession)
		}
	}
	c.sessions[tokenHash] = cachedSession{user: u, expiresAt: expiresAt}
	c.sessMu.Unlock()
}

func (c *dbCache) deleteSession(tokenHash string) {
	if c == nil {
		return
	}
	c.sessMu.Lock()
	delete(c.sessions, tokenHash)
	c.sessMu.Unlock()
}

func (c *dbCache) purgeExpiredSessions() {
	if c == nil {
		return
	}
	now := time.Now().UTC()
	c.sessMu.Lock()
	for k, v := range c.sessions {
		if !v.expiresAt.After(now) {
			delete(c.sessions, k)
		}
	}
	c.sessMu.Unlock()
}

func cloneProfile(src RoutingProfile) RoutingProfile {
	cp := src
	if src.RouteIDs != nil {
		ids := make([]int64, len(src.RouteIDs))
		copy(ids, src.RouteIDs)
		cp.RouteIDs = ids
	}
	if src.Capabilities != nil {
		caps := make([]string, len(src.Capabilities))
		copy(caps, src.Capabilities)
		cp.Capabilities = caps
	}
	if src.Languages != nil {
		langs := make([]string, len(src.Languages))
		copy(langs, src.Languages)
		cp.Languages = langs
	}
	return cp
}

func (c *dbCache) getProfiles() ([]RoutingProfile, bool) {
	if c == nil {
		return nil, false
	}
	c.profilesMu.RLock()
	if c.profiles == nil {
		c.profilesMu.RUnlock()
		return nil, false
	}
	out := make([]RoutingProfile, len(c.profiles))
	for i := range c.profiles {
		out[i] = cloneProfile(c.profiles[i])
	}
	c.profilesMu.RUnlock()
	return out, true
}

func (c *dbCache) setProfiles(list []RoutingProfile) {
	if c == nil {
		return
	}
	cp := make([]RoutingProfile, len(list))
	for i := range list {
		cp[i] = cloneProfile(list[i])
	}
	c.profilesMu.Lock()
	c.profiles = cp
	c.profilesMu.Unlock()
}

func (c *dbCache) invalidateProfiles() {
	if c == nil {
		return
	}
	c.profilesMu.Lock()
	c.profiles = nil
	c.profilesMu.Unlock()
}

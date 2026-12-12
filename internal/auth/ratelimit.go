package auth

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type RateLimitResult struct {
	Allowed       bool
	Limit         int
	Remaining     int
	RetryAfterSec int
	ResetUnix     int64
}

// SlidingWindowLimiter enforces per-key request limits within a rolling time window.
type SlidingWindowLimiter struct {
	mu      sync.Mutex
	buckets map[string][]time.Time
	nowFn   func() time.Time
}

func NewSlidingWindowLimiter() *SlidingWindowLimiter {
	return &SlidingWindowLimiter{
		buckets: make(map[string][]time.Time),
		nowFn:   time.Now,
	}
}

func (l *SlidingWindowLimiter) Allow(key string, limit int, window time.Duration) RateLimitResult {
	if limit <= 0 {
		limit = 10
	}
	if window <= 0 {
		window = time.Minute
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	cutoff := now.Add(-window)

	events := l.buckets[key]
	kept := events[:0]
	for _, ts := range events {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}

	if len(kept) >= limit {
		oldest := kept[0]
		retryAt := oldest.Add(window)
		retrySec := int(retryAt.Sub(now).Seconds()) + 1
		if retrySec < 1 {
			retrySec = 1
		}
		l.buckets[key] = kept
		return RateLimitResult{
			Allowed:       false,
			Limit:         limit,
			Remaining:     0,
			RetryAfterSec: retrySec,
			ResetUnix:     retryAt.Unix(),
		}
	}

	kept = append(kept, now)
	l.buckets[key] = kept

	// Occasional cleanup of stale keys
	if len(l.buckets) > 1000 {
		for k, v := range l.buckets {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(l.buckets, k)
			}
		}
	}

	resetAt := kept[0].Add(window)
	return RateLimitResult{
		Allowed:   true,
		Limit:     limit,
		Remaining: limit - len(kept),
		ResetUnix: resetAt.Unix(),
	}
}

func WriteRateLimitHeaders(w http.ResponseWriter, res RateLimitResult) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(res.Limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(res.ResetUnix, 10))
	if !res.Allowed && res.RetryAfterSec > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(res.RetryAfterSec))
	}
}

func ClientIP(r *http.Request) string {
	return ClientIPWithTrust(r, true)
}

func ClientIPWithTrust(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			if len(parts) > 0 {
				ip := strings.TrimSpace(parts[0])
				if ip != "" {
					return ip
				}
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

type tokenSample struct {
	ts     time.Time
	tokens int
}

// TokenWindowLimiter enforces rolling token-per-minute (TPM) quotas per key.
type TokenWindowLimiter struct {
	mu      sync.Mutex
	buckets map[string][]tokenSample
	nowFn   func() time.Time
}

func NewTokenWindowLimiter() *TokenWindowLimiter {
	return &TokenWindowLimiter{
		buckets: make(map[string][]tokenSample),
		nowFn:   time.Now,
	}
}

func (l *TokenWindowLimiter) pruneLocked(key string, cutoff time.Time) ([]tokenSample, int) {
	samples := l.buckets[key]
	kept := samples[:0]
	total := 0
	for _, s := range samples {
		if s.ts.After(cutoff) {
			kept = append(kept, s)
			total += s.tokens
		}
	}
	l.buckets[key] = kept
	return kept, total
}

// Check verifies whether adding projectedTokens would remain within the rolling TPM limit.
func (l *TokenWindowLimiter) Check(key string, projectedTokens, limit int, window time.Duration) RateLimitResult {
	if limit <= 0 {
		return RateLimitResult{Allowed: true}
	}
	if window <= 0 {
		window = time.Minute
	}
	if projectedTokens < 0 {
		projectedTokens = 0
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	cutoff := now.Add(-window)
	kept, used := l.pruneLocked(key, cutoff)

	if used >= limit || (projectedTokens > 0 && used+projectedTokens > limit) {
		retrySec := 1
		resetAt := now.Add(window)
		if len(kept) > 0 {
			resetAt = kept[0].ts.Add(window)
			if s := int(resetAt.Sub(now).Seconds()) + 1; s > 1 {
				retrySec = s
			}
		}
		return RateLimitResult{
			Allowed:       false,
			Limit:         limit,
			Remaining:     max(0, limit-used),
			RetryAfterSec: retrySec,
			ResetUnix:     resetAt.Unix(),
		}
	}

	resetAt := now.Add(window)
	if len(kept) > 0 {
		resetAt = kept[0].ts.Add(window)
	}
	return RateLimitResult{
		Allowed:   true,
		Limit:     limit,
		Remaining: max(0, limit-used),
		ResetUnix: resetAt.Unix(),
	}
}

// Record logs consumed tokens into the rolling window after completion.
func (l *TokenWindowLimiter) Record(key string, tokens int) {
	if tokens <= 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.nowFn()
	cutoff := now.Add(-time.Minute)
	kept, _ := l.pruneLocked(key, cutoff)
	kept = append(kept, tokenSample{ts: now, tokens: tokens})
	l.buckets[key] = kept

	if len(l.buckets) > 1000 {
		for k, v := range l.buckets {
			if len(v) == 0 || !v[len(v)-1].ts.After(cutoff) {
				delete(l.buckets, k)
			}
		}
	}
}

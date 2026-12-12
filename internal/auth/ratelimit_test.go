package auth

import (
	"testing"
	"time"
)

func TestSlidingWindowLimiter(t *testing.T) {
	lim := NewSlidingWindowLimiter()
	cur := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	lim.nowFn = func() time.Time { return cur }

	for i := 0; i < 3; i++ {
		res := lim.Allow("1.2.3.4", 3, time.Minute)
		if !res.Allowed {
			t.Fatalf("attempt %d should be allowed", i+1)
		}
		if res.Remaining != 2-i {
			t.Fatalf("expected remaining %d, got %d", 2-i, res.Remaining)
		}
	}

	// 4th attempt should be blocked
	blocked := lim.Allow("1.2.3.4", 3, time.Minute)
	if blocked.Allowed {
		t.Fatalf("4th attempt should be rate limited")
	}
	if blocked.RetryAfterSec <= 0 {
		t.Fatalf("expected positive retry-after, got %d", blocked.RetryAfterSec)
	}

	// Different IP is unaffected
	other := lim.Allow("5.6.7.8", 3, time.Minute)
	if !other.Allowed {
		t.Fatalf("different key should be allowed")
	}

	// Advance past window -> allowed again
	cur = cur.Add(61 * time.Second)
	after := lim.Allow("1.2.3.4", 3, time.Minute)
	if !after.Allowed {
		t.Fatalf("attempt after window expiry should be allowed")
	}
}

func TestTokenWindowLimiter(t *testing.T) {
	lim := NewTokenWindowLimiter()
	cur := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	lim.nowFn = func() time.Time { return cur }

	if res := lim.Check("k1", 400, 1000, time.Minute); !res.Allowed {
		t.Fatalf("expected initial 400 tokens under 1000 limit to be allowed")
	}
	lim.Record("k1", 800)

	if res := lim.Check("k1", 150, 1000, time.Minute); !res.Allowed || res.Remaining != 200 {
		t.Fatalf("expected 800+150 <= 1000 to be allowed with 200 remaining, got %+v", res)
	}
	if res := lim.Check("k1", 250, 1000, time.Minute); res.Allowed {
		t.Fatalf("expected 800+250 > 1000 to be rejected")
	}

	cur = cur.Add(61 * time.Second)
	if res := lim.Check("k1", 500, 1000, time.Minute); !res.Allowed {
		t.Fatalf("expected window expiry to allow tokens again")
	}
}

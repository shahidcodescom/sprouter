package providers

import (
	"net/http"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	h := http.Header{}
	if got := ParseRetryAfter(h); got != 0 {
		t.Fatalf("expected 0 for empty header, got %d", got)
	}

	h.Set("Retry-After", "25")
	if got := ParseRetryAfter(h); got != 25 {
		t.Fatalf("expected 25, got %d", got)
	}

	h.Set("Retry-After", "99999")
	if got := ParseRetryAfter(h); got != 3600 {
		t.Fatalf("expected clamped 3600, got %d", got)
	}

	future := time.Now().UTC().Add(12 * time.Second).Format(http.TimeFormat)
	h.Set("Retry-After", future)
	if got := ParseRetryAfter(h); got < 10 || got > 15 {
		t.Fatalf("expected ~12s from HTTP date, got %d", got)
	}
}

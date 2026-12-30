package ratelimit

import (
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	l := New(2, 2)
	l.now = func() time.Time { return now }

	if !l.Enabled() {
		t.Fatal("limiter should be enabled")
	}
	for i := 0; i < 2; i++ {
		if ok, wait := l.Allow("app-a"); !ok || wait != 0 {
			t.Fatalf("burst request %d rejected (wait %v)", i, wait)
		}
	}
	ok, wait := l.Allow("app-a")
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("over-burst request = (%v, %v), want rejected with a short wait", ok, wait)
	}

	// Another application has its own bucket.
	if ok, _ := l.Allow("app-b"); !ok {
		t.Fatal("app-b should not be affected by app-a")
	}

	// Advancing 500ms at 2 req/s refills exactly one token.
	now = now.Add(500 * time.Millisecond)
	if ok, _ := l.Allow("app-a"); !ok {
		t.Fatal("token should have refilled after 500ms")
	}
	if ok, _ := l.Allow("app-a"); ok {
		t.Fatal("only one token should have refilled")
	}

	// Long idle periods clamp to burst, not unbounded tokens.
	now = now.Add(10 * time.Second)
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("app-a"); !ok {
			t.Fatalf("clamped burst token %d rejected", i)
		}
	}
	if ok, _ := l.Allow("app-a"); ok {
		t.Fatal("burst should be clamped at 2")
	}
}

func TestLimiterDisabled(t *testing.T) {
	for _, l := range []*Limiter{nil, New(0, 0), New(0, 10)} {
		if l.Enabled() {
			t.Fatal("limiter should be disabled")
		}
		for i := 0; i < 100; i++ {
			if ok, wait := l.Allow("any"); !ok || wait != 0 {
				t.Fatal("disabled limiter rejected a request")
			}
		}
	}
}

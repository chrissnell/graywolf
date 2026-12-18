package aprsota

import (
	"testing"
	"time"
)

func TestLimiterSlidingWindows(t *testing.T) {
	l := NewLimiter()
	t0 := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)

	if w := l.Wait("CQ", t0); w != 0 {
		t.Fatalf("initial CQ wait = %v, want 0", w)
	}
	l.Note("CQ", t0)

	// CQ is limited to 1 per 180s.
	if w := l.Wait("CQ", t0.Add(30*time.Second)); w != 150*time.Second {
		t.Fatalf("CQ wait at +30s = %v, want 150s", w)
	}
	if w := l.Wait("CQ", t0.Add(180*time.Second)); w != 0 {
		t.Fatalf("CQ wait at +180s = %v, want 0", w)
	}

	// QSL has no rate limit.
	l.Note("QSL", t0)
	if w := l.Wait("QSL", t0); w != 0 {
		t.Fatalf("QSL wait = %v, want 0", w)
	}
}

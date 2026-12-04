package aprsota

import (
	"math"
	"sort"
	"sync"
	"time"
)

type limitRule struct {
	Count  int
	Window time.Duration
}

var commandLimits = map[string][]limitRule{
	"CQ":      {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"INFO":    {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"CHASERS": {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"STAY":    {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"TIME":    {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"HELP":    {{1, 180 * time.Second}, {3, 900 * time.Second}},
	"CHASE":   {{4, 60 * time.Second}, {8, 600 * time.Second}},
	"HOST":    {{2, 60 * time.Second}, {3, 600 * time.Second}},
	"PLAN":    {{2, 60 * time.Second}, {3, 600 * time.Second}},
	"PING":    {{2, 60 * time.Second}, {5, 600 * time.Second}},
	"BLAST":   {{4, 600 * time.Second}, {8, 3600 * time.Second}},
}

// Limiter tracks per-command rate limits matching the OTA bot's sliding windows.
type Limiter struct {
	mu   sync.Mutex
	sent map[string][]time.Time
}

// NewLimiter constructs an empty Limiter.
func NewLimiter() *Limiter {
	return &Limiter{sent: make(map[string][]time.Time)}
}

// Wait returns how long until cmd can be sent again (0 if ready now).
func (l *Limiter) Wait(cmd string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.waitLocked(cmd, now)
}

func (l *Limiter) waitLocked(cmd string, now time.Time) time.Duration {
	rules, ok := commandLimits[cmd]
	if !ok {
		return 0
	}
	times := l.sent[cmd]
	var out time.Duration
	for _, rule := range rules {
		var recent []time.Time
		for _, t := range times {
			if now.Sub(t) < rule.Window {
				recent = append(recent, t)
			}
		}
		if len(recent) >= rule.Count {
			sort.Slice(recent, func(i, j int) bool { return recent[i].Before(recent[j]) })
			wait := recent[len(recent)-rule.Count].Add(rule.Window).Sub(now)
			if wait > out {
				out = wait
			}
		}
	}
	return out
}

// Note records a sent command at now and prunes expired timestamps.
func (l *Limiter) Note(cmd string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rules, ok := commandLimits[cmd]
	if !ok {
		return
	}
	var longest time.Duration
	for _, r := range rules {
		if r.Window > longest {
			longest = r.Window
		}
	}
	var kept []time.Time
	for _, t := range l.sent[cmd] {
		if now.Sub(t) < longest {
			kept = append(kept, t)
		}
	}
	kept = append(kept, now)
	l.sent[cmd] = kept
}

// Cooldowns returns remaining whole seconds (> 0) for each rate-limited command.
func (l *Limiter) Cooldowns(now time.Time) map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[string]int)
	for cmd := range commandLimits {
		if w := l.waitLocked(cmd, now); w > 0 {
			out[cmd] = int(math.Ceil(w.Seconds()))
		}
	}
	return out
}

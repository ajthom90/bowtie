package api

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginLimiterWindowExpires(t *testing.T) {
	l := newLoginLimiter()
	t0 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		l.fail(t0.Add(time.Duration(i)*time.Second), "k")
	}
	if d := l.blockedFor("k", 3, t0.Add(time.Minute)); d != loginWindow-time.Minute {
		t.Fatalf("blockedFor = %v, want %v", d, loginWindow-time.Minute)
	}
	if d := l.blockedFor("k", 4, t0.Add(time.Minute)); d != 0 {
		t.Fatalf("under max: blockedFor = %v, want 0", d)
	}
	if d := l.blockedFor("k", 3, t0.Add(loginWindow)); d != 0 {
		t.Fatalf("after window: blockedFor = %v, want 0", d)
	}
	// An expired entry starts a fresh window on the next failure.
	l.fail(t0.Add(loginWindow+time.Second), "k")
	if f := l.keys["k"]; f == nil || f.count != 1 {
		t.Fatalf("after expiry: %+v, want count 1", f)
	}
}

func TestLoginLimiterBoundedMemory(t *testing.T) {
	l := newLoginLimiter()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for i := 0; i < loginMaxTracked+50; i++ {
		l.fail(now, fmt.Sprintf("user:%d", i))
	}
	if len(l.keys) != loginMaxTracked {
		t.Fatalf("tracked = %d, want %d", len(l.keys), loginMaxTracked)
	}
	// Once old entries expire, new keys are tracked again.
	l.fail(now.Add(loginWindow), "user:new")
	if l.keys["user:new"] == nil || len(l.keys) != 1 {
		t.Fatalf("after prune: tracked = %d, new key tracked = %v", len(l.keys), l.keys["user:new"] != nil)
	}
}

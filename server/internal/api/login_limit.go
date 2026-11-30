package api

import (
	"strings"
	"sync"
	"time"
)

// Failed-login limits. A client address that fails loginMaxPerClient times
// within loginWindow is refused until the window passes, and so is a
// username that fails loginMaxPerUser times (from any address). Sessions
// already signed in keep working; only new password logins are refused.
const (
	loginWindow       = 15 * time.Minute
	loginMaxPerClient = 20
	loginMaxPerUser   = 10
	// loginMaxTracked bounds memory: past this many tracked keys, new keys
	// are not tracked until old ones expire (the other limit still applies).
	loginMaxTracked = 10000
)

type loginFailures struct {
	count int
	first time.Time
}

type loginLimiter struct {
	mu   sync.Mutex
	keys map[string]*loginFailures
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{keys: map[string]*loginFailures{}}
}

func loginClientKey(ip string) string { return "ip:" + ip }

func loginUserKey(username string) string { return "user:" + strings.ToLower(username) }

// blockedFor reports how long the caller must wait before trying again, or
// 0 when the key may try now.
func (l *loginLimiter) blockedFor(key string, max int, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.keys[key]
	if f == nil {
		return 0
	}
	end := f.first.Add(loginWindow)
	if !now.Before(end) {
		delete(l.keys, key)
		return 0
	}
	if f.count < max {
		return 0
	}
	return end.Sub(now)
}

// fail records a failed attempt against each key.
func (l *loginLimiter) fail(now time.Time, keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range keys {
		f := l.keys[key]
		if f != nil && !now.Before(f.first.Add(loginWindow)) {
			f = nil
		}
		if f == nil {
			if len(l.keys) >= loginMaxTracked {
				l.pruneLocked(now)
				if len(l.keys) >= loginMaxTracked {
					continue
				}
			}
			f = &loginFailures{first: now}
			l.keys[key] = f
		}
		f.count++
	}
}

// reset forgets failures for key (after a successful login).
func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.keys, key)
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	for k, f := range l.keys {
		if !now.Before(f.first.Add(loginWindow)) {
			delete(l.keys, k)
		}
	}
}

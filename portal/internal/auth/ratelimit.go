package auth

import (
	"sync"
	"time"
)

// Limiter blocks a key (IP address, user name) after too many failures
// within a window. A success resets the key.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	m      map[string]*bucket
	now    func() time.Time
	// OnBlock is called (outside the lock) when a key has just been blocked:
	// the "lockout event" the firewall guard counts. Set before first use.
	OnBlock func(key string)
}

type bucket struct {
	fails        []time.Time
	blockedUntil time.Time
	// the failures that led to the block (the last one is the attempt that blocked): Refund
	// restores them when that very attempt turns out to be a success
	blocking []time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, m: map[string]*bucket{}, now: time.Now}
}

// Allow reports whether an attempt is allowed and, if not, how long to wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.m[key]
	if b == nil {
		return true, 0
	}
	now := l.now()
	if now.Before(b.blockedUntil) {
		return false, b.blockedUntil.Sub(now)
	}
	return true, 0
}

// Attempt checks and counts an attempt in one step: the
// attempt is recorded as a failure before the password is checked, so
// parallel requests cannot all pass the check. A success calls Reset.
func (l *Limiter) Attempt(key string) (bool, time.Duration) {
	l.mu.Lock()
	now := l.now()
	if b := l.m[key]; b != nil && now.Before(b.blockedUntil) {
		wait := b.blockedUntil.Sub(now)
		l.mu.Unlock()
		return false, wait
	}
	blocked := l.failLocked(key, now)
	l.mu.Unlock()
	l.notify(key, blocked)
	return true, 0
}

func (l *Limiter) notify(key string, blocked bool) {
	if blocked && l.OnBlock != nil {
		l.OnBlock(key)
	}
}

// Fail records a failed attempt; returns true if the key is now blocked.
func (l *Limiter) Fail(key string) bool {
	l.mu.Lock()
	blocked := l.failLocked(key, l.now())
	l.mu.Unlock()
	l.notify(key, blocked)
	return blocked
}

func (l *Limiter) failLocked(key string, now time.Time) bool {
	if len(l.m) > 10000 { // bound memory under a spray attack
		l.gcLocked(now)
	}
	b := l.m[key]
	if b == nil {
		b = &bucket{}
		l.m[key] = b
	}
	cut := now.Add(-l.window)
	kept := b.fails[:0]
	for _, t := range b.fails {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	b.fails = append(kept, now)
	if len(b.fails) >= l.max {
		b.blockedUntil = now.Add(l.window)
		b.blocking = append(b.blocking[:0], b.fails...)
		b.fails = b.fails[:0]
		return true
	}
	return false
}

// Refund takes back the newest counted attempt of a key: a successful sign-in
// does not count against the key, but it must not wipe the failures of others
// behind the same key either (Reset would let password spraying from an IP
// with one valid account of its own run without limit).
func (l *Limiter) Refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.m[key]
	if b == nil {
		return
	}
	now := l.now()
	if len(b.fails) == 0 && len(b.blocking) > 0 && now.Before(b.blockedUntil) &&
		b.blockedUntil.Equal(b.blocking[len(b.blocking)-1].Add(l.window)) {
		// the attempt that is refunded had just blocked the key: undo the block
		b.fails = append(b.fails[:0], b.blocking[:len(b.blocking)-1]...)
		b.blocking = b.blocking[:0]
		b.blockedUntil = time.Time{}
		return
	}
	if len(b.fails) > 0 {
		b.fails = b.fails[:len(b.fails)-1]
	}
}

// Reset forgets a key after a successful login.
func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	delete(l.m, key)
	l.mu.Unlock()
}

func (l *Limiter) gcLocked(now time.Time) {
	cut := now.Add(-l.window)
	for k, b := range l.m {
		if now.After(b.blockedUntil) && (len(b.fails) == 0 || b.fails[len(b.fails)-1].Before(cut)) {
			delete(l.m, k)
		}
	}
}

// Gate limits concurrent password checks: globally and per key (IP).
// Requests beyond the limit are refused at once instead of queueing, so a
// burst cannot block legitimate logins for minutes.
type Gate struct {
	mu     sync.Mutex
	max    int
	perKey int
	total  int
	keys   map[string]int
}

func NewGate(max, perKey int) *Gate { return &Gate{max: max, perKey: perKey, keys: map[string]int{}} }

// Enter reserves a slot; the returned function frees it. ok=false: busy.
func (g *Gate) Enter(key string) (func(), bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.total >= g.max || g.keys[key] >= g.perKey {
		return nil, false
	}
	g.total++
	g.keys[key]++
	return func() {
		g.mu.Lock()
		g.total--
		if g.keys[key]--; g.keys[key] <= 0 {
			delete(g.keys, key)
		}
		g.mu.Unlock()
	}, true
}

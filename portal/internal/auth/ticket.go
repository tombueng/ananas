package auth

import (
	"crypto/subtle"
	"sync"
	"time"
)

// Ticket bridges the two login steps: the password was right, the second
// factor is still missing. It is short-lived, bound to the client IP and
// allows only a few code attempts.
type Ticket struct {
	User     string
	Groups   []string
	IP       string
	Target   string
	Expires  time.Time
	attempts int
}

const (
	TicketTTL         = 3 * time.Minute
	TicketMaxAttempts = 5
)

// Tickets is an in-memory ticket store.
type Tickets struct {
	mu  sync.Mutex
	m   map[string]*Ticket
	now func() time.Time
}

func NewTickets() *Tickets { return &Tickets{m: map[string]*Ticket{}, now: time.Now} }

// Create issues a ticket.
func (t *Tickets) Create(user string, groups []string, ip, target string) (string, time.Time) {
	now := t.now()
	tok := RandomToken(32)
	tk := &Ticket{User: user, Groups: groups, IP: ip, Target: target, Expires: now.Add(TicketTTL)}
	t.mu.Lock()
	for k, v := range t.m {
		if !now.Before(v.Expires) {
			delete(t.m, k)
		}
	}
	t.m[tok] = tk
	t.mu.Unlock()
	return tok, tk.Expires
}

// Get returns a valid ticket for the same IP (a copy).
func (t *Tickets) Get(token, ip string) (Ticket, bool) {
	if token == "" {
		return Ticket{}, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	tk, ok := t.m[token]
	if !ok {
		return Ticket{}, false
	}
	if !t.now().Before(tk.Expires) || tk.attempts >= TicketMaxAttempts {
		delete(t.m, token)
		return Ticket{}, false
	}
	if subtle.ConstantTimeCompare([]byte(tk.IP), []byte(ip)) != 1 {
		return Ticket{}, false
	}
	return *tk, true
}

// Fail counts a wrong code; the ticket ends after TicketMaxAttempts.
func (t *Tickets) Fail(token string) {
	t.mu.Lock()
	if tk, ok := t.m[token]; ok {
		tk.attempts++
		if tk.attempts >= TicketMaxAttempts {
			delete(t.m, token)
		}
	}
	t.mu.Unlock()
}

// Delete ends a ticket (after a successful second step).
func (t *Tickets) Delete(token string) {
	t.mu.Lock()
	delete(t.m, token)
	t.mu.Unlock()
}

package assistants

import (
	"context"
	"errors"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// MemRouter is a router in memory: the fake of the tests and the demo mode.
// It never touches the network.
type MemRouter struct {
	mu      sync.Mutex
	Now     func() time.Time
	WAN4    string
	WAN6    string
	Down    bool // every call fails (router unreachable)
	entries map[string]*memEntry
	Calls   []string // "add UDP/51820", "delete TCP/5020" … in order
}

type memEntry struct {
	s      Share
	expire int64 // unix, 0 = permanent
}

func (r *MemRouter) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func memKey(proto string, port int) string { return proto + "/" + strconv.Itoa(port) }

// Put places a forward directly (setup of a test or of the demo); lease in seconds.
func (r *MemRouter) Put(s Share, lease int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.put(s, lease)
}

func (r *MemRouter) put(s Share, lease int) {
	if r.entries == nil {
		r.entries = map[string]*memEntry{}
	}
	e := &memEntry{s: s}
	if lease > 0 {
		e.expire = r.now().Unix() + int64(lease)
	}
	r.entries[memKey(s.Protocol, s.External)] = e
}

var errDown = errors.New("router does not answer")

func (r *MemRouter) Shares(context.Context) ([]Share, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Down {
		return nil, errDown
	}
	out := []Share{}
	for k, e := range r.entries {
		if e.expire != 0 && e.expire <= r.now().Unix() {
			delete(r.entries, k)
			continue
		}
		s := e.s
		s.RemainingTime = 0
		if e.expire != 0 {
			s.RemainingTime = int(e.expire - r.now().Unix())
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].External < out[j].External || (out[i].External == out[j].External && out[i].Protocol < out[j].Protocol)
	})
	return out, nil
}

func (r *MemRouter) ExternalIP(context.Context) (string, error) {
	if r.Down {
		return "", errDown
	}
	return r.WAN4, nil
}

func (r *MemRouter) ExternalIPv6(context.Context) (string, error) {
	if r.Down {
		return "", errDown
	}
	return r.WAN6, nil
}

func (r *MemRouter) AddMapping(_ context.Context, s Share, lease int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Down {
		return errDown
	}
	r.Calls = append(r.Calls, "add "+memKey(s.Protocol, s.External))
	s.Active = true
	r.put(s, lease)
	return nil
}

func (r *MemRouter) DeleteMapping(_ context.Context, protocol string, external int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Down {
		return errDown
	}
	r.Calls = append(r.Calls, "delete "+memKey(protocol, external))
	delete(r.entries, memKey(protocol, external))
	return nil
}

// Writes returns the recorded changing calls (copy).
func (r *MemRouter) Writes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.Calls...)
}

// FakeResolver answers DNS lookups from a table; nothing goes to the network.
type FakeResolver map[string][]string

func (f FakeResolver) LookupIP(_ context.Context, _, host string) ([]net.IP, error) {
	l, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []net.IP
	for _, s := range l {
		out = append(out, net.ParseIP(s))
	}
	return out, nil
}

package gateway

import (
	"context"
	"net"
	"sort"
	"strconv"
	"sync"
	"time"
)

// Suggestion is a possible web interface of a VM.
type Suggestion struct {
	Target string `json:"target"` // ip:port
	Scheme string `json:"scheme"`
	Open   bool   `json:"open"` // the port answered when asked
}

// VMTarget is a libvirt VM with the addresses found and the proposals.
type VMTarget struct {
	Name        string       `json:"name"`
	ID          string       `json:"id"` // vm-<name>, the service ID
	State       string       `json:"state"`
	Addresses   []string     `json:"addresses"`
	Suggestions []Suggestion `json:"suggestions"`
	InGateway   bool         `json:"in_gateway"` // a service with this ID exists
}

type webPort struct {
	Port   int
	Scheme string
}

// WebPorts are tried (in this order) on a VM address; the first open one is
// the proposal.
var WebPorts = []webPort{{8123, "http"}, {80, "http"}, {443, "https"}, {8080, "http"}, {8443, "https"}, {3000, "http"}, {8096, "http"}, {9090, "https"}}

// SuggestTargets proposes the web interfaces of one VM: every address with
// the usual web ports. probe asks whether addr:port answers (nil = nothing is
// asked, all proposals are listed unconfirmed). Open ones come first.
func SuggestTargets(ctx context.Context, addrs []string, probe func(ctx context.Context, hostport string) bool) []Suggestion {
	var out []Suggestion
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, a := range addrs {
		for _, w := range WebPorts {
			hp := net.JoinHostPort(a, strconv.Itoa(w.Port))
			wg.Add(1)
			go func() {
				defer wg.Done()
				open := probe != nil && probe(ctx, hp)
				if probe == nil || open {
					mu.Lock()
					out = append(out, Suggestion{Target: hp, Scheme: w.Scheme, Open: open})
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	order := func(s Suggestion) int {
		for i, w := range WebPorts {
			if _, p, _ := net.SplitHostPort(s.Target); p == strconv.Itoa(w.Port) {
				return i
			}
		}
		return len(WebPorts)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Open != out[j].Open {
			return out[i].Open
		}
		if oi, oj := order(out[i]), order(out[j]); oi != oj {
			return oi < oj
		}
		return out[i].Target < out[j].Target
	})
	return out
}

// DialProbe is the real probe: a TCP connect with a short timeout.
func DialProbe(ctx context.Context, hostport string) bool {
	d := net.Dialer{Timeout: 700 * time.Millisecond}
	c, err := d.DialContext(ctx, "tcp", hostport)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

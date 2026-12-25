package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/fsx"
)

// PageState is the content of <pages_dir>/<id>/state.json: what the error
// pages of the service say about it.
type PageState struct {
	State   string    `json:"state"`
	Since   time.Time `json:"since"`   // when the state last changed
	Checked time.Time `json:"checked"` // last probe
}

// ProbeTarget dials the target of a service: running (accepts), port_closed
// (refused) or starting (timeout or any other failure: the machine is not
// answering yet).
func ProbeTarget(ctx context.Context, target string, timeout time.Duration) string {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", target)
	if err == nil {
		c.Close()
		return StateRunning
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return StatePortClosed
	}
	return StateStarting
}

// Observe decides the page state: the target port first; when it is not open
// the backing object (container, VM) refines it – "stopped" when it is not
// running, "starting" when it runs but does not listen yet.
func (m *Manager) Observe(ctx context.Context, d Service) string {
	probe := m.Probe
	if probe == nil {
		probe = func(ctx context.Context, t string) string { return ProbeTarget(ctx, t, 2*time.Second) }
	}
	s := probe(ctx, d.Target)
	if s == StateRunning || m.Backing == nil {
		return s
	}
	switch m.Backing(ctx, d) {
	case "stopped":
		return StateStopped
	case "running":
		return StateStarting
	}
	return s
}

func (m *Manager) stateFile(id string) string {
	return filepath.Join(m.Env.ErrorDir, id, "state.json")
}

// ReadState reads state.json of a service (zero value when there is none).
func (m *Manager) ReadState(id string) PageState {
	var ps PageState
	if b, err := os.ReadFile(m.stateFile(id)); err == nil {
		_ = json.Unmarshal(b, &ps)
	}
	return ps
}

// WriteState stores the state; Since only moves when the state changes. The
// file is only rewritten when something changed apart from the check time
// being older than a minute (keeps the disk quiet).
func (m *Manager) WriteState(id, state string) (PageState, error) {
	if !ValidID(id) {
		return PageState{}, errors.New("invalid id")
	}
	old := m.ReadState(id)
	now := m.now().UTC().Truncate(time.Second)
	ps := PageState{State: state, Since: old.Since, Checked: now}
	if old.State != state || old.Since.IsZero() {
		ps.Since = now
	}
	if old.State == state && now.Sub(old.Checked) < time.Minute {
		return old, nil
	}
	b, _ := json.Marshal(ps)
	if cur, err := os.ReadFile(m.stateFile(id)); err == nil && bytes.Equal(cur, b) {
		return ps, nil
	}
	if err := os.MkdirAll(filepath.Dir(m.stateFile(id)), 0o755); err != nil {
		return ps, err
	}
	return ps, fsx.WriteFileAtomic(m.stateFile(id), append(b, '\n'), 0o644)
}

// RefreshStates probes every enabled service that has a gateway file and
// writes its state file. Returns id -> state. Safe to run often (timer,
// "nasportal gateway states", the gateway page).
func (m *Manager) RefreshStates(ctx context.Context) (map[string]string, error) {
	st, err := m.Store.Load()
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		firstErr error
		sem      = make(chan struct{}, 4) // a few dials at a time: each may wait for its timeout
	)
	for id, d := range st.Services {
		if !d.Enabled {
			continue
		}
		if _, err := os.Lstat(filepath.Join(m.SitesEnabled, FileName(id))); err != nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(id string, d Service) {
			defer wg.Done()
			defer func() { <-sem }()
			s := m.Observe(ctx, d)
			_, err := m.WriteState(id, s)
			mu.Lock()
			defer mu.Unlock()
			if err != nil && firstErr == nil {
				firstErr = err
			}
			if err == nil {
				out[id] = s
			}
		}(id, d)
	}
	wg.Wait()
	if firstErr != nil {
		return out, firstErr
	}
	return out, nil
}

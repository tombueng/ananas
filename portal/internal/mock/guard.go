package mock

import (
	"context"
	"errors"
	"strings"
	"sync"

	"nasportal/internal/guard"
	"nasportal/internal/priv"
)

// Firewall guard demo: the real guard.Manager with state in memory and a
// runner that only pretends to be nft. Nothing is executed or written.
type guardFake struct {
	mu     sync.Mutex
	fs     *guard.MemFS
	loaded bool
}

func (g *guardFake) run(_ context.Context, name string, args ...string) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if name == "nft" && len(args) > 0 {
		switch {
		case args[0] == "list":
			if !g.loaded {
				return "", errors.New("no such table")
			}
		case args[0] == "-f" && len(args) == 2:
			b, _ := g.fs.Read(strings.TrimPrefix(args[1], "/mem/"))
			g.loaded = strings.Contains(string(b), "chain input")
		}
	}
	return "", nil
}

func (s *Source) guardMgr() *guard.Manager {
	s.guardOnce.Do(func() {
		fs := &guard.MemFS{}
		f := &guardFake{fs: fs}
		never, _ := guard.NeverList(s.cfg.Guard.NeverBan, s.cfg.Networks.LAN, s.cfg.Networks.Tunnel, []string{"192.168.1.52"})
		m := &guard.Manager{Cfg: s.cfg.Guard, Never: never, FS: fs, Run: f.run} // no Self: no fall-back timer in the demo
		ctx := context.Background()
		if _, err := m.Apply(ctx, 90, "admin"); err == nil {
			_, _ = m.Confirm(ctx, "admin")
			for i := 0; i < 3; i++ {
				_, _ = m.Report(ctx, "login", "203.0.113.44", "login lockout")
			}
			_, _ = m.Ban(ctx, "198.51.100.23", 600, "port scan seen in the router log", "admin")
			for i := 0; i < 3; i++ {
				_, _ = m.Report(ctx, "login", "2001:db8:77:1::5", "login lockout")
			}
			_, _ = m.Report(ctx, "login", "192.168.1.31", "login lockout") // protected: ignored
		}
		s.guardData = m
	})
	return s.guardData
}

func (s *Source) GuardStatus(ctx context.Context) (guard.Status, error) {
	return s.guardMgr().Status(ctx)
}
func (s *Source) GuardSettings(ctx context.Context, v guard.Settings) (guard.Status, error) {
	return s.guardMgr().SetSettings(ctx, v, "admin")
}
func (s *Source) GuardAction(ctx context.Context, action string) (guard.Status, error) {
	m := s.guardMgr()
	switch action {
	case "apply":
		return m.Apply(ctx, 90, "admin")
	case "confirm":
		return m.Confirm(ctx, "admin")
	case "revert":
		return m.Revert(ctx, "admin")
	case "off":
		return m.Off(ctx, "admin")
	}
	return guard.Status{}, errors.New("unknown action")
}
func (s *Source) GuardBan(ctx context.Context, addr string, minutes int, reason string) (guard.Status, error) {
	return s.guardMgr().Ban(ctx, addr, minutes, reason, "admin")
}
func (s *Source) GuardUnban(ctx context.Context, addr string) (guard.Status, error) {
	return s.guardMgr().Unban(ctx, addr, "admin")
}
func (s *Source) GuardReport(ctx context.Context, source, addr, reason string) error {
	_, err := s.guardMgr().Report(ctx, source, addr, reason)
	return err
}

var _ priv.GuardBackend = (*Source)(nil)

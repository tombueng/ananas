package mock

// Demo of the SFTP access: the real internal/sftp service runs against a small directory tree in a temporary folder
// (the shares of the demo NAS), with a fake systemctl, sshd, journal and file-rights check. Plans, limits, the typed
// confirmation, the undo and the checks behave like the helper's; nothing outside that folder is touched.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/sftp"
)

var _ priv.SFTPBackend = (*Source)(nil)

type mockSFTP struct {
	once   sync.Once
	svc    *sftp.Service
	err    error
	mu     sync.Mutex
	active bool
	enable bool
}

func (m *mockSFTP) run(_ context.Context, _ string, name string, args ...string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case name == "systemctl" && len(args) > 0:
		switch args[0] {
		case "show":
			st, uf := "inactive", "disabled"
			if m.active {
				st = "active"
			}
			if m.enable {
				uf = "enabled"
			}
			return "ActiveState=" + st + "\nUnitFileState=" + uf + "\nLoadState=loaded", nil
		case "enable":
			m.active, m.enable = true, true
		case "restart":
			m.active = true
		case "disable":
			m.active, m.enable = false, false
		}
	case name == "ssh-keygen":
		path := args[len(args)-1]
		_ = os.WriteFile(path, []byte("demo"), 0o600)
		_ = os.WriteFile(path+".pub", []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEhvc3RLZXlPZkRlbW9OQVNmb3JUaGVQb3J0YWwAAAA ananas-sftp\n"), 0o644)
	case name == "journalctl":
		if !m.active {
			return "", nil
		}
		t := func(ago time.Duration) string { return time.Now().Add(-ago).Format("2006-01-02T15:04:05-0700") }
		return strings.Join([]string{
			t(26*time.Hour) + " nas sshd-session[2101]: Accepted publickey for anna from 84.130.22.9 port 51022 ssh2: ED25519 SHA256:qWd3dHlGZm9yRGVtb09ubHk",
			t(5*time.Hour) + " nas sshd-session[2230]: Invalid user admin from 185.220.101.4 port 40022",
			t(5*time.Hour) + " nas sshd-session[2231]: Invalid user oracle from 185.220.101.4 port 40030",
			t(3*time.Hour) + " nas sshd-session[2290]: Failed publickey for anna from 91.45.12.77 port 44120 ssh2: RSA SHA256:b3RoZXJLZXk",
			t(2*time.Hour) + " nas sshd-session[2301]: Accepted publickey for anna from 84.130.22.9 port 51410 ssh2: ED25519 SHA256:qWd3dHlGZm9yRGVtb09ubHk",
			t(40*time.Minute) + " nas sshd-session[2402]: User ben from 203.0.113.5 not allowed because not listed in AllowUsers",
		}, "\n"), nil
	case name == "ss":
		if m.active {
			return "ESTAB 0 0 192.168.1.52:2023 84.130.22.9:51410", nil
		}
	}
	return "", nil
}

func (s *Source) sftpDemo() (*sftp.Service, error) {
	m := &s.sftpMock
	m.once.Do(func() {
		root, err := os.MkdirTemp("", "nasportal-sftp-demo-")
		if err != nil {
			m.err = err
			return
		}
		for _, d := range []string{"volume1/Fotos/2024", "volume1/Fotos/Urlaub", "volume1/Dokumente/Rechnungen", "volume1/Scans/Eingang", "volume1/Musik",
			"volume1/_vm", "volume1/docker", "volume1/homes/anna", "volume1/homes/ben", "volume1/homes/alice", "srv"} {
			_ = os.MkdirAll(filepath.Join(root, d), 0o755)
		}
		state := filepath.Join(root, "state")
		_ = os.MkdirAll(state, 0o755)
		m.svc = &sftp.Service{Root: root, StateDir: state, Run: m.run, Port: s.cfg.SFTP.Port, Passwords: s.cfg.SFTP.Passwords, Volume: "/volume1", Owner: os.Getuid(),
			Shares: func() ([]sftp.ShareDef, error) {
				return []sftp.ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}, {Name: "Dokumente", Path: "/volume1/Dokumente", ForceUser: "paperless"},
					{Name: "Scans", Path: "/volume1/Scans"}, {Name: "Musik", Path: "/volume1/Musik", ReadOnly: true},
					{Name: "VMs", Path: "/volume1/_vm"}, {Name: "docker", Path: "/volume1/docker"}}, nil
			},
			Users: func() ([]sftp.UserDef, error) {
				return []sftp.UserDef{{Name: "anna", UID: 1001, GID: 100, Groups: []string{"users"}}, {Name: "ben", UID: 1002, GID: 100, Groups: []string{"users"}},
					{Name: "kunde-meier", UID: 1003, GID: 100, Groups: []string{"users"}}, {Name: "admin", UID: 1026, GID: 100, Groups: []string{"users", "sudo", "administrators"}}}, nil
			},
			Exposure: func(int) sftp.Exposure { return sftp.Exposure{State: "not_forwarded"} }}
	})
	return m.svc, m.err
}

func (s *Source) sftpOn() error {
	if !s.cfg.SFTP.Enabled {
		return model.Errorf(model.KindUnavailable, "the SFTP access is switched off ([sftp] enabled)")
	}
	return nil
}

func (s *Source) SFTPStatus(ctx context.Context) (sftp.Status, error) {
	if s.sftpOn() != nil {
		return sftp.Status{Enabled: false, Port: s.cfg.SFTP.Port, Accounts: []sftp.AccountView{}, Shares: []sftp.ShareInfo{}, Users: []string{},
			Findings: []sftp.Finding{}, Recent: []sftp.LogEntry{}, Connections: -1, Exposure: sftp.Exposure{State: "unknown"}}, nil
	}
	svc, err := s.sftpDemo()
	if err != nil {
		return sftp.Status{}, err
	}
	return svc.Status(ctx), nil
}

func (s *Source) SFTPPlan(ctx context.Context, req sftp.Request) (sftp.Plan, error) {
	if err := s.sftpOn(); err != nil {
		return sftp.Plan{}, err
	}
	svc, err := s.sftpDemo()
	if err != nil {
		return sftp.Plan{}, err
	}
	return svc.Plan(ctx, req), nil
}

func (s *Source) SFTPTest(ctx context.Context, name string) (sftp.Plan, error) {
	return s.SFTPPlan(ctx, sftp.Request{Action: sftp.ActTest, Name: name})
}

func (s *Source) SFTPLog(ctx context.Context) ([]sftp.LogEntry, error) {
	if err := s.sftpOn(); err != nil {
		return nil, err
	}
	svc, err := s.sftpDemo()
	if err != nil {
		return nil, err
	}
	return svc.Log(ctx)
}

func (s *Source) sftpJob(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	if err := s.sftpOn(); err != nil {
		return model.JobRef{}, err
	}
	svc, err := s.sftpDemo()
	if err != nil {
		return model.JobRef{}, err
	}
	p, run, err := svc.Prepare(ctx, req, confirm, actorOf(ctx))
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "sftp", p.Title, "sftp", run, "")
}

func (s *Source) SFTPApply(ctx context.Context, req sftp.Request, confirm string) (model.JobRef, error) {
	return s.sftpJob(ctx, req, confirm)
}

func (s *Source) SFTPAccountSave(ctx context.Context, in sftp.AccountInput, confirm string) (model.JobRef, error) {
	return s.sftpJob(ctx, sftp.Request{Action: sftp.ActSave, Account: &in}, confirm)
}

func (s *Source) SFTPAccountDelete(ctx context.Context, name, confirm string) (model.JobRef, error) {
	return s.sftpJob(ctx, sftp.Request{Action: sftp.ActDelete, Name: name}, confirm)
}

func (s *Source) SFTPRevert(ctx context.Context, confirm string) (model.JobRef, error) {
	if err := s.sftpOn(); err != nil {
		return model.JobRef{}, err
	}
	svc, err := s.sftpDemo()
	if err != nil {
		return model.JobRef{}, err
	}
	title, run, err := svc.PrepareRevert(confirm)
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "sftp", "undo: "+title, "sftp", run, "")
}

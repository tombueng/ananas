// Package backup reports the state of backups. It covers incoming
// backups: another site writes a Kopia repository into a folder
// here via SFTP with its own account. The root helper measures the folder
// (size like `du -s`, newest change), counts the account's SSH keys and
// finds its last successful login in the journal.
package backup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Usage is the result of one walk.
type Usage struct {
	Size   int64 // allocated bytes (st_blocks × 512), hard links once – like du -s
	Files  int64
	Newest int64 // newest mtime of any entry
}

// Walk measures a folder without following symbolic links.
func Walk(root string) (Usage, error) {
	var u Usage
	seen := map[[2]uint64]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // unreadable entries are skipped, like du with a warning
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if mt := info.ModTime().Unix(); mt > u.Newest {
			u.Newest = mt
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok {
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			k := [2]uint64{uint64(st.Dev), st.Ino}
			if seen[k] {
				return nil
			}
			seen[k] = true
		}
		u.Size += st.Blocks * 512
		if d.Type().IsRegular() {
			u.Files++
		}
		return nil
	})
	return u, err
}

// CountKeys counts the keys in an authorized_keys-style file.
func CountKeys(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			n++
		}
	}
	return n, nil
}

var acceptedRe = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port \d+`)

// ParseLogins finds the newest "Accepted … for <account> from <ip>" in
// journalctl -o json output (any order).
func ParseLogins(data []byte, account string) *model.BackupLogin {
	var best *model.BackupLogin
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		var e struct {
			Message any    `json:"MESSAGE"` // string, or a byte array for binary messages
			RT      string `json:"__REALTIME_TIMESTAMP"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		msg, ok := e.Message.(string)
		if !ok {
			continue
		}
		m := acceptedRe.FindStringSubmatch(msg)
		if m == nil || m[2] != account {
			continue
		}
		us, _ := strconv.ParseInt(e.RT, 10, 64)
		if best == nil || us/1e6 > best.Time {
			best = &model.BackupLogin{Time: us / 1e6, IP: m[3], Method: m[1]}
		}
	}
	return best
}

// LastLogin asks the journal for the account's newest successful SSH login
// within 90 days. sshd from OpenSSH ≥ 9.8 logs as sshd-session.
func LastLogin(ctx context.Context, account string) (*model.BackupLogin, error) {
	base := []string{"SYSLOG_IDENTIFIER=sshd", "SYSLOG_IDENTIFIER=sshd-session", "-o", "json", "--no-pager", "--since=-90d", "-r"}
	pattern := `^Accepted \S+ for ` + regexp.QuoteMeta(account) + ` from `
	out, stderr, err := sysexec.Stdout(ctx, "journalctl", append(append([]string{}, base...), "-n", "1", "--grep", pattern)...)
	if err != nil && strings.Contains(stderr, "pattern") { // journalctl without PCRE2
		out, stderr, err = sysexec.Stdout(ctx, "journalctl", append(append([]string{}, base...), "-n", "20000")...)
	}
	if err != nil {
		// --grep exits 1 when nothing matches
		if strings.TrimSpace(stderr) == "" || strings.Contains(stderr, "No entries") {
			return nil, nil
		}
		return nil, errors.New(strings.TrimSpace(stderr))
	}
	return ParseLogins([]byte(out), account), nil
}

// ---------------- prober with cache ----------------

type measurement struct {
	usage   Usage
	at      time.Time
	err     string
	running bool
	done    chan struct{}
}

type loginCache struct {
	login *model.BackupLogin
	err   string
	at    time.Time
}

// Prober keeps measurements between calls (the helper runs permanently).
type Prober struct {
	KeysDir  string
	TTL      time.Duration // folder measurement, default 1 h
	LoginTTL time.Duration // journal query, default 5 min
	Wait     time.Duration // how long a call waits for a fresh measurement, default 2 s
	Walk     func(string) (Usage, error)
	Login    func(ctx context.Context, account string) (*model.BackupLogin, error)
	Now      func() time.Time

	mu     sync.Mutex
	meas   map[string]*measurement
	logins map[string]*loginCache
}

func (p *Prober) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func dur(v, def time.Duration) time.Duration {
	if v == 0 {
		return def
	}
	return v
}

// measure returns the cached measurement and starts a new one in the
// background when it is older than TTL.
func (p *Prober) measure(path string) measurement {
	p.mu.Lock()
	if p.meas == nil {
		p.meas = map[string]*measurement{}
	}
	m := p.meas[path]
	if m == nil {
		m = &measurement{}
		p.meas[path] = m
	}
	if !m.running && (m.at.IsZero() || p.now().Sub(m.at) > dur(p.TTL, time.Hour)) {
		m.running, m.done = true, make(chan struct{})
		walk := p.Walk
		if walk == nil {
			walk = Walk
		}
		go func(done chan struct{}) {
			u, err := walk(path)
			p.mu.Lock()
			m.usage, m.at, m.running, m.err = u, p.now(), false, ""
			if err != nil {
				m.err = err.Error()
			}
			p.mu.Unlock()
			close(done)
		}(m.done)
	}
	done, running := m.done, m.running
	p.mu.Unlock()
	if running {
		select {
		case <-done:
		case <-time.After(dur(p.Wait, 2*time.Second)):
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return *m
}

func (p *Prober) lastLogin(ctx context.Context, account string) (*model.BackupLogin, string) {
	p.mu.Lock()
	if p.logins == nil {
		p.logins = map[string]*loginCache{}
	}
	c := p.logins[account]
	if c != nil && p.now().Sub(c.at) < dur(p.LoginTTL, 5*time.Minute) {
		p.mu.Unlock()
		return c.login, c.err
	}
	p.mu.Unlock()
	f := p.Login
	if f == nil {
		f = LastLogin
	}
	l, err := f(ctx, account)
	c = &loginCache{login: l, at: p.now()}
	if err != nil {
		c.err = err.Error()
	}
	p.mu.Lock()
	p.logins[account] = c
	p.mu.Unlock()
	return c.login, c.err
}

// Receive reports one incoming backup (without the snapshots, which the
// web process adds from its own snapshot list).
func (p *Prober) Receive(ctx context.Context, e config.Incoming) model.BackupReceive {
	r := model.BackupReceive{Name: e.Name, Path: e.Path, Account: e.Account,
		KeysFile: filepath.Join(p.KeysDir, e.Account+".keys"), Errors: []string{}}
	if st, err := os.Stat(e.Path); err == nil && st.IsDir() {
		r.Present = true
		m := p.measure(e.Path)
		r.Measuring = m.running
		if !m.at.IsZero() {
			size := m.usage.Size
			r.Size, r.Files, r.LastChange, r.MeasuredAt = &size, m.usage.Files, m.usage.Newest, m.at.Unix()
		}
		if m.err != "" {
			r.Errors = append(r.Errors, "measure: "+m.err)
		}
	} else {
		r.Errors = append(r.Errors, "folder missing: "+e.Path)
	}
	if p.KeysDir != "" {
		n, err := CountKeys(r.KeysFile)
		r.Keys = n
		if err != nil {
			r.Errors = append(r.Errors, "keys: "+err.Error())
		}
	}
	login, lerr := p.lastLogin(ctx, e.Account)
	r.LastLogin = login
	if lerr != "" {
		r.Errors = append(r.Errors, "journal: "+lerr)
	}
	return r
}

// SendNote is the placeholder for the reverse direction.
func SendNote() model.BackupSend {
	return model.BackupSend{Configured: false, Note: "Gegenrichtung noch nicht eingerichtet",
		NoteEN: "Reverse direction not set up yet", Targets: []string{}}
}

// AddSnapshots fills in the protecting btrbk snapshots of each incoming
// backup from the snapshot list.
func AddSnapshots(rs []model.BackupReceive, cfg []config.Incoming, snaps model.Snapshots) {
	for i := range rs {
		share := ""
		for _, e := range cfg {
			if e.Name == rs[i].Name {
				share = e.ProtectingShare()
			}
		}
		if share == "" {
			continue
		}
		bs := &model.BackupSnapshots{Share: share}
		switch {
		case !snaps.Available:
			bs.Error = snaps.Error
			if bs.Error == "" {
				bs.Error = "snapshots not available"
			}
		default:
			found := false
			for _, g := range snaps.Groups {
				if g.Name == share {
					bs.Count, bs.Newest, bs.Stale, found = g.Count, g.Newest, g.Stale, true
				}
			}
			if !found {
				bs.Error = "no btrbk snapshots of " + share
			}
		}
		rs[i].Snapshots = bs
	}
}

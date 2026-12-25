package mock

// Demo of the cloud sync: the real internal/cloudsync service runs against a temporary directory
// tree with a fake rclone, systemctl and systemd-run (a started unit runs the real runner in this
// process). Nothing outside that folder is touched and no connection is made.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"nasportal/internal/cloudsync"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.CloudSyncBackend = (*Source)(nil)

type mockCloudSync struct {
	once    sync.Once
	svc     *cloudsync.Service
	err     error
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

const demoConf = `[b2-backup]
type = b2
account = 0012345abcdef0000000001
key = K001demoApplicationKeyDoNotUse1234567

[nextcloud]
type = webdav
url = https://cloud.example.org/remote.php/dav/files/alice
vendor = nextcloud
user = alice
pass = demoObscuredPassword0123456789abcdef

[broken-s3]
type = s3
provider = Wasabi
endpoint = https://s3.eu-central-1.wasabisys.com
access_key_id = AKIADEMODEMODEMODEMO
secret_access_key = demoSecretAccessKeyDoNotUse0123456789abcd
`

func (m *mockCloudSync) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	switch {
	case name == cloudsync.RcloneBin && len(args) > 0:
		switch args[0] {
		case "obscure":
			h := sha256.Sum256([]byte(stdin))
			return base64.RawURLEncoding.EncodeToString(h[:]), nil
		case "version":
			return "rclone v1.60.1\n- os/version: debian 13 (64 bit)\n- go/version: go1.19.8", nil
		case "lsd":
			if strings.HasPrefix(args[1], "broken-s3:") {
				return "", fmt.Errorf("rclone: 2026/12/03 14:02:11 Failed to create file system for \"broken-s3:\": SignatureDoesNotMatch: The request signature we calculated does not match the signature you provided. Check your key and signing method. status code: 403")
			}
			return "          -1 2026-11-02 08:15:22        -1 Fotos\n          -1 2026-10-17 19:03:01        -1 Dokumente\n          -1 2026-12-01 03:00:12        -1 Archiv 2024\n", nil
		}
	case name == "systemctl" && len(args) > 0:
		switch args[0] {
		case "start":
			if job, ok := strings.CutSuffix(strings.TrimPrefix(args[len(args)-1], cloudsync.UnitPrefix+"@"), ".service"); ok {
				m.launch(job, "run")
			}
		case "stop":
			m.mu.Lock()
			for _, u := range args[1:] {
				for job, cancel := range m.running {
					if strings.Contains(u, job) {
						cancel()
					}
				}
			}
			m.mu.Unlock()
		}
	case name == "systemd-run":
		for i, a := range args {
			if a == "dry" && i+1 < len(args) {
				m.launch(args[i+1], "dry")
			}
		}
	}
	return "", nil
}

func (m *mockCloudSync) launch(job, mode string) {
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	if m.running == nil {
		m.running = map[string]context.CancelFunc{}
	}
	m.running[job] = cancel
	m.mu.Unlock()
	go func() {
		_ = m.svc.Execute(ctx, job, mode, io.Discard)
		m.mu.Lock()
		delete(m.running, job)
		m.mu.Unlock()
		cancel()
	}()
}

// stream is the fake rclone of a run.
func (m *mockCloudSync) stream(ctx context.Context, w io.Writer, name string, args ...string) (int, error) {
	if len(args) == 0 {
		return 2, nil
	}
	now := func() string { return time.Now().Format("2006-01-02T15:04:05.000000-07:00") }
	line := func(level, obj, msg string) {
		b, _ := json.Marshal(map[string]string{"level": level, "msg": msg, "object": obj, "time": now()})
		fmt.Fprintf(w, "%s\n", b)
	}
	sleep := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	if args[0] == "size" {
		fmt.Fprintln(w, `{"count":1840,"bytes":6204301122,"sizeless":0}`)
		return 0, nil
	}
	dry := false
	for _, a := range args {
		dry = dry || a == "--dry-run"
	}
	mirror := args[0] == "sync"
	files := []string{"2024/IMG_0412.jpg", "2024/IMG_0413.jpg", "2024/IMG_0414.jpg", "Urlaub/Strand-01.jpg", "Urlaub/Strand-02.jpg", "Urlaub/Strand-03.jpg",
		"Rechnungen/2026-11-Strom.pdf", "Rechnungen/2026-12-Internet.pdf", "Scans/Eingang/scan0071.pdf", "Musik/Album/01 Intro.flac"}
	if dry {
		for i, f := range files {
			if !sleep(120 * time.Millisecond) {
				return 143, nil
			}
			size := fmt.Sprintf("%.3fMi", 1.2+float64(i)*0.9)
			if i%3 == 2 {
				line("debug", f, "Sizes differ (src 4411022 vs dst 4390211)")
			} else {
				line("debug", f, "Need to transfer - File not found at Destination")
			}
			line("notice", f, "Skipped copy as --dry-run is set (size "+size+")")
		}
		if mirror {
			for i := 0; i < 12; i++ {
				line("notice", fmt.Sprintf("Alt/Entwurf-%02d.docx", i), "Skipped delete as --dry-run is set (size 84.500Ki)")
			}
		}
		return 0, nil
	}
	total := int64(len(files)) * 3 << 20
	for i, f := range files {
		if !sleep(700 * time.Millisecond) {
			line("notice", "", "Signal received: terminated")
			return 143, nil
		}
		line("info", f, "Copied (new)")
		done := int64(i+1) * 3 << 20
		b, _ := json.Marshal(map[string]any{"level": "info", "msg": "\nTransferred: ...", "time": now(), "stats": map[string]any{
			"bytes": done, "totalBytes": total, "transfers": i + 1, "checks": 40 + i, "deletes": 0, "errors": 0, "speed": 3.1e6, "elapsedTime": float64(i + 1)}})
		fmt.Fprintf(w, "%s\n", b)
	}
	return 0, nil
}

func (s *Source) cloudDemo() (*cloudsync.Service, error) {
	m := &s.csMock
	m.once.Do(func() {
		root, err := os.MkdirTemp("", "nasportal-cloudsync-demo-")
		if err != nil {
			m.err = err
			return
		}
		for _, d := range []string{"volume1/Fotos/2024", "volume1/Fotos/Urlaub", "volume1/Dokumente/Rechnungen", "volume1/Scans/Eingang", "volume1/Musik",
			"volume1/_vm", "volume1/docker", "etc/ananas", "etc/systemd/system", "usr/bin", "state"} {
			_ = os.MkdirAll(filepath.Join(root, d), 0o755)
		}
		_ = os.WriteFile(filepath.Join(root, "usr/bin/rclone"), []byte("#!/bin/sh\n"), 0o755)
		_ = os.WriteFile(filepath.Join(root, "etc/ananas/rclone.conf"), []byte(demoConf), 0o600)
		m.svc = &cloudsync.Service{Root: root, StateDir: filepath.Join(root, "state"), Run: m.run, Volume: "/volume1", RAMMB: func() int { return 10240 },
			Stream: m.stream,
			Shares: func() ([]cloudsync.ShareDef, error) {
				return []cloudsync.ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}, {Name: "Dokumente", Path: "/volume1/Dokumente"},
					{Name: "Scans", Path: "/volume1/Scans"}, {Name: "Musik", Path: "/volume1/Musik"},
					{Name: "VMs", Path: "/volume1/_vm"}, {Name: "docker", Path: "/volume1/docker"}}, nil
			}}
		// two demo jobs; the first one already ran once
		ctx := context.Background()
		seed := func(j cloudsync.JobInput) {
			req := cloudsync.Request{Action: cloudsync.ActJobSave, Job: &j}
			if p, run, err := m.svc.Prepare(ctx, req, m.svc.Plan(ctx, req).Title, "demo"); err == nil && p.OK {
				_ = run(ctx, func(string) {})
			}
		}
		seed(cloudsync.JobInput{Name: "fotos-nach-b2", Create: true, Comment: "Photo archive to Backblaze", Direction: cloudsync.DirUpload, Share: "Fotos",
			Remote: "b2-backup", RemotePath: "mein-bucket/fotos", Schedule: cloudsync.Schedule{Kind: "daily", Time: "02:30"}, Exclude: []string{"*.tmp"}})
		seed(cloudsync.JobInput{Name: "dokumente-spiegel", Create: true, Direction: cloudsync.DirMirror, Share: "Dokumente",
			Remote: "nextcloud", RemotePath: "NAS/Dokumente", Schedule: cloudsync.Schedule{Kind: "weekly", Day: "sun", Time: "04:00"}})
		_ = m.svc.Execute(ctx, "fotos-nach-b2", "run", io.Discard)
		m.svc.WriteStatusFile()
	})
	return m.svc, m.err
}

func (s *Source) cloudOn() error {
	if !s.cfg.CloudSync.Enabled {
		return model.Errorf(model.KindUnavailable, "cloud sync is switched off ([cloudsync] enabled)")
	}
	return nil
}

func (s *Source) CloudSyncStatus(ctx context.Context) (cloudsync.Status, error) {
	if s.cloudOn() != nil {
		return cloudsync.Status{Remotes: []cloudsync.RemoteView{}, Jobs: []cloudsync.JobView{}, Shares: []cloudsync.ShareInfo{}, Types: []cloudsync.TypeSpec{}}, nil
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return cloudsync.Status{}, err
	}
	return svc.Status(ctx), nil
}

func (s *Source) CloudSyncPlan(ctx context.Context, req cloudsync.Request) (cloudsync.Plan, error) {
	if err := s.cloudOn(); err != nil {
		return cloudsync.Plan{}, err
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return cloudsync.Plan{}, err
	}
	return svc.Plan(ctx, req), nil
}

func (s *Source) CloudSyncApply(ctx context.Context, req cloudsync.Request, confirm string) (model.JobRef, error) {
	if err := s.cloudOn(); err != nil {
		return model.JobRef{}, err
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return model.JobRef{}, err
	}
	a, _ := priv.ActorFrom(ctx)
	p, run, err := svc.Prepare(ctx, req, confirm, a.User)
	if err != nil {
		return model.JobRef{}, err
	}
	return s.start(ctx, "cloudsync", p.Title, "cloudsync", run, "")
}

func (s *Source) CloudSyncTest(ctx context.Context, name string) (cloudsync.TestResult, error) {
	if err := s.cloudOn(); err != nil {
		return cloudsync.TestResult{}, err
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return cloudsync.TestResult{}, err
	}
	return svc.Test(ctx, name)
}

func (s *Source) CloudSyncDryResult(ctx context.Context, name string) (cloudsync.DryRun, error) {
	if err := s.cloudOn(); err != nil {
		return cloudsync.DryRun{}, err
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return cloudsync.DryRun{}, err
	}
	return svc.DryResult(name)
}

func (s *Source) CloudSyncLog(ctx context.Context, name, run string) (cloudsync.LogView, error) {
	if err := s.cloudOn(); err != nil {
		return cloudsync.LogView{}, err
	}
	svc, err := s.cloudDemo()
	if err != nil {
		return cloudsync.LogView{}, err
	}
	return svc.Log(name, run)
}

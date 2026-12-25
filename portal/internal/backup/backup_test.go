package backup

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/model"
)

func TestWalkAndKeys(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "kopia")
	os.MkdirAll(filepath.Join(repo, "p0"), 0o755)
	os.WriteFile(filepath.Join(repo, "p0", "pack1"), make([]byte, 100000), 0o644)
	os.WriteFile(filepath.Join(repo, "kopia.repository"), []byte("{}"), 0o644)
	os.Link(filepath.Join(repo, "p0", "pack1"), filepath.Join(repo, "hardlink"))
	os.Symlink("/etc", filepath.Join(repo, "etc-link"))
	old := time.Now().Add(-48 * time.Hour)
	os.Chtimes(filepath.Join(repo, "kopia.repository"), old, old)
	u, err := Walk(repo)
	if err != nil {
		t.Fatal(err)
	}
	if u.Files != 2 || u.Size < 100000 || u.Size > 200000 || time.Since(time.Unix(u.Newest, 0)) > time.Minute {
		t.Fatalf("usage %+v", u)
	}
	if _, err := Walk(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing folder")
	}
	keys := filepath.Join(root, "nas2-backup.keys")
	os.WriteFile(keys, []byte("# Remote\nssh-ed25519 AAAA… kopia@nas2\n\nrestrict,command=\"internal-sftp\" ssh-ed25519 BBBB… alt\n"), 0o600)
	if n, err := CountKeys(keys); err != nil || n != 2 {
		t.Fatalf("keys %d %v", n, err)
	}
}

func TestParseLogins(t *testing.T) {
	data := `{"MESSAGE":"Accepted publickey for nas2-backup from 87.123.45.6 port 51022 ssh2: ED25519 SHA256:abc","__REALTIME_TIMESTAMP":"1795800000000000"}
{"MESSAGE":"Accepted publickey for alice from 192.168.1.20 port 40000 ssh2","__REALTIME_TIMESTAMP":"1795850000000000"}
{"MESSAGE":"Failed password for nas2-backup from 1.2.3.4 port 1 ssh2","__REALTIME_TIMESTAMP":"1795860000000000"}
{"MESSAGE":"Accepted publickey for nas2-backup from 2003:e1::5 port 51023 ssh2: ED25519","__REALTIME_TIMESTAMP":"1795840000000000"}
{"MESSAGE":[65,66],"__REALTIME_TIMESTAMP":"1795870000000000"}`
	l := ParseLogins([]byte(data), "nas2-backup")
	if l == nil || l.Time != 1795840000 || l.IP != "2003:e1::5" || l.Method != "publickey" {
		t.Fatalf("login %+v", l)
	}
	if ParseLogins([]byte(data), "nobody") != nil {
		t.Fatal("found a login of an unknown account")
	}
}

func TestProberCacheAndSnapshots(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "Backup-Remote", "kopia-nas2")
	os.MkdirAll(repo, 0o755)
	var walks int32
	now := time.Unix(1795842000, 0)
	release := make(chan struct{})
	p := &Prober{KeysDir: root, Wait: 50 * time.Millisecond, Now: func() time.Time { return now },
		Walk: func(string) (Usage, error) {
			atomic.AddInt32(&walks, 1)
			<-release
			return Usage{Size: 4096, Files: 3, Newest: 1795841000}, nil
		},
		Login: func(context.Context, string) (*model.BackupLogin, error) {
			return &model.BackupLogin{Time: 1795841500, IP: "87.123.45.6", Method: "publickey"}, nil
		}}
	e := config.Incoming{Name: "Remote", Path: repo, Account: "nas2-backup", Share: "Backup-Remote"}
	r := p.Receive(context.Background(), e)
	if !r.Present || !r.Measuring || r.Size != nil || r.LastLogin == nil || len(r.Errors) != 1 { // keys file missing
		t.Fatalf("first: %+v", r)
	}
	close(release)
	time.Sleep(50 * time.Millisecond)
	r = p.Receive(context.Background(), e)
	if r.Measuring || r.Size == nil || *r.Size != 4096 || r.LastChange != 1795841000 || r.MeasuredAt != now.Unix() {
		t.Fatalf("second: %+v", r)
	}
	now = now.Add(30 * time.Minute)
	p.Receive(context.Background(), e)
	now = now.Add(31 * time.Minute)
	p.Receive(context.Background(), e)
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(&walks); n != 2 {
		t.Fatalf("walks %d (cache 1 h)", n)
	}
	rs := []model.BackupReceive{r}
	AddSnapshots(rs, []config.Incoming{e}, model.Snapshots{Available: true, Groups: []model.SnapshotGroup{
		{Name: "Backup-Remote", Count: 40, Newest: 1795840000}}})
	if s := rs[0].Snapshots; s == nil || s.Share != "Backup-Remote" || s.Count != 40 || s.Error != "" {
		t.Fatalf("snapshots %+v", rs[0].Snapshots)
	}
	missing := p.Receive(context.Background(), config.Incoming{Name: "X", Path: filepath.Join(root, "nope"), Account: "x"})
	if missing.Present || len(missing.Errors) == 0 {
		t.Fatalf("missing folder: %+v", missing)
	}
}

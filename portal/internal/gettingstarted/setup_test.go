package gettingstarted

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

func certFile(t *testing.T, notAfter time.Time) string {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "home.example.org"},
		NotBefore: notAfter.Add(-90 * 24 * time.Hour), NotAfter: notAfter}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	p := filepath.Join(t.TempDir(), "fullchain.pem")
	os.WriteFile(p, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
	return p
}

func TestCertificate(t *testing.T) {
	now := time.Now()
	ctx := context.Background()
	old := LetsEncryptDir
	LetsEncryptDir = t.TempDir()
	defer func() { LetsEncryptDir = old }()
	timer := func(state string) sysexec.Cmd {
		return func(_ context.Context, _ string, name string, args ...string) (string, error) {
			if name != "systemctl" || args[0] != "is-enabled" || args[1] != "certbot.timer" {
				t.Fatalf("call %s %v", name, args)
			}
			if state != "enabled" {
				return state, os.ErrInvalid
			}
			return state, nil
		}
	}
	// a file outside certbot: the plain rule (more than 7 days)
	if c := Certificate(ctx, timer("enabled"), certFile(t, now.Add(30*24*time.Hour)), 7, now); !c.Done || !strings.Contains(c.Hint, "noch 29 Tage") && !strings.Contains(c.Hint, "noch 30 Tage") {
		t.Fatalf("valid: %+v", c)
	}
	if c := Certificate(ctx, timer("enabled"), certFile(t, now.Add(3*24*time.Hour)), 7, now); c.Done || c.Unknown {
		t.Fatalf("expiring: %+v", c)
	}
	if c := Certificate(ctx, nil, certFile(t, now.Add(-time.Hour)), 7, now); c.Done || !strings.Contains(c.Hint, "abgelaufen") {
		t.Fatalf("expired: %+v", c)
	}
	if c := Certificate(ctx, nil, filepath.Join(t.TempDir(), "none.pem"), 7, now); c.Done || c.Unknown {
		t.Fatalf("missing: %+v", c)
	}
	// no path, nothing below live/: open, not unknown
	if c := Certificate(ctx, nil, "", 7, now); c.Done || c.Unknown || !strings.Contains(c.Hint, "Kein Let's-Encrypt") {
		t.Fatalf("none found: %+v", c)
	}
	// certbot certificate, found without a path; 3 days left
	live := filepath.Join(LetsEncryptDir, "live", "disk.example.org")
	os.MkdirAll(live, 0o755)
	b, _ := os.ReadFile(certFile(t, now.Add(3*24*time.Hour)))
	os.WriteFile(filepath.Join(live, "fullchain.pem"), b, 0o644)
	if c := Certificate(ctx, timer("disabled"), "", 7, now); c.Done || !strings.Contains(c.Hint, "keine automatische Erneuerung") {
		t.Fatalf("no renewal conf: %+v", c)
	}
	os.MkdirAll(filepath.Join(LetsEncryptDir, "renewal"), 0o755)
	os.WriteFile(filepath.Join(LetsEncryptDir, "renewal", "disk.example.org.conf"), []byte("x"), 0o644)
	if _, err := os.Stat("/etc/cron.d/certbot"); err != nil {
		if c := Certificate(ctx, timer("disabled"), "", 7, now); c.Done {
			t.Fatalf("timer off: %+v", c)
		}
	}
	// renewed automatically: no warning while valid
	if c := Certificate(ctx, timer("enabled"), "", 7, now); !c.Done || !strings.Contains(c.Hint, "automatisch erneuert (certbot.timer)") || !strings.Contains(c.Hint, "home.example.org") {
		t.Fatalf("auto renew: %+v", c)
	}
	// but an expired one is still a problem
	b, _ = os.ReadFile(certFile(t, now.Add(-time.Hour)))
	os.WriteFile(filepath.Join(live, "fullchain.pem"), b, 0o644)
	if c := Certificate(ctx, timer("enabled"), "", 7, now); c.Done || !strings.Contains(c.Hint, "abgelaufen") {
		t.Fatalf("auto renew expired: %+v", c)
	}
}

func TestArcane(t *testing.T) {
	ctx := context.Background()
	env := func(out string, err error) sysexec.Cmd {
		return func(_ context.Context, _ string, name string, args ...string) (string, error) {
			if name != "docker" || args[0] != "inspect" || args[len(args)-1] != "arcane" {
				t.Fatalf("call %s %v", name, args)
			}
			return out, err
		}
	}
	cases := []struct {
		out          string
		err          error
		done, unk, a bool
	}{
		{`["ARCANE_AUTH_LOCAL_ENABLED=false","ARCANE_OIDC_ENABLED=true","ARCANE_OIDC_CLIENT_SECRET=geheim"]`, nil, true, false, false},
		{`["ARCANE_AUTH_LOCAL_ENABLED=true","ARCANE_OIDC_ENABLED=true"]`, nil, false, false, false},
		{`["ARCANE_AUTH_LOCAL_ENABLED=false"]`, nil, false, false, false},
		{`["PATH=/bin"]`, nil, false, true, false},
		{"Error: No such object: arcane", os.ErrNotExist, false, false, true},
		{"permission denied", os.ErrPermission, false, true, false},
		{"kaputt", nil, false, true, false},
	}
	for i, k := range cases {
		c := Arcane(ctx, env(k.out, k.err), "arcane")
		if c.Done != k.done || c.Unknown != k.unk || c.Absent != k.a || strings.Contains(c.Hint, "geheim") {
			t.Fatalf("case %d: %+v", i, c)
		}
	}
	if c := Arcane(ctx, nil, ""); !c.Absent {
		t.Fatalf("off: %+v", c)
	}
	// absent points are left out of the list
	s := Build(map[string]model.SetupCheck{"arcane": {Absent: true}, "dockge": {Absent: true}}, nil, nil, nil, nil, "nas")
	for _, it := range s.Items {
		if it.ID == "arcane" || it.ID == "dockge" {
			t.Fatalf("absent point shown: %+v", it)
		}
	}
	if s.Total != len(Defs)-2 {
		t.Fatalf("total %d", s.Total)
	}
}

func TestNewestFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if c := NewestFile(context.Background(), dir, 8, now); c.Done || c.Unknown {
		t.Fatalf("empty: %+v", c)
	}
	os.MkdirAll(filepath.Join(dir, "backups"), 0o755)
	f := filepath.Join(dir, "backups", "Automatic_backup_2026.11.20.tar")
	os.WriteFile(f, []byte("x"), 0o644)
	old := now.Add(-10 * 24 * time.Hour)
	os.Chtimes(f, old, old)
	if c := NewestFile(context.Background(), dir, 8, now); c.Done {
		t.Fatalf("old: %+v", c)
	}
	os.WriteFile(filepath.Join(dir, "backups", "Automatic_backup_2026.11.27.tar"), []byte("x"), 0o644)
	if c := NewestFile(context.Background(), dir, 8, now); !c.Done || !strings.Contains(c.Hint, "2026.11.27") {
		t.Fatalf("fresh: %+v", c)
	}
	if c := NewestFile(context.Background(), filepath.Join(dir, "nope"), 8, now); c.Done || c.Unknown {
		t.Fatalf("missing: %+v", c)
	}
}

func TestDockgeContainerWay(t *testing.T) {
	db := filepath.Join(t.TempDir(), "d", "data", "dockge.db")
	os.MkdirAll(filepath.Dir(db), 0o755)
	os.WriteFile(db, []byte("x"), 0o644)
	run := func(ctx context.Context, dir, name string, args ...string) (string, error) {
		return "Error: No such object: dockge", os.ErrInvalid
	}
	if c := Dockge(context.Background(), run, db); !c.Absent || !strings.Contains(c.Hint, "läuft nicht mehr") {
		t.Errorf("%+v", c)
	}
}

func TestDockge(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "dockge.db")
	run := func(out string, err error) func(context.Context, string, string, ...string) (string, error) {
		return func(_ context.Context, _ string, name string, args ...string) (string, error) {
			if name == "docker" { // the Dockge container exists
				return "running\n", nil
			}
			if name != "sqlite3" || args[0] != "-readonly" || args[1] != db || !strings.Contains(args[2], `FROM "user"`) {
				t.Fatalf("call %s %v", name, args)
			}
			return out, err
		}
	}
	if c := Dockge(context.Background(), run("", nil), db); !c.Absent || c.Unknown {
		t.Fatalf("missing db: %+v", c)
	}
	os.WriteFile(db, []byte("SQLite format 3\x00"), 0o644)
	if _, err := os.Stat("/usr/bin/sqlite3"); err != nil {
		if c := Dockge(context.Background(), run("1\n", nil), db); !c.Unknown || !strings.Contains(c.Hint, "sqlite3") {
			t.Fatalf("without sqlite3: %+v", c)
		}
		return
	}
	if c := Dockge(context.Background(), run("1\n", nil), db); !c.Done {
		t.Fatalf("one user: %+v", c)
	}
	if c := Dockge(context.Background(), run("0\n", nil), db); c.Done || c.Unknown {
		t.Fatalf("no user: %+v", c)
	}
	if c := Dockge(context.Background(), run("Error: no such table: user", os.ErrInvalid), db); !c.Unknown {
		t.Fatalf("error: %+v", c)
	}
}

func TestImmichAndTimeout(t *testing.T) {
	onboarded := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(4 * time.Second)
		}
		if onboarded {
			w.Write([]byte(`{"loginPageMessage":"","isInitialized":true,"isOnboarded":true}`))
		} else {
			w.Write([]byte(`{"isInitialized":false,"isOnboarded":false}`))
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	if c := Immich(ctx, http.DefaultClient, srv.URL+"/api/server/config"); c.Done || c.Unknown {
		t.Fatalf("not onboarded: %+v", c)
	}
	onboarded = true
	if c := Immich(ctx, http.DefaultClient, srv.URL+"/api/server/config"); !c.Done {
		t.Fatalf("onboarded: %+v", c)
	}
	if c := Immich(ctx, http.DefaultClient, "http://127.0.0.1:1/api/server/config"); !c.Unknown {
		t.Fatalf("unreachable: %+v", c)
	}
	start := time.Now()
	c := WithTimeout(ctx, func(ctx context.Context) model.SetupCheck { return Immich(ctx, http.DefaultClient, srv.URL+"/slow") })
	if !c.Unknown || time.Since(start) > 3500*time.Millisecond {
		t.Fatalf("timeout: %+v after %v", c, time.Since(start))
	}
}

func TestBuildAndHidden(t *testing.T) {
	res := map[string]model.SetupCheck{"totp": {Done: true}, "notifications": {Hint: "Kein Kanal eingeschaltet"}, "dockge": {Unknown: true}}
	h := &Hidden{Path: filepath.Join(t.TempDir(), "einrichtung.json")}
	if err := h.Set("admin", "notifications", true); err != nil {
		t.Fatal(err)
	}
	s := Build(res, nil, h.For("admin"), map[string]string{"snapshots": "/snapshots?x=1"}, []string{"immich"}, "nas1")
	if s.Total != 8 || s.Done != 1 || s.Hidden != 1 {
		t.Fatalf("counts %+v", s)
	}
	for _, it := range s.Items {
		switch it.ID {
		case "dockge":
			if !it.External || it.Link != "http://nas1:5002/" || !it.Unknown {
				t.Errorf("dockge %+v", it)
			}
		case "notifications":
			if !it.Hidden || it.Link != "/notifications" || it.External {
				t.Errorf("meldungen %+v", it)
			}
		case "snapshots":
			if it.Link != "/snapshots?x=1" {
				t.Errorf("link override %+v", it)
			}
		case "immich":
			t.Error("switched-off point shown")
		}
	}
	// persisted per user
	h2 := &Hidden{Path: h.Path}
	if !h2.For("admin")["notifications"] || h2.For("alice")["notifications"] {
		t.Fatal("hidden not persisted per user")
	}
	h2.Set("admin", "notifications", false)
	if (&Hidden{Path: h.Path}).For("admin")["notifications"] {
		t.Fatal("not shown again")
	}
}

// Parallel hide/show and reads must not race (run with -race).
func TestN7HiddenConcurrent(t *testing.T) {
	h := &Hidden{Path: filepath.Join(t.TempDir(), "einrichtung.json")}
	done := make(chan struct{})
	for i := 0; i < 8; i++ {
		go func(i int) {
			for j := 0; j < 50; j++ {
				_ = h.Set("alice", "totp", j%2 == 0)
			}
			done <- struct{}{}
		}(i)
		go func() {
			for j := 0; j < 50; j++ {
				_ = h.For("alice")
			}
			done <- struct{}{}
		}()
	}
	for i := 0; i < 16; i++ {
		<-done
	}
	if _, err := os.Stat(h.Path); err != nil {
		t.Fatal(err)
	}
}

package priv

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/files"
	"nasportal/internal/model"
	"nasportal/internal/samba"
)

// The test binary doubles as `nasportal file`.
func TestMain(m *testing.M) {
	if os.Getenv("NASPORTAL_DATEI_KIND") == "1" {
		os.Exit(files.KindMain())
	}
	os.Exit(m.Run())
}

func fileHelper(t *testing.T) (Client, Client, *audit.Log, string) {
	t.Helper()
	dir := t.TempDir()
	share := filepath.Join(dir, "share")
	os.MkdirAll(filepath.Join(share, "Ordner"), 0o755)
	os.WriteFile(filepath.Join(share, "a.txt"), []byte("Hallo"), 0o644)
	conf := filepath.Join(dir, "smb.conf")
	os.WriteFile(conf, []byte("[global]\n[share]\npath = "+share+"\nvfs objects = recycle\nrecycle:repository = #recycle\n"+
		"[home]\npath = "+dir+"/home-%U\n"), 0o644)
	cfg := config.Defaults()
	cfg.Samba.Conf = conf
	d := NewDirect(cfg)
	d.files = auth.MapFiles{
		"passwd": []byte("root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1::/:/usr/sbin/nologin\ntester:x:1500:100::/home/tester:/bin/bash\n"),
		"group":  []byte("users:x:100:\nadministrators:x:1101:tester\n"),
	}
	exe, _ := os.Executable()
	altP, altK, altM := fileProgram, fileAccount, fileMounts
	fileMounts = func() ([]byte, error) { return nil, os.ErrNotExist } // the test machine's mounts are none of our business
	fileProgram = func() (files.Program, error) {
		return files.Program{Path: exe, Env: []string{"NASPORTAL_DATEI_KIND=1"}}, nil
	}
	fileAccount = func(files.Account) *files.Account { return nil } // no root here: keep our identity
	t.Cleanup(func() { fileProgram, fileAccount, fileMounts = altP, altK, altM })

	log := &audit.Log{}
	sock := filepath.Join(dir, "h.sock")
	ln, _, err := Listen(sock, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Backend: d, AllowGID: os.Getgid(), Audit: log}
	go srv.Serve(ln)
	t.Cleanup(func() { ln.Close() })
	return Client{Socket: sock}, NewLocal(d, log), log, share
}

func as(user string) context.Context {
	return WithActor(context.Background(), model.Actor{User: user, IP: "192.0.2.1"})
}

func TestFileOverHelper(t *testing.T) {
	c, local, log, share := fileHelper(t)
	for name, cl := range map[string]Client{"socket": c, "local": local} {
		t.Run(name, func(t *testing.T) {
			// listing through the passed descriptor
			conn, err := cl.FileOpen(as("tester"), files.Job{Op: files.OpList, Share: "share"})
			if err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(conn)
			k, err := files.ReadHeader(br)
			if err != nil || !k.OK {
				t.Fatalf("%+v %v", k, err)
			}
			b, err := io.ReadAll(files.NewFrameReader(br))
			conn.Close()
			if err != nil || !strings.Contains(string(b), `"name":"a.txt"`) || !strings.Contains(string(b), `"recycle_bin":"#recycle"`) {
				t.Fatalf("%s %v", b, err)
			}
			// shares: [home] with %U is the user's own folder
			os.MkdirAll(filepath.Join(filepath.Dir(share), "home-tester"), 0o755)
			conn, err = cl.FileOpen(as("tester"), files.Job{Op: files.OpShares})
			if err != nil {
				t.Fatal(err)
			}
			br = bufio.NewReader(conn)
			files.ReadHeader(br)
			b, _ = io.ReadAll(files.NewFrameReader(br))
			conn.Close()
			var fl []map[string]any
			json.Unmarshal(b, &fl)
			if len(fl) != 2 || fl[0]["name"] != "home" || fl[1]["recycle_bin"] != true {
				t.Fatalf("shares %s", b)
			}
		})
	}

	// identity: never root, system accounts or unknown users
	for _, u := range []string{"root", "daemon", "mallory", ""} {
		if _, err := c.FileOpen(as(u), files.Job{Op: files.OpList, Share: "share"}); model.KindOf(err) != model.KindDenied {
			t.Errorf("user %q: %v", u, err)
		}
	}
	// validation in the helper and unknown shares
	if _, err := c.FileOpen(as("tester"), files.Job{Op: files.OpList, Share: "share", Path: "../.."}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("..: %v", err)
	}
	if _, err := c.FileOpen(as("tester"), files.Job{Op: files.OpList, Share: "etc"}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("unknown share: %v", err)
	}

	// a change is audited once the child has ended
	conn, err := c.FileOpen(as("tester"), files.Job{Op: files.OpDelete, Share: "share", Paths: []string{"a.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(conn)
	k, _ := files.ReadHeader(br)
	io.ReadAll(files.NewFrameReader(br))
	conn.Close()
	if !k.OK {
		t.Fatalf("%+v", k)
	}
	if _, err := os.Stat(filepath.Join(share, "#recycle", "a.txt")); err != nil {
		t.Fatal("not in the recycle bin")
	}
	var e []model.AuditEntry
	for i := 0; i < 500; i++ {
		if e, _ = log.Tail(10); len(e) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(e) != 1 || e[0].Action != "file.delete" || e[0].User != "tester" || e[0].Result != "ok" || e[0].Params["paths"] != "a.txt" {
		t.Fatalf("audit %+v", e)
	}
}

func TestFilePlacesOnlyForAdmins(t *testing.T) {
	alt := fileMounts
	defer func() { fileMounts = alt }()
	fileMounts = func() ([]byte, error) {
		return []byte("41 24 0:45 / /srv/daten rw - btrfs /dev/mapper/daten rw\n"), nil
	}
	w := files.RootsOff(samba.Conf{}, files.Account{Name: "x"})
	if len(w) != 0 {
		t.Fatalf("keine Freigaben erwartet: %v", w)
	}
	mi, _ := fileMounts()
	if o := files.PlacesOff(mi, nil, func(string) bool { return false }); o["daten"].Path != "/srv/daten" || !o["daten"].LocalOnly {
		t.Errorf("%+v", o)
	}
}

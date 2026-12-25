package audit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func TestWriteAndTail(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log", "audit.log")
	l := &Log{Path: p}
	a := model.Actor{User: "alice", IP: "192.168.1.30"}
	if err := l.Write(a, "user.password", map[string]any{"name": "svetlana", "password": "Geheim-12345"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	l.Write(a, "share.remove", map[string]any{"name": "web"}, errors.New("boom"), "")
	b, _ := os.ReadFile(p)
	if strings.Contains(string(b), "Geheim") {
		t.Fatal("password written to audit log")
	}
	es, err := l.Tail(10)
	if err != nil || len(es) != 2 {
		t.Fatalf("%v %v", es, err)
	}
	if es[0].Params["password"] != "***" || es[0].User != "alice" || es[1].Result != "error" || es[1].Error != "boom" {
		t.Fatalf("entries: %+v", es)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
	mem := &Log{}
	mem.Write(a, "x", nil, nil, "")
	if es, _ := mem.Tail(5); len(es) != 1 {
		t.Fatal("memory log")
	}
}

func TestCleanShortensAndMasksLists(t *testing.T) {
	long := strings.Repeat("x", 200)
	got := Clean(map[string]any{
		"cron": []any{
			map[string]any{"command": "mysqldump -u root --password=hunter2 db > /data/x.sql", "schedule": "0 3 * * *", "env": "A=b"},
			map[string]any{"command": "curl https://user:pw123@example.org/x -H 'Authorization: Bearer abcdef123456789'"},
			map[string]any{"command": long},
		},
		"paths": []string{"TOKEN=abc123 run", long},
	})
	b, _ := json.Marshal(got)
	s := string(b)
	for _, bad := range []string{"hunter2", "pw123", "abcdef123456789", "abc123", long} {
		if strings.Contains(s, bad) {
			t.Errorf("%q survived in %s", bad[:min(len(bad), 12)], s)
		}
	}
	if !strings.Contains(s, "mysqldump") || !strings.Contains(s, "0 3 * * *") {
		t.Errorf("useful text lost: %s", s)
	}
	if strings.Contains(s, "A=b") {
		t.Errorf("env must stay masked inside lists: %s", s)
	}
}

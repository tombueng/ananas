package docker

import (
	"context"
	"encoding/binary"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestDemuxAndSplit(t *testing.T) {
	b := append(frame(1, "2026-11-28T10:00:00Z hello\n"), frame(2, "2026-11-28T10:00:01Z \x1b[31merror\x1b[0m\n")...)
	lines := SplitLines(Demux(b), 10)
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "hello") || !strings.HasSuffix(lines[1], " error") {
		t.Fatalf("lines: %q", lines)
	}
	if got := SplitLines(Demux([]byte("raw tty output\nline2\n")), 1); len(got) != 1 || got[0] != "line2" {
		t.Fatalf("raw: %q", got)
	}
}

func TestValidID(t *testing.T) {
	for _, id := range []string{"paperless-webserver-1", "3f2a9c1b2d4e", "immich_server"} {
		if !ValidID(id) {
			t.Errorf("%q rejected", id)
		}
	}
	for _, id := range []string{"", "../images", "a/b", "x?all=1", "-rm"} {
		if ValidID(id) {
			t.Errorf("%q accepted", id)
		}
	}
}

// fake engine on a unix socket
func TestClientAgainstFakeEngine(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "docker.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var lastAction string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"Id":"0123456789abcdef","Names":["/paperless-webserver-1"],"Image":"paperless-ngx","State":"running",
		"Status":"Up 2 hours (healthy)","Labels":{"com.docker.compose.project":"paperless"},
		"Ports":[{"IP":"0.0.0.0","PrivatePort":8000,"PublicPort":8777,"Type":"tcp"},{"IP":"::","PrivatePort":8000,"PublicPort":8777,"Type":"tcp"}]}]`))
	})
	mux.HandleFunc("POST /containers/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("id") == "missing" {
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"No such container: missing"}`))
			return
		}
		lastAction = r.PathValue("action") + "?" + r.URL.RawQuery
		w.WriteHeader(204)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	c := New(sock)
	list, err := c.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "paperless-webserver-1" || list[0].ID != "0123456789ab" ||
		list[0].Health != "healthy" || len(list[0].Ports) != 1 || list[0].Project != "paperless" {
		t.Fatalf("list: %+v", list)
	}
	if err := c.Action(context.Background(), "paperless-webserver-1", "restart"); err != nil || lastAction != "restart?t=20" {
		t.Fatalf("action: %v %q", err, lastAction)
	}
	if err := c.Action(context.Background(), "missing", "stop"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("missing: %v", err)
	}
	if err := c.Action(context.Background(), "x", "kill"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("kill must be rejected: %v", err)
	}
	if _, err := New(filepath.Join(t.TempDir(), "none.sock")).List(context.Background()); model.KindOf(err) != model.KindUnavailable {
		t.Fatalf("no socket: %v", err)
	}
}

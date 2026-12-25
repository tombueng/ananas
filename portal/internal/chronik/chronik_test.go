package chronik

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// socketDir returns a short folder inside the project (Unix socket paths are
// limited to about 108 bytes).
func socketDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp(".", "s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func reasonOf(t *testing.T, c Client) string {
	t.Helper()
	_, err := c.Do(context.Background(), http.MethodGet, "sicherungen", nil, nil)
	var u Unavailable
	if !errors.As(err, &u) {
		t.Fatalf("expected Unavailable, got %v", err)
	}
	return u.Reason
}

func TestDo(t *testing.T) {
	sock := filepath.Join(socketDir(t), "api.sock")
	if r := reasonOf(t, Client{}); r != Off {
		t.Errorf("off: %s", r)
	}
	if r := reasonOf(t, Client{Socket: sock}); r != Missing {
		t.Errorf("missing: %s", r)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Content-Type")+" "+string(b))
	})}
	go srv.Serve(ln)
	defer srv.Close()
	c := Client{Socket: sock}
	resp, err := c.Do(context.Background(), http.MethodPost, "tokens", url.Values{"name": {"a b"}}, []byte(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `POST /v1/tokens?name=a+b application/json {"x":1}`; resp.Status != 202 || string(resp.Body) != want {
		t.Errorf("%d %q", resp.Status, resp.Body)
	}
	if os.Geteuid() != 0 {
		if err := os.Chmod(sock, 0); err != nil {
			t.Fatal(err)
		}
		if r := reasonOf(t, c); r != Denied {
			t.Errorf("denied: %s", r)
		}
	}
}

// An old ananas-chronik 0.1.x answers the new paths with its German error
// object; the client then talks German and translates the answers back.
func TestLegacyMode(t *testing.T) {
	sock := filepath.Join(socketDir(t), "alt.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/punkte":
			io.WriteString(w, `{"schritt":60,"serien":{"sys.mem_belegt":[[1,2,3]],"sicherung.job.neu_b":[[4,5,6]]}}`)
		case "/v1/sicherungen":
			io.WriteString(w, `{"auftraege":[{"name":"n","zustand":"laeuft","fertige_quellen":[],"tage":[{"tag":"2026-12-01","neu_b":1,"fehler":0}],`+
				`"bandbreite":{"prioritaet":{"art":"unbekannt"}},"aktuell":{"quelle_nr":1,"quelle":"x","tempo_bps":5}}]}`)
		case "/v1/aufbewahrung":
			io.WriteString(w, `{"max_alter_tage":365,"max_groesse_bytes":10,"belegt_bytes":3,"aeltester":1,"punkte":2,"ereignisse":3}`)
		case "/v1/ereignisse":
			io.WriteString(w, `{"ereignisse":[{"id":1,"t":2,"art":"sicherung.lauf","daten":{"auftrag":"j","ende":3}},{"id":2,"t":3,"art":"app.x.fertig","daten":{"ende":7}}]}`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"fehler":"unbekannter Aufruf"}`)
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	c := Client{Socket: sock}
	ctx := context.Background()

	resp, err := c.Do(ctx, http.MethodGet, "points", url.Values{"series": {"sys.mem_used", "backup.job.new_b"}, "from": {"1"}, "step": {"0"}}, nil)
	if err != nil || resp.Status != 200 {
		t.Fatalf("points: %v %d", err, resp.Status)
	}
	if !Legacy(sock) {
		t.Fatal("old mode not detected")
	}
	// old path and old query names went out
	if got := seen[len(seen)-1]; !strings.HasPrefix(got, "GET /v1/punkte?") || !strings.Contains(got, "serie=sys.mem_belegt") ||
		!strings.Contains(got, "serie=sicherung.job.neu_b") || !strings.Contains(got, "von=1") || !strings.Contains(got, "schritt=0") {
		t.Errorf("request %s", got)
	}
	var pts struct {
		Step   int                 `json:"step"`
		Series map[string][][3]int `json:"series"`
	}
	if err := json.Unmarshal(resp.Body, &pts); err != nil || pts.Step != 60 || len(pts.Series["sys.mem_used"]) != 1 || len(pts.Series["backup.job.new_b"]) != 1 {
		t.Errorf("points answer %s (%v)", resp.Body, err)
	}

	resp, _ = c.Do(ctx, http.MethodGet, "backups", nil, nil)
	body := string(resp.Body)
	for _, want := range []string{`"jobs"`, `"state":"running"`, `"days"`, `"new_b":1`, `"kind":"unknown"`, `"source_no":1`, `"rate_bps":5`, `"finished_sources"`} {
		if !strings.Contains(body, want) {
			t.Errorf("backups: %s lacks %s", body, want)
		}
	}
	resp, _ = c.Do(ctx, http.MethodGet, "retention", nil, nil)
	if !strings.Contains(string(resp.Body), `"max_age_days":365`) || !strings.Contains(string(resp.Body), `"used_bytes":3`) {
		t.Errorf("retention %s", resp.Body)
	}
	resp, _ = c.Do(ctx, http.MethodGet, "events", url.Values{"kind": {"backup."}}, nil)
	// event kinds are translated, the data of app events stays untouched
	if b := string(resp.Body); !strings.Contains(b, `"kind":"backup.run"`) || !strings.Contains(b, `"job":"j"`) || !strings.Contains(b, `"end":3`) || !strings.Contains(b, `"ende":7`) {
		t.Errorf("events %s", b)
	}
	if got := seen[len(seen)-1]; !strings.Contains(got, "art=sicherung.") {
		t.Errorf("kind prefix: %s", got)
	}
}

func TestNewServiceStaysInNewMode(t *testing.T) {
	sock := filepath.Join(socketDir(t), "neu.sock")
	ln, _ := net.Listen("unix", sock)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, `{"error":"unknown call"}`)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	resp, err := Client{Socket: sock}.Do(context.Background(), http.MethodGet, "points", nil, nil)
	if err != nil || resp.Status != 404 || Legacy(sock) {
		t.Fatalf("%v %d legacy=%v", err, resp.Status, Legacy(sock))
	}
}

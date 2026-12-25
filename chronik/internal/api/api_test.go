package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ananas-chronik/internal/config"
	"ananas-chronik/internal/store"
)

type environment struct {
	srv    *Server
	socket http.Handler
	tcp    http.Handler
}

func new(t *testing.T) *environment {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "c.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s := &Server{Store: st, Cfg: config.Standard(),
		Backups: func(context.Context) (any, error) { return map[string]any{"jobs": []any{}}, nil },
		Updates: func(from, to int64, limit int) (any, error) { return map[string]any{"limit": limit}, nil }}
	return &environment{s, s.Handler(false), s.Handler(true)}
}

func (u *environment) call(h http.Handler, method, path, token, body string) (int, map[string]any) {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m
}

func TestSocketFullAccess(t *testing.T) {
	u := new(t)
	now := time.Now().Unix()
	c, m := u.call(u.socket, "POST", "/v1/points", "", `{"points":[{"series":"sys.cpu","value":12.5},{"series":"sys.cpu","t":`+itoa(now-120)+`,"value":7}]}`)
	if c != 200 || m["accepted"] != 2.0 {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "GET", "/v1/points?series=sys.cpu&from="+itoa(now-3600)+"&to="+itoa(now+10), "", "")
	pk := m["series"].(map[string]any)["sys.cpu"].([]any)
	if c != 200 || len(pk) != 2 || len(pk[0].([]any)) != 3 || m["step"] != 60.0 {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "GET", "/v1/series?prefix=sys.", "", "")
	if c != 200 || len(m["series"].([]any)) != 1 {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "POST", "/v1/events", "", `{"kind":"update.app","data":{"name":"x"}}`)
	if c != 200 || m["id"] == nil {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "GET", "/v1/events?kind=update.", "", "")
	if c != 200 || len(m["events"].([]any)) != 1 {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "GET", "/v1/updates?limit=5000", "", "")
	if c != 200 || m["limit"] != 2000.0 {
		t.Fatalf("%d %v", c, m)
	}
	if c, _ = u.call(u.socket, "GET", "/v1/backups", "", ""); c != 200 {
		t.Fatal(c)
	}
}

func itoa(n int64) string { b, _ := json.Marshal(n); return string(b) }

func TestRetention(t *testing.T) {
	u := new(t)
	c, m := u.call(u.socket, "GET", "/v1/retention", "", "")
	if c != 200 || m["max_age_days"] != 365.0 || m["max_size_bytes"] != 10737418240.0 {
		t.Fatalf("%d %v", c, m)
	}
	c, m = u.call(u.socket, "PUT", "/v1/retention", "", `{"max_age_days":90}`)
	if c != 200 || m["max_age_days"] != 90.0 || m["max_size_bytes"] != 10737418240.0 {
		t.Fatalf("%d %v", c, m)
	}
	for _, b := range []string{`{"max_age_days":0}`, `{"max_size_bytes":5}`, `{"max_age_days":"x"}`, `[]`} {
		if c, _ := u.call(u.socket, "PUT", "/v1/retention", "", b); c != 400 {
			t.Errorf("%s: %d", b, c)
		}
	}
}

func TestTokensAndNamespace(t *testing.T) {
	u := new(t)
	c, m := u.call(u.socket, "POST", "/v1/tokens", "", `{"name":"wetter"}`)
	tok, _ := m["token"].(string)
	if c != 200 || !strings.HasPrefix(tok, "chr_") {
		t.Fatalf("%d %v", c, m)
	}
	if c, _ = u.call(u.socket, "POST", "/v1/tokens", "", `{"name":"wetter"}`); c != 409 {
		t.Errorf("duplicate: %d", c)
	}
	if c, _ = u.call(u.socket, "POST", "/v1/tokens", "", `{"name":"Böse.Name"}`); c != 400 {
		t.Errorf("Name: %d", c)
	}
	_, m = u.call(u.socket, "GET", "/v1/tokens", "", "")
	if strings.Contains(jsonString(m), "chr_") || strings.Contains(jsonString(m), Hash(tok)) {
		t.Fatal("the list reveals the token")
	}

	// TCP without / with a wrong token
	if c, _ = u.call(u.tcp, "GET", "/v1/series", "", ""); c != 401 {
		t.Errorf("without token: %d", c)
	}
	if c, _ = u.call(u.tcp, "GET", "/v1/series", "chr_falsch", ""); c != 401 {
		t.Errorf("falsches Token: %d", c)
	}
	// the own namespace works, a foreign one does not
	body := `{"points":[{"series":"app.wetter.temp","value":3}]}`
	if c, m = u.call(u.tcp, "POST", "/v1/points", tok, body); c != 200 {
		t.Fatalf("%d %v", c, m)
	}
	for _, s := range []string{"sys.cpu", "app.wetter", "app.wetterx.a", "app.anders.x"} {
		if c, _ = u.call(u.tcp, "POST", "/v1/points", tok, `{"points":[{"series":"`+s+`","value":1}]}`); c != 403 {
			t.Errorf("%s: %d", s, c)
		}
	}
	if c, _ = u.call(u.tcp, "GET", "/v1/points?series=sys.cpu", tok, ""); c != 403 {
		t.Errorf("lesen fremd: %d", c)
	}
	if c, _ = u.call(u.tcp, "GET", "/v1/points?series=app.wetter.temp", tok, ""); c != 200 {
		t.Errorf("lesen eigen: %d", c)
	}
	if c, _ = u.call(u.tcp, "POST", "/v1/events", tok, `{"kind":"update.app"}`); c != 403 {
		t.Errorf("Ereignis fremd: %d", c)
	}
	if c, _ = u.call(u.tcp, "POST", "/v1/events", tok, `{"kind":"app.wetter.regen","data":{"mm":2}}`); c != 200 {
		t.Errorf("Ereignis eigen: %d", c)
	}
	if c, _ = u.call(u.tcp, "GET", "/v1/events?kind=update.", tok, ""); c != 403 {
		t.Errorf("Ereignisse fremd lesen: %d", c)
	}
	_, m = u.call(u.tcp, "GET", "/v1/events", tok, "")
	if len(m["events"].([]any)) != 1 {
		t.Errorf("without kind only the own ones: %v", m)
	}
	_, m = u.call(u.tcp, "GET", "/v1/series", tok, "")
	if len(m["series"].([]any)) != 1 {
		t.Errorf("Serien: %v", m)
	}
	// administration and views only over the socket
	for _, p := range [][2]string{{"GET", "/v1/tokens"}, {"GET", "/v1/retention"}, {"PUT", "/v1/retention"}, {"GET", "/v1/backups"}, {"GET", "/v1/updates"}, {"DELETE", "/v1/tokens"}} {
		if c, _ = u.call(u.tcp, p[0], p[1], tok, `{}`); c != 403 {
			t.Errorf("%v over TCP: %d", p, c)
		}
	}
	// deleting the token locks out the app
	if c, _ = u.call(u.socket, "DELETE", "/v1/tokens/wetter", "", ""); c != 200 {
		t.Fatal(c)
	}
	if c, _ = u.call(u.tcp, "GET", "/v1/series", tok, ""); c != 401 {
		t.Errorf("after the deletion: %d", c)
	}
	if c, _ = u.call(u.socket, "DELETE", "/v1/tokens", "", `{"name":"wetter"}`); c != 404 {
		t.Errorf("second deletion: %d", c)
	}
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestLimits(t *testing.T) {
	u := new(t)
	u.srv.Cfg.Limits.PointsPerRequest = 3
	u.srv.Cfg.Limits.SeriesPerApp = 2
	u.srv.Cfg.Limits.RequestsPerMinute = 6
	u.srv.Cfg.Limits.EventsPerDay = 2
	_, m := u.call(u.socket, "POST", "/v1/tokens", "", `{"name":"a"}`)
	tok := m["token"].(string)
	p := func(n string) string { return `{"series":"app.a.` + n + `","value":1}` }
	if c, _ := u.call(u.tcp, "POST", "/v1/points", tok, `{"points":[`+p("1")+","+p("2")+","+p("3")+","+p("4")+`]}`); c != 413 {
		t.Errorf("too many points: %d", c)
	}
	if c, _ := u.call(u.tcp, "POST", "/v1/points", tok, `{"points":[`+p("1")+","+p("2")+`]}`); c != 200 {
		t.Errorf("zwei Serien: %d", c)
	}
	if c, _ := u.call(u.tcp, "POST", "/v1/points", tok, `{"points":[`+p("3")+`]}`); c != 429 {
		t.Errorf("dritte Serie: %d", c)
	}
	if c, _ := u.call(u.tcp, "POST", "/v1/points", tok, `{"points":[`+p("1")+`]}`); c != 200 {
		t.Errorf("bekannte Serie: %d", c)
	}
	for i := 0; i < 2; i++ {
		if c, _ := u.call(u.tcp, "POST", "/v1/events", tok, `{"kind":"app.a.x"}`); c != 200 {
			t.Errorf("Ereignis %d: %d", i, c)
		}
	}
	if c, _ := u.call(u.tcp, "POST", "/v1/events", tok, `{"kind":"app.a.x"}`); c != 429 {
		// request limit (6) or daily limit: both 429
		t.Errorf("flood: %d", c)
	}
	if c, _ := u.call(u.tcp, "GET", "/v1/series", tok, ""); c != 429 {
		t.Errorf("Anfragen je Minute: %d", c)
	}
}

func TestInputsCheck(t *testing.T) {
	u := new(t)
	for _, b := range []string{`{`, `{"points":[{"series":"a b","value":1}]}`, `{"points":[{"series":"x"}]}`,
		`{"points":[{"series":"x","value":1,"t":-5}]}`, `{"points":[{"series":"x","value":1}]} {}`, `{"points":[{"series":"x","value":1,"t":99999999999}]}`} {
		if c, _ := u.call(u.socket, "POST", "/v1/points", "", b); c != 400 {
			t.Errorf("%s: %d", b, c)
		}
	}
	for _, b := range []string{`{"kind":""}`, `{"kind":"x","data":[1]}`, `{"kind":"x","data":"s"}`} {
		if c, _ := u.call(u.socket, "POST", "/v1/events", "", b); c != 400 {
			t.Errorf("%s: %d", b, c)
		}
	}
	if c, m := u.call(u.socket, "GET", "/v1/points", "", ""); c != 400 || m["error"] == nil {
		t.Errorf("without series: %d %v", c, m)
	}
	if c, _ := u.call(u.socket, "GET", "/v1/points?series=x&from=zehn", "", ""); c != 400 {
		t.Errorf("from: %d", c)
	}
	if c, m := u.call(u.socket, "GET", "/v1/nix", "", ""); c != 404 || m["error"] == nil {
		t.Errorf("404: %d %v", c, m)
	}
	big := `{"kind":"x","data":{"a":"` + strings.Repeat("x", 20000) + `"}}`
	if c, _ := u.call(u.socket, "POST", "/v1/events", "", big); c != 413 {
		t.Errorf("data too large: %d", c)
	}
}

// The deprecated write aliases take the old German paths and body keys, map
// old series names and event kinds and set the Deprecation header.
func TestDeprecatedWriteAliases(t *testing.T) {
	u := new(t)
	rec := func(path, body string) (*httptest.ResponseRecorder, map[string]any) {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		w := httptest.NewRecorder()
		u.socket.ServeHTTP(w, r)
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w, m
	}
	t.Run("POST /v1/punkte", func(t *testing.T) {
		w, m := rec("/v1/punkte", `{"punkte":[{"serie":"sys.mem_belegt","wert":5},{"serie":"fs.root.frei","wert":7}]}`)
		if w.Code != 200 || m["accepted"] != 2.0 {
			t.Fatalf("%d %v", w.Code, m)
		}
		if w.Header().Get("Deprecation") != "true" {
			t.Error("Deprecation header missing")
		}
		_, m = u.call(u.socket, "GET", "/v1/series?prefix=sys.", "", "")
		if got := jsonString(m); !strings.Contains(got, `"sys.mem_used"`) || strings.Contains(got, "belegt") {
			t.Errorf("old series name not mapped: %s", got)
		}
		_, m = u.call(u.socket, "GET", "/v1/series?prefix=fs.", "", "")
		if !strings.Contains(jsonString(m), `"fs.root.free"`) {
			t.Errorf("fs name not mapped: %v", m)
		}
	})
	t.Run("POST /v1/ereignisse", func(t *testing.T) {
		w, m := rec("/v1/ereignisse", `{"art":"sicherung.lauf","daten":{"auftrag":"x"}}`)
		if w.Code != 200 || m["id"] == nil {
			t.Fatalf("%d %v", w.Code, m)
		}
		if w.Header().Get("Deprecation") != "true" {
			t.Error("Deprecation header missing")
		}
		_, m = u.call(u.socket, "GET", "/v1/events?kind=backup.", "", "")
		if len(m["events"].([]any)) != 1 {
			t.Errorf("event kind not mapped: %v", m)
		}
	})
	t.Run("new paths have no Deprecation header", func(t *testing.T) {
		w, _ := rec("/v1/points", `{"points":[{"series":"sys.cpu","value":1}]}`)
		if w.Code != 200 || w.Header().Get("Deprecation") != "" {
			t.Errorf("%d %q", w.Code, w.Header().Get("Deprecation"))
		}
	})
	t.Run("old read paths are gone", func(t *testing.T) {
		for _, p := range []string{"/v1/punkte?serie=sys.cpu", "/v1/serien", "/v1/ereignisse", "/v1/sicherungen", "/v1/aufbewahrung"} {
			if c, _ := u.call(u.socket, "GET", p, "", ""); c != 404 && c != 405 {
				t.Errorf("%s: %d", p, c)
			}
		}
	})
}

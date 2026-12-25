package server

// Tests of "Trust this device": trust rules, invalidation, persistence across restart, cookie flags.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/devices"
	"nasportal/internal/mock"
	"nasportal/internal/totp"
)

const firefoxUA = "Mozilla/5.0 (X11; Linux x86_64; rv:140.0) Gecko/20100101 Firefox/140.0"

type trustEnv struct {
	t   *testing.T
	cfg config.Config
	src *mock.Source
	srv *Server
	ts  *httptest.Server
}

func newTrustEnv(t *testing.T, mutate func(*config.Config)) *trustEnv {
	t.Helper()
	cfg, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server.StateDir = t.TempDir()
	if mutate != nil {
		mutate(&cfg)
	}
	e := &trustEnv{t: t, cfg: cfg, src: mock.New(cfg)}
	e.start()
	return e
}

// start (re)starts the portal on the same mock system; a restart keeps passwords and TOTP, loses sessions.
func (e *trustEnv) start() {
	if e.ts != nil {
		e.ts.Close()
	}
	// TLS options: __Host- cookies with Secure, as on the NAS
	e.srv = New(e.cfg, e.src, fstest.MapFS{"index.html": {Data: []byte("x")}}, Options{Version: "test", TLS: true, SecureCookie: true})
	e.srv.accounts.ttl = time.Nanosecond // account checks on every request
	ctx, cancel := context.WithCancel(context.Background())
	e.t.Cleanup(cancel)
	e.srv.Run(ctx)
	e.ts = httptest.NewServer(e.srv.Handler())
	e.t.Cleanup(e.ts.Close)
}

// browser keeps cookies like a browser (by name) and a User-Agent.
type browser struct {
	e       *trustEnv
	ua      string
	cookies map[string]*http.Cookie
	csrf    string
	last    []*http.Cookie // Set-Cookie of the last response
}

func (e *trustEnv) browser() *browser {
	return &browser{e: e, ua: firefoxUA, cookies: map[string]*http.Cookie{}}
}

func (b *browser) do(method, path string, body any) (int, map[string]any) {
	b.e.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = strings.NewReader(string(j))
	}
	req, _ := http.NewRequest(method, b.e.ts.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Origin", b.e.ts.URL)
	req.Header.Set("User-Agent", b.ua)
	if b.csrf != "" {
		req.Header.Set(csrfHeader, b.csrf)
	}
	for _, c := range b.cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer res.Body.Close()
	b.last = res.Cookies()
	for _, c := range b.last {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	var m map[string]any
	raw, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(raw, &m)
	if v, ok := m["csrf"].(string); ok {
		b.csrf = v
	}
	return res.StatusCode, m
}

// password runs the first login step; true = a second factor is asked.
func (b *browser) password(user, pass string) (bool, map[string]any) {
	b.e.t.Helper()
	code, m := b.do("POST", "/api/login", map[string]any{"username": user, "password": pass})
	if code != 200 {
		b.e.t.Fatalf("login %s: %d %v", user, code, m)
	}
	return m["totp_required"] == true, m
}

// login with password and, if asked, the code; trust ticks the box.
func (b *browser) login(user, pass, code string, trust bool) map[string]any {
	b.e.t.Helper()
	asked, m := b.password(user, pass)
	if !asked {
		return m
	}
	status, m2 := b.do("POST", "/api/login/totp", map[string]any{"ticket": m["ticket"], "code": code, "trust_device": trust})
	if status != 200 {
		b.e.t.Fatalf("second step %s: %d %v", user, status, m2)
	}
	return m2
}

func (b *browser) logout() {
	b.do("POST", "/api/logout", map[string]any{})
	b.csrf = ""
}

func (b *browser) deviceCookie() *http.Cookie { return b.cookies[hostDeviceCookie] }

func (b *browser) devices(path string) []map[string]any {
	b.e.t.Helper()
	code, m := b.do("GET", path, nil)
	if code != 200 {
		b.e.t.Fatalf("%s: %d %v", path, code, m)
	}
	var out []map[string]any
	for _, x := range m["devices"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

// enrol sets up TOTP for the signed-in user; returns secret and recovery codes.
func (b *browser) enrol(trust bool) ([]byte, []string) {
	b.e.t.Helper()
	code, m := b.do("POST", "/api/account/totp/start", map[string]any{})
	if code != 200 {
		b.e.t.Fatalf("totp start: %d %v", code, m)
	}
	secret, _ := totp.DecodeSecret(m["secret"].(string))
	c := totp.Code(secret, totp.Step(time.Now().Unix()))
	code, m = b.do("POST", "/api/account/totp/confirm", map[string]any{"code": c, "trust_device": trust})
	if code != 200 {
		b.e.t.Fatalf("totp confirm: %d %v", code, m)
	}
	var rec []string
	for _, x := range m["recovery_codes"].([]any) {
		rec = append(rec, x.(string))
	}
	return secret, rec
}

// newAdmin creates a user in administrators through the admin's browser.
func (e *trustEnv) newAdmin(admin *browser, name, pass string) {
	e.t.Helper()
	code, m := admin.do("POST", "/api/accounts/users", map[string]any{"name": name, "full_name": name, "password": pass,
		"groups": []string{"administrators"}})
	if code != 200 {
		e.t.Fatalf("create %s: %d %v", name, code, m)
	}
}

func (e *trustEnv) audit(action string) []map[string]any {
	entries, _ := e.src.AuditTail(context.Background(), 1000)
	var out []map[string]any
	for _, en := range entries {
		if en.Action == action {
			out = append(out, map[string]any{"user": en.User, "params": en.Params})
		}
	}
	return out
}

func TestDeviceTrustAfterTOTP(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	secret, rec := admin.enrol(false)
	if admin.deviceCookie() != nil {
		t.Fatal("trust without the box ticked (set-up)")
	}

	// meta and the first step offer the box
	if _, m := admin.do("GET", "/api/meta", nil); m["trust_device_days"] != float64(365) {
		t.Fatalf("meta: %v", m)
	}
	b := e.browser()
	asked, m := b.password("admin", "admin")
	if !asked || m["trust_days"] != float64(365) {
		t.Fatalf("first step: %v", m)
	}
	// wrong code with the box ticked: no trust
	if code, _ := b.do("POST", "/api/login/totp", map[string]any{"ticket": m["ticket"], "code": "000000", "trust_device": true}); code != 401 || b.deviceCookie() != nil {
		t.Fatalf("wrong code: %d cookie=%v", code, b.deviceCookie())
	}
	// right code, box not ticked: no trust
	if code, m2 := b.do("POST", "/api/login/totp", map[string]any{"ticket": m["ticket"],
		"code": totp.Code(secret, totp.Step(time.Now().Unix())+1)}); code != 200 || b.deviceCookie() != nil || m2["trusted_until"] != nil {
		t.Fatalf("no box: %d %v", code, m2)
	}
	if len(b.devices("/api/account/devices")) != 0 {
		t.Fatal("device without the box")
	}
	b.logout()

	// right code with the box: cookie with the expected flags
	m = b.login("admin", "admin", rec[0], true)
	c := b.deviceCookie()
	if c == nil || m["trusted_until"] == nil {
		t.Fatalf("no trust cookie: %v %v", m, b.last)
	}
	if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" ||
		c.MaxAge != 365*86400 || !devices.ValidToken(c.Value) {
		t.Fatalf("cookie flags: %+v", c)
	}
	token := c.Value
	// the server keeps only the hash
	raw, err := os.ReadFile(filepath.Join(e.cfg.Server.StateDir, DevicesFile))
	if err != nil || strings.Contains(string(raw), token) || !strings.Contains(string(raw), devices.HashToken(token)) {
		t.Fatalf("file: %v\n%s", err, raw)
	}
	if st, _ := os.Stat(filepath.Join(e.cfg.Server.StateDir, DevicesFile)); st.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", st.Mode())
	}

	// next login: password only
	b.logout()
	asked, m = b.password("admin", "admin")
	if asked || m["factor"] != "device" || m["user"] != "admin" {
		t.Fatalf("trusted login asked for the code: %v", m)
	}
	sess, ok := e.srv.sessions.Get(b.cookies[hostCookieName].Value, false)
	if !ok || sess.SetupOnly || strings.Join(sess.AMR, ",") != "pwd,trusted_device" {
		t.Fatalf("session after trusted login: %+v", sess)
	}
	list := b.devices("/api/account/devices")
	if len(list) != 1 || list[0]["current"] != true || list[0]["label"] != "Firefox · Linux" || list[0]["last_ip"] != "127.0.0.1" {
		t.Fatalf("list: %v", list)
	}
	// a wrong password is still a wrong password
	if code, m := b.do("POST", "/api/login", map[string]any{"username": "admin", "password": "falsch"}); code != 401 {
		t.Fatalf("wrong password with trust: %d %v", code, m)
	}
	if len(e.audit("device.trusted")) != 1 || len(e.audit("device.used")) != 1 {
		t.Errorf("audit: %v %v", e.audit("device.trusted"), e.audit("device.used"))
	}
}

func TestDeviceOnlyForItsUser(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	_, recA := admin.enrol(false)
	e.newAdmin(admin, "anna", "lang-genug-123")
	anna := e.browser()
	anna.login("anna", "lang-genug-123", "", false)
	_, recB := anna.enrol(false)

	// the shared browser trusts admin …
	shared := e.browser()
	shared.login("admin", "admin", recA[0], true)
	shared.logout()
	// … which does not help anna
	if asked, _ := shared.password("anna", "lang-genug-123"); !asked {
		t.Fatal("admin's token let anna skip the code")
	}
	// anna trusts it too: both tokens in the cookie, both skip
	shared.login("anna", "lang-genug-123", recB[0], true)
	if n := len(strings.Split(shared.deviceCookie().Value, ".")); n != 2 {
		t.Fatalf("tokens in cookie: %d", n)
	}
	for _, u := range [][2]string{{"admin", "admin"}, {"anna", "lang-genug-123"}} {
		shared.logout()
		if asked, _ := shared.password(u[0], u[1]); asked {
			t.Errorf("%s asked for the code", u[0])
		}
	}
	// a forged token of the right form does nothing
	other := e.browser()
	other.cookies[hostDeviceCookie] = &http.Cookie{Name: hostDeviceCookie, Value: strings.Repeat("A", devices.TokenLen)}
	if asked, _ := other.password("admin", "admin"); !asked {
		t.Fatal("forged token accepted")
	}
}

func TestDeviceExpiredAndRemoved(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	_, rec := admin.enrol(false)
	e.newAdmin(admin, "anna", "lang-genug-123")
	anna := e.browser()
	anna.login("anna", "lang-genug-123", "", false)
	_, recB := anna.enrol(false)

	b := e.browser()
	b.login("admin", "admin", rec[0], true)
	// expired
	e.srv.devices.SetClock(func() time.Time { return time.Now().Add(366 * 24 * time.Hour) })
	b.logout()
	if asked, _ := b.password("admin", "admin"); !asked {
		t.Fatal("expired trust accepted")
	}
	e.srv.sweepDevices(context.Background())
	e.srv.devices.SetClock(time.Now)
	if len(admin.devices("/api/account/devices")) != 0 || len(e.audit("device.removed")) != 1 {
		t.Fatalf("expired device not purged: %v", e.audit("device.removed"))
	}

	// removed by the user: cookie cleared, code asked again
	b.logout()
	b.login("admin", "admin", rec[1], true)
	id := b.devices("/api/account/devices")[0]["id"].(string)
	if code, _ := b.do("POST", "/api/account/devices/"+id+"/remove", map[string]any{}); code != 200 || b.deviceCookie() != nil {
		t.Fatalf("remove own: %d cookie=%v", code, b.deviceCookie())
	}
	b.logout()
	if asked, _ := b.password("admin", "admin"); !asked {
		t.Fatal("removed trust accepted")
	}

	// removed by an admin in the user management
	a2 := e.browser()
	a2.login("anna", "lang-genug-123", recB[0], true)
	list := admin.devices("/api/accounts/users/anna/geraete")
	if len(list) != 1 || list[0]["current"] != false {
		t.Fatalf("admin view: %v", list)
	}
	if code, _ := admin.do("POST", "/api/accounts/users/anna/geraete/alle-entfernen", map[string]any{}); code != 200 {
		t.Fatal("admin remove all")
	}
	a2.logout()
	if asked, _ := a2.password("anna", "lang-genug-123"); !asked {
		t.Fatal("trust survived removal by the admin")
	}
	found := false
	for _, en := range e.audit("device.removed") {
		if en["user"] == "admin" && en["params"].(map[string]any)["user"] == "anna" && en["params"].(map[string]any)["reason"] == reasonAdmin {
			found = true
		}
	}
	if !found {
		t.Errorf("removal by admin not audited: %v", e.audit("device.removed"))
	}
	// removing another user's device through the own route does nothing
	a2.login("anna", "lang-genug-123", recB[1], true)
	id = admin.devices("/api/accounts/users/anna/geraete")[0]["id"].(string)
	if code, _ := admin.do("POST", "/api/account/devices/"+id+"/remove", map[string]any{}); code != 404 {
		t.Errorf("own route removed anna's device: %d", code)
	}
}

func TestDeviceInvalidation(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	e.newAdmin(admin, "anna", "lang-genug-123")
	anna := e.browser()
	anna.login("anna", "lang-genug-123", "", false)
	_, rec := anna.enrol(true) // trust right at the set-up
	if anna.deviceCookie() == nil || len(anna.devices("/api/account/devices")) != 1 {
		t.Fatal("no trust from the set-up step")
	}
	pass := "lang-genug-123"
	reasons := func() []string {
		var out []string
		for _, en := range e.audit("device.removed") {
			out = append(out, en["params"].(map[string]any)["reason"].(string))
		}
		return out
	}

	// password set in the portal
	if code, _ := admin.do("POST", "/api/accounts/users/anna/password", map[string]any{"password": "noch-laenger-456"}); code != 200 {
		t.Fatal("password")
	}
	pass = "noch-laenger-456"
	anna.logout()
	if asked, _ := anna.password("anna", pass); !asked {
		t.Fatal("trust survived a password change in the portal")
	}

	// password changed on the console: the fingerprint no longer matches
	anna = e.browser()
	anna.login("anna", pass, rec[0], true)
	e.src.TestChangePassword("anna", "konsole-pass-789")
	pass = "konsole-pass-789"
	anna.logout()
	if asked, _ := anna.password("anna", pass); !asked {
		t.Fatal("trust survived a password change on the console")
	}

	// TOTP reset on the console: no second factor at all, devices go
	anna = e.browser()
	anna.login("anna", pass, rec[1], true)
	e.src.TestTOTPReset("anna")
	e.srv.sweepDevices(context.Background())
	if n := len(e.srv.devices.List("anna")); n != 0 {
		t.Fatalf("trust survived totp-reset: %d", n)
	}

	// set up again (new secret), trust, then lock: devices go
	anna.logout()
	anna.login("anna", pass, "", false)
	_, rec = anna.enrol(true)
	if len(e.srv.devices.List("anna")) != 1 {
		t.Fatal("no trust after the new set-up")
	}
	admin.do("POST", "/api/accounts/users/anna/lock", map[string]any{"lock": true})
	if n := len(e.srv.devices.List("anna")); n != 0 {
		t.Fatalf("trust survived locking: %d", n)
	}
	admin.do("POST", "/api/accounts/users/anna/lock", map[string]any{"lock": false})

	// TOTP switched off in the portal
	anna = e.browser()
	anna.login("anna", pass, rec[0], true)
	if code, m := anna.do("POST", "/api/account/totp/disable", map[string]any{"password": pass, "code": rec[1]}); code != 200 {
		t.Fatalf("disable: %d %v", code, m)
	}
	if len(e.srv.devices.List("anna")) != 0 || anna.deviceCookie() != nil {
		t.Fatal("trust survived switching TOTP off")
	}

	// account leaves admin_groups in the user management
	_, rec = anna.enrol(true)
	admin.do("POST", "/api/accounts/users/anna/groups", map[string]any{"groups": []string{"users"}})
	if n := len(e.srv.devices.List("anna")); n != 0 {
		t.Fatalf("trust survived losing the admin group: %d", n)
	}
	want := []string{"Passwort geändert", "Passwort geändert", "Zwei-Faktor-Anmeldung entfernt", "Konto gesperrt",
		"Zwei-Faktor-Anmeldung abgeschaltet", "nicht mehr in admin_groups"}
	if got := reasons(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("reasons:\n got %v\nwant %v", got, want)
	}
}

func TestDeviceConsoleChangeWithOpenSession(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	e.newAdmin(admin, "anna", "lang-genug-123")
	anna := e.browser()
	anna.login("anna", "lang-genug-123", "", false)
	anna.enrol(true)
	// TOTP reset on the console while anna works: the next account check drops the device
	e.src.TestTOTPReset("anna")
	anna.do("GET", "/api/account/totp", nil)
	if n := len(e.srv.devices.List("anna")); n != 0 {
		t.Fatalf("device survived: %d", n)
	}
}

func TestDevicePersistence(t *testing.T) {
	e := newTrustEnv(t, nil)
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	_, rec := admin.enrol(false)
	b := e.browser()
	b.login("admin", "admin", rec[0], true)
	tok := b.deviceCookie().Value

	e.start() // restart: sessions gone, devices read from the file
	b2 := e.browser()
	b2.cookies[hostDeviceCookie] = &http.Cookie{Name: hostDeviceCookie, Value: tok}
	if asked, m := b2.password("admin", "admin"); asked {
		t.Fatalf("trust lost by a restart: %v", m)
	}
	if list := b2.devices("/api/account/devices"); len(list) != 1 || list[0]["current"] != true {
		t.Fatalf("after restart: %v", list)
	}
}

func TestDeviceOff(t *testing.T) {
	e := newTrustEnv(t, func(c *config.Config) { c.Auth.TrustDeviceDays = 0 })
	if e.srv.devices != nil {
		t.Fatal("store with 0 days")
	}
	admin := e.browser()
	admin.login("admin", "admin", "", false)
	_, rec := admin.enrol(true)
	if _, m := admin.do("GET", "/api/meta", nil); m["trust_device_days"] != float64(0) {
		t.Errorf("meta: %v", m)
	}
	b := e.browser()
	asked, m := b.password("admin", "admin")
	if !asked || m["trust_days"] != float64(0) {
		t.Fatalf("first step: %v", m)
	}
	b.do("POST", "/api/login/totp", map[string]any{"ticket": m["ticket"], "code": rec[0], "trust_device": true})
	if b.deviceCookie() != nil || admin.deviceCookie() != nil {
		t.Fatal("cookie although switched off")
	}
	if _, m := b.do("GET", "/api/account/devices", nil); m["enabled"] != false {
		t.Errorf("list: %v", m)
	}
	b.logout()
	if asked, _ := b.password("admin", "admin"); !asked {
		t.Fatal("code skipped although switched off")
	}
	if _, err := os.Stat(filepath.Join(e.cfg.Server.StateDir, DevicesFile)); err == nil {
		t.Error("file written although switched off")
	}
}

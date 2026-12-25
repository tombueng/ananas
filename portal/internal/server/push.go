package server

// Web Push, off unless [push] enabled = true.
//
//	GET    /api/push/key                  any session   {enabled, public_key}
//	GET    /api/push/subscriptions        administrator own devices (no endpoint, no keys)
//	POST   /api/push/subscribe            administrator PushSubscription of this browser
//	DELETE /api/push/subscriptions/{id}   administrator remove an own device
//	DELETE /api/push/subscribe            administrator remove by {endpoint}
//	POST   /api/push/test                 administrator test message to the own devices
//	POST   /api/push/hook                 bearer token  Pulse webhook: message -> all devices
//
// Messages carry a title and a level only; devices filter by their minimum level.

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/webpush"
)

type pushState struct {
	svc    *webpush.Service
	store  *webpush.Store
	client *http.Client // nil = the default client (public addresses only)

	mu       sync.Mutex
	key      *ecdsa.PrivateKey
	memKey   bool // demo: key in memory, no files
	lastTest map[string]time.Time
}

func (s *Server) initPush() {
	p := s.cfg.Push
	if !p.Enabled {
		return
	}
	st := &pushState{lastTest: map[string]time.Time{}}
	st.store = &webpush.Store{Path: p.StoreFile, MaxPerUser: p.MaxDevicesPerUser}
	if s.src.Mock() {
		st.store.Path = ""
		st.memKey = true
		st.client = &http.Client{Transport: demoPushTransport{}}
	}
	st.svc = &webpush.Service{Store: st.store, Subject: p.Subject, TTL: time.Duration(p.TTLSeconds) * time.Second,
		Key: func(ctx context.Context) (*ecdsa.PrivateKey, error) { return s.pushKey(ctx) },
		Sender: func(key *ecdsa.PrivateKey) *webpush.Sender {
			return &webpush.Sender{Key: key, Subject: p.Subject, TTL: time.Duration(p.TTLSeconds) * time.Second, Client: st.client}
		}}
	s.push = st
}

// demoPushTransport accepts every message (the demo never talks to a push service).
type demoPushTransport struct{}

func (demoPushTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	io.Copy(io.Discard, r.Body)
	return &http.Response{StatusCode: 201, Status: "201 Created", Body: http.NoBody, Header: http.Header{}, Request: r}, nil
}

// pushKey loads the VAPID key; if the file is missing the helper creates it once.
func (s *Server) pushKey(ctx context.Context) (*ecdsa.PrivateKey, error) {
	st := s.push
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.key != nil {
		return st.key, nil
	}
	if st.memKey {
		k, err := webpush.GenerateKey()
		st.key = k
		return k, err
	}
	read := func() (*ecdsa.PrivateKey, error) {
		b, err := os.ReadFile(s.cfg.Push.KeyFile)
		if err != nil {
			return nil, err
		}
		return webpush.ParseKey(b)
	}
	k, err := read()
	if err != nil && (errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission)) {
		if err = s.pushInit(ctx); err == nil {
			k, err = read()
		}
	}
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "push key not available: %v", err)
	}
	st.key = k
	return k, nil
}

func (s *Server) pushInit(ctx context.Context) error {
	b, ok := s.src.(priv.PushBackend)
	if !ok {
		return errors.New("the helper cannot create the push key")
	}
	_, err := b.PushInit(ctx)
	return err
}

func (s *Server) pushToken(ctx context.Context) (string, error) {
	if s.push.memKey {
		return "demo-hook-token", nil
	}
	read := func() (string, error) {
		b, err := os.ReadFile(s.cfg.Push.HookTokenFile)
		return strings.TrimSpace(string(b)), err
	}
	t, err := read()
	if err != nil && (errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission)) {
		if err = s.pushInit(ctx); err == nil {
			t, err = read()
		}
	}
	if err == nil && len(t) < 32 {
		err = errors.New("token too short")
	}
	return t, err
}

func (s *Server) pushOff(w http.ResponseWriter) bool {
	if s.push == nil {
		writeErr(w, http.StatusConflict, string(model.KindConflict), "web push is switched off ([push] enabled = false)")
		return true
	}
	return false
}

type pushDeviceJSON struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Service     string `json:"service"` // host of the push service, for orientation only
	MinSeverity string `json:"min_severity"`
	Created     int64  `json:"created"`
	LastOK      int64  `json:"last_ok,omitempty"`
	LastError   string `json:"last_error,omitempty"`
	LastErrorAt int64  `json:"last_error_at,omitempty"`
}

func pushDevices(list []webpush.Device) []pushDeviceJSON {
	out := make([]pushDeviceJSON, 0, len(list))
	for _, d := range list {
		host := ""
		if i := strings.Index(d.Endpoint, "://"); i >= 0 {
			host = d.Endpoint[i+3:]
			if j := strings.IndexByte(host, '/'); j >= 0 {
				host = host[:j]
			}
		}
		out = append(out, pushDeviceJSON{ID: d.ID, Label: d.Label, Service: host, MinSeverity: d.MinSeverity, Created: d.Created,
			LastOK: d.LastOK, LastError: d.LastError, LastErrorAt: d.LastErrorAt})
	}
	return out
}

func cleanLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '<' || r == '>' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

// browserLabel makes a short name like "Firefox, Android" out of the User-Agent.
func browserLabel(ua string) string {
	b := "Browser"
	for _, c := range []struct{ k, n string }{{"Edg/", "Edge"}, {"OPR/", "Opera"}, {"Firefox/", "Firefox"}, {"SamsungBrowser/", "Samsung Internet"},
		{"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Safari/", "Safari"}} {
		if strings.Contains(ua, c.k) {
			b = c.n
			break
		}
	}
	o := ""
	for _, c := range []struct{ k, n string }{{"Android", "Android"}, {"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Windows", "Windows"},
		{"Mac OS X", "macOS"}, {"Linux", "Linux"}} {
		if strings.Contains(ua, c.k) {
			o = c.n
			break
		}
	}
	if o != "" {
		return b + ", " + o
	}
	return b
}

func (s *Server) pushRoutes(mux muxer) {
	mux.HandleFunc("GET /api/push/key", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if s.push == nil {
			writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
			return
		}
		k, err := s.pushKey(s.actx(r, sess))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": true, "public_key": webpush.PublicKey(k),
			"admin": auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups)})
	}))
	mux.HandleFunc("GET /api/push/subscriptions", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) || s.pushOff(w) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"devices": pushDevices(s.push.store.List(sess.User))})
	}))
	mux.HandleFunc("POST /api/push/subscribe", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) || s.pushOff(w) {
			return
		}
		var b struct {
			Endpoint string `json:"endpoint"`
			Keys     struct {
				P256dh string `json:"p256dh"`
				Auth   string `json:"auth"`
			} `json:"keys"`
			ExpirationTime *int64 `json:"expirationTime"`
			MinSeverity    string `json:"min_severity"`
			Label          string `json:"label"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if err := webpush.ValidEndpoint(b.Endpoint); err != nil {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), err.Error())
			return
		}
		sub := webpush.Subscription{Endpoint: b.Endpoint, P256dh: b.Keys.P256dh, Auth: b.Keys.Auth}
		if _, err := webpush.Encrypt(sub, []byte("x"), randReader{}); err != nil { // checks both keys
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), err.Error())
			return
		}
		min := b.MinSeverity
		if min == "" {
			min = "warn"
		}
		if !webpush.ValidLevel(min) {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "min_severity must be info, warn or critical")
			return
		}
		label := cleanLabel(b.Label)
		if label == "" {
			label = browserLabel(r.UserAgent())
		}
		d, err := s.push.store.Upsert(webpush.Device{User: sess.User, Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth, Label: label, MinSeverity: min})
		if errors.Is(err, webpush.ErrLimit) {
			writeErr(w, http.StatusConflict, string(model.KindConflict), "too many devices: remove one first")
			return
		}
		if err != nil {
			s.log.Printf("push: store: %v", err)
			writeErr(w, http.StatusInternalServerError, string(model.KindInternal), "could not save the device")
			return
		}
		s.log.Printf("push: device %s of %s subscribed (%s)", d.ID, sess.User, label)
		writeJSON(w, http.StatusOK, map[string]any{"device": pushDevices([]webpush.Device{d})[0]})
	}))
	del := func(w http.ResponseWriter, sess auth.Session, id string) {
		ok, err := s.push.store.Delete(sess.User, id)
		switch {
		case err != nil:
			s.log.Printf("push: store: %v", err)
			writeErr(w, http.StatusInternalServerError, string(model.KindInternal), "could not save the change")
		case !ok:
			writeErr(w, http.StatusNotFound, string(model.KindNotFound), "no such device")
		default:
			s.log.Printf("push: device %s of %s removed", id, sess.User)
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}
	}
	mux.HandleFunc("DELETE /api/push/subscriptions/{id}", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) || s.pushOff(w) {
			return
		}
		del(w, sess, r.PathValue("id"))
	}))
	mux.HandleFunc("DELETE /api/push/subscribe", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) || s.pushOff(w) {
			return
		}
		var b struct {
			Endpoint string `json:"endpoint"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		del(w, sess, webpush.DeviceID(b.Endpoint))
	}))
	mux.HandleFunc("POST /api/push/test", s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) || s.pushOff(w) {
			return
		}
		var b struct {
			ID string `json:"id"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		st := s.push
		st.mu.Lock()
		if t, ok := st.lastTest[sess.User]; ok && time.Since(t) < 5*time.Second {
			st.mu.Unlock()
			writeErr(w, http.StatusTooManyRequests, string(model.KindBusy), "wait a few seconds between test messages")
			return
		}
		st.lastTest[sess.User] = time.Now()
		st.mu.Unlock()
		own := func(d webpush.Device) bool { return d.User == sess.User && (b.ID == "" || d.ID == b.ID) }
		if len(s.push.store.List(sess.User)) == 0 {
			writeErr(w, http.StatusConflict, string(model.KindConflict), "no device is subscribed")
			return
		}
		ctx, cancel := context.WithTimeout(s.actx(r, sess), 40*time.Second)
		defer cancel()
		res, err := st.svc.Notify(ctx, webpush.Notification{Title: pushTestTitle(), Level: "info", Check: "test", Test: true}, own)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		if len(res) == 0 {
			writeErr(w, http.StatusNotFound, string(model.KindNotFound), "no such device")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"results": res})
	}))
	mux.HandleFunc("POST /api/push/hook", s.handlePushHook)
}

func pushTestTitle() string { return "Test: push notifications work" }

type randReader struct{}

func (randReader) Read(p []byte) (int, error) { return rand.Read(p) }

// handlePushHook receives the Pulse webhook and forwards title and level to the devices.
// The bearer token is the only credential; there is no session.
func (s *Server) handlePushHook(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		writeErr(w, http.StatusNotFound, "notfound", "unknown API endpoint")
		return
	}
	tok, err := s.pushToken(r.Context())
	if err != nil {
		s.log.Printf("push hook: token: %v", err)
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "hook token not available")
		return
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(tok)) != 1 {
		s.log.Printf("push hook: refused request from %s", clientIP(r))
		writeErr(w, http.StatusUnauthorized, "unauthenticated", "bad token")
		return
	}
	var b struct {
		Severity string `json:"severity"`
		Title    string `json:"title"`
		Host     string `json:"host"`
		Check    string `json:"check"`
		Text     string `json:"text"` // read and dropped: never leaves the NAS
		Time     string `json:"time"`
	}
	// not readJSON: Pulse may add fields later, those must not break the hook
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil || json.Unmarshal(raw, &b) != nil {
		writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "malformed JSON body")
		return
	}
	level := b.Severity
	switch level {
	case "ok", "info", "warn", "critical":
	default:
		level = "info"
	}
	title := cleanLabel2(b.Title)
	if title == "" {
		title = "NAS"
	}
	if h := cleanLabel(b.Host); h != "" {
		title = h + ": " + title
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := s.push.svc.Notify(ctx, webpush.Notification{Title: title, Level: level, Check: cleanCheck(b.Check)}, nil)
	if err != nil {
		s.log.Printf("push hook: %v", err)
		s.writeModelErr(w, err)
		return
	}
	var sent, failed, removed int
	for _, x := range res {
		switch {
		case x.OK:
			sent++
		case x.Removed:
			removed++
		default:
			failed++
		}
	}
	if failed > 0 || removed > 0 {
		s.log.Printf("push hook: %d sent, %d failed, %d removed", sent, failed, removed)
	}
	writeJSON(w, http.StatusOK, map[string]int{"sent": sent, "failed": failed, "removed": removed})
}

// cleanLabel2 keeps a Pulse title readable: control characters out, no length cut.
func cleanLabel2(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

func cleanCheck(s string) string {
	if len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return ""
		}
	}
	return s
}

// RedirectHandlerWith is RedirectHandler, but lets the Pulse webhook reach POST
// /api/push/hook over plain HTTP from this machine (the sender cannot follow redirects).
func RedirectHandlerWith(httpsPort string, app http.Handler) http.Handler {
	redirect := RedirectHandler(httpsPort)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/api/push/hook" && r.Header.Get("X-Forwarded-For") == "" {
			if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
				if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
					app.ServeHTTP(w, r)
					return
				}
			}
		}
		redirect.ServeHTTP(w, r)
	})
}

package server

// Resource history, event timeline, VM consoles (WebSocket), nasmelder messages, app catalogue and system information.

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/history"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/timeline"
	"nasportal/internal/wsock"
)

// maxConsoles limits simultaneous VM console sessions.
const maxConsoles = 4

// timelineTTL is how long a computed timeline is reused.
const timelineTTL = time.Minute

type timelineCache struct {
	mu   sync.Mutex
	at   map[string]time.Time
	data map[string]model.Timeline
}

var timelineRanges = map[string]time.Duration{"24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}

func (s *Server) v04Routes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/history", a(s.handleHistory))
	mux.HandleFunc("GET /api/timeline", a(s.handleTimeline))
	mux.HandleFunc("GET /api/system/info", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		writeJSON(w, http.StatusOK, s.src.SystemDetails(s.actx(r, sess), s.opt.Version))
	}))

	mux.HandleFunc("GET /api/vms/{name}/vnc", a(s.handleVNC))
	mux.HandleFunc("GET /api/vms/{name}/serial", a(s.handleSerial))

	mux.HandleFunc("GET /api/notifications", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		writeJSON(w, http.StatusOK, s.src.Melder(r.Context()))
	}))
	mux.HandleFunc("GET /api/notifications/settings", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		st, err := s.src.MelderSettings(s.actx(r, sess))
		s.result(w, st, err)
	}))
	mux.HandleFunc("POST /api/notifications/settings", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var ch model.MelderChannels
		if !readJSON(w, r, &ch) {
			return
		}
		ctx := s.actx(r, sess)
		if err := s.src.MelderSave(ctx, ch); err != nil {
			s.writeModelErr(w, err)
			return
		}
		st, err := s.src.MelderSettings(ctx)
		s.result(w, st, err)
	}))
	mux.HandleFunc("POST /api/notifications/test", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			Channel string `json:"channel"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		res, err := s.src.MelderTest(s.actx(r, sess), b.Channel)
		s.result(w, res, err)
	}))

	s.gatewayRoutes(mux)
	s.guardRoutes(mux)

	mux.HandleFunc("GET /api/catalog", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		k, err := s.src.CatalogState(s.actx(r, sess))
		if err == nil && k.SSOAvailable {
			s.oidcSync(s.actx(r, sess)) // clients the root helper registered for apps
		}
		s.result(w, k, err)
	}))
	mux.HandleFunc("GET /api/catalog/{id}/icon", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.catalogIcon(w, r)
	}))
	mux.HandleFunc("POST /api/catalog/{id}/customization", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.catalogPostRun(w, r, sess)
	}))
	mux.HandleFunc("POST /api/catalog/{id}/install", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			Accept bool `json:"accept_notice"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		ref, err := s.src.CatalogInstall(s.actx(r, sess), r.PathValue("id"), b.Accept)
		s.result(w, ref, err)
	}))
	mux.HandleFunc("POST /api/catalog/{id}/repair", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.src.(priv.CatalogCustomizationBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "catalogue apps cannot be repaired in this setup")
			return
		}
		ref, err := be.CatalogRepair(s.actx(r, sess), r.PathValue("id"))
		s.result(w, ref, err)
	}))
	mux.HandleFunc("POST /api/catalog/{id}/remove", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			DeleteData  bool   `json:"delete_data"`
			Confirm     string `json:"confirm"`
			RemoveImage bool   `json:"remove_image"` // 0.4.1
		}
		if !readJSON(w, r, &b) {
			return
		}
		ref, err := s.src.CatalogRemove(s.actx(r, sess), r.PathValue("id"), b.DeleteData, b.Confirm, b.RemoveImage)
		s.result(w, ref, err)
	}))
}

// handleHistory answers /api/history?metric=cpu,net&range=24h; without metric it lists the known metrics and series.
func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	q := r.URL.Query()
	metric, rng := q.Get("metric"), q.Get("range")
	if metric == "" {
		metrics := map[string]string{}
		for k, v := range history.Metrics {
			metrics[k] = v.Unit
		}
		writeJSON(w, http.StatusOK, map[string]any{"metrics": metrics, "series": s.history.SeriesNames(),
			"ranges": []string{"1h", "6h", "24h", "48h", "7d", "30d"}})
		return
	}
	if rng == "" {
		rng = "24h"
	}
	h, err := s.history.Query(metric, rng, time.Now())
	s.result(w, h, err)
}

// handleTimeline answers /api/events?range=24h|7d (and /api/timeline); kind= filters, fresh=1 skips the cache.
func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	q := r.URL.Query()
	rng := q.Get("range")
	if rng == "" {
		rng = "24h"
	}
	dur, ok := timelineRanges[rng]
	if !ok {
		writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "range must be 24h, 7d or 30d")
		return
	}
	c := &s.timeline
	c.mu.Lock()
	tl, cached := c.data[rng]
	if cached && (time.Since(c.at[rng]) > timelineTTL || q.Get("fresh") == "1") {
		cached = false
	}
	c.mu.Unlock()
	if !cached {
		now := time.Now()
		in := s.src.EventInput(s.actx(r, sess), now.Add(-dur))
		in.Now = now
		tl = model.Timeline{Range: rng, From: in.Since.Unix(), To: now.Unix(), Events: timeline.Build(in), Errors: in.Errors}
		c.mu.Lock()
		if c.data == nil {
			c.data, c.at = map[string]model.Timeline{}, map[string]time.Time{}
		}
		c.data[rng], c.at[rng] = tl, now
		c.mu.Unlock()
	}
	if kinds := q.Get("kind"); kinds != "" {
		want := map[string]bool{}
		for _, k := range strings.Split(kinds, ",") {
			want[timeline.NormKind(strings.TrimSpace(k))] = true
		}
		filtered := make([]model.Event, 0, len(tl.Events))
		for _, e := range tl.Events {
			if want[e.Kind] {
				filtered = append(filtered, e)
			}
		}
		tl.Events = filtered
	}
	writeJSON(w, http.StatusOK, tl)
}

// wsOrigin is stricter than sameOrigin: browsers always send Origin with WebSocket handshakes, so a missing one is refused.
func wsOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || !sameOrigin(r) {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && strings.EqualFold(u.Host, r.Host)
}

// consoleGate checks the request and reserves a console slot.
func (s *Server) consoleGate(w http.ResponseWriter, r *http.Request) bool {
	if !wsock.IsUpgrade(r) {
		writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "WebSocket upgrade expected")
		return false
	}
	if !wsOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site WebSocket refused")
		return false
	}
	if n := atomic.AddInt32(&s.consoles, 1); n > maxConsoles {
		atomic.AddInt32(&s.consoles, -1)
		writeErr(w, http.StatusServiceUnavailable, string(model.KindBusy), "too many console sessions")
		return false
	}
	return true
}

func (s *Server) sessionAlive(sess auth.Session) func() bool {
	return func() bool {
		_, ok := s.sessions.Get(sess.Token, false)
		return ok
	}
}

// handleVNC tunnels the VM's loopback VNC server to noVNC (subprotocol "binary"); the helper audits the opening.
func (s *Server) handleVNC(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !s.consoleGate(w, r) {
		return
	}
	defer atomic.AddInt32(&s.consoles, -1)
	name := r.PathValue("name")
	conn, err := s.src.VNCDial(s.actx(r, sess), name)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	ws, err := wsock.Upgrade(w, r, []string{"binary"})
	if err != nil {
		conn.Close()
		return
	}
	s.log.Printf("vnc console %s opened by %q from %s", name, sess.User, clientIP(r))
	wsock.Bridge(r.Context(), ws, conn, s.sessionAlive(sess))
	s.log.Printf("vnc console %s closed", name)
}

// handleSerial connects the browser terminal to `virsh console` through the helper, which audits the opening.
func (s *Server) handleSerial(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !s.consoleGate(w, r) {
		return
	}
	defer atomic.AddInt32(&s.consoles, -1)
	name := r.PathValue("name")
	rw, err := s.src.VMSerial(s.actx(r, sess), name)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	ws, err := wsock.Upgrade(w, r, nil)
	if err != nil {
		rw.Close()
		return
	}
	s.log.Printf("serial console %s opened by %q from %s", name, sess.User, clientIP(r))
	wsock.Bridge(r.Context(), ws, rw, s.sessionAlive(sess))
	s.log.Printf("serial console %s closed", name)
}

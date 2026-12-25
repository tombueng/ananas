package server

// Setup checklist (GET /api/getting-started).

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/backup"
	"nasportal/internal/gettingstarted"
	"nasportal/internal/model"
)

// setupTTL: results of the shared checks are reused this long.
const setupTTL = 5 * time.Minute

type setupCache struct {
	mu      sync.Mutex
	at      time.Time
	results map[string]model.SetupCheck
	checked map[string]int64
	hidden  *gettingstarted.Hidden
}

func (s *Server) v051Routes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/getting-started", a(s.handleSetup))
	mux.HandleFunc("POST /api/getting-started/{id}/hide", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.setSetupHidden(w, r, sess, true)
	}))
	mux.HandleFunc("POST /api/getting-started/{id}/show", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.setSetupHidden(w, r, sess, false)
	}))
}

func (s *Server) setupHidden() *gettingstarted.Hidden {
	c := &s.setup
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hidden == nil {
		path := ""
		if s.cfg.Server.StateDir != "" {
			path = stateFile(s.cfg.Server.StateDir, "getting-started.json", "einrichtung.json")
		}
		c.hidden = &gettingstarted.Hidden{Path: path}
	}
	return c.hidden
}

// sharedChecks returns the cached results of all checks that are the same for every user.
func (s *Server) sharedChecks(ctx context.Context, fresh bool) (map[string]model.SetupCheck, map[string]int64) {
	c := &s.setup
	c.mu.Lock()
	if !fresh && c.results != nil && time.Since(c.at) < setupTTL {
		res, chk := c.results, c.checked
		c.mu.Unlock()
		return res, chk
	}
	c.mu.Unlock()

	now := time.Now()
	res := map[string]model.SetupCheck{}
	var mu sync.Mutex
	set := func(id string, r model.SetupCheck) { mu.Lock(); res[id] = r; mu.Unlock() }
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { // root-only checks in the helper (each ≤ 3 s, in parallel)
		defer wg.Done()
		hctx, cancel := context.WithTimeout(ctx, gettingstarted.Timeout+2*time.Second)
		defer cancel()
		m, err := s.src.SetupChecks(hctx)
		for _, id := range []string{"notifications", "dockge", "arcane", "certificate", "ha_backup"} {
			if r, ok := m[id]; ok && err == nil {
				set(id, r)
			} else {
				set(id, model.SetupCheck{Unknown: true, Hint: "Root-Helfer nicht erreichbar", HintEN: "root helper not reachable"})
			}
		}
	}()
	go func() {
		defer wg.Done()
		if m, ok := s.src.(interface{ MockImmich() model.SetupCheck }); ok && s.src.Mock() {
			set("immich", m.MockImmich())
			return
		}
		set("immich", gettingstarted.WithTimeout(ctx, func(ctx context.Context) model.SetupCheck {
			return gettingstarted.Immich(ctx, &http.Client{Timeout: gettingstarted.Timeout}, s.cfg.GettingStarted.ImmichURL)
		}))
	}()
	set("snapshots", gettingstarted.WithTimeout(ctx, func(ctx context.Context) model.SetupCheck {
		return gettingstarted.Snapshots(s.src.Snapshots(ctx))
	}))
	set("offsite_backup", s.outsideCheck(ctx))
	wg.Wait()
	checked := map[string]int64{}
	for id := range res {
		checked[id] = now.Unix()
	}
	c.mu.Lock()
	c.results, c.checked, c.at = res, checked, now
	c.mu.Unlock()
	return res, checked
}

// linkHost is the host name the browser used, ready for "{host}".
func linkHost(r *http.Request) string {
	h := r.Host
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	h = strings.Trim(h, "[]")
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	ctx := s.actx(r, sess)
	shared, checked := s.sharedChecks(ctx, r.URL.Query().Get("fresh") == "1")
	res := make(map[string]model.SetupCheck, len(shared)+1)
	for k, v := range shared {
		res[k] = v
	}
	chk := make(map[string]int64, len(checked)+1)
	for k, v := range checked {
		chk[k] = v
	}
	// the second factor is per user and always current
	st, err := s.src.TOTPStatus(ctx, sess.User)
	switch {
	case err != nil:
		res["totp"] = model.SetupCheck{Unknown: true, Hint: "nicht prüfbar", HintEN: "cannot check"}
	case st.Enabled:
		res["totp"] = model.SetupCheck{Done: true}
	default:
		res["totp"] = model.SetupCheck{Hint: "Für dein Konto nicht eingeschaltet", HintEN: "Not enabled for your account"}
	}
	chk["totp"] = time.Now().Unix()
	writeJSON(w, http.StatusOK, gettingstarted.Build(res, chk, s.setupHidden().For(sess.User), s.cfg.GettingStarted.Links,
		s.cfg.GettingStarted.Off, linkHost(r)))
}

func (s *Server) setSetupHidden(w http.ResponseWriter, r *http.Request, sess auth.Session, hide bool) {
	id := r.PathValue("id")
	if !gettingstarted.Known(id) {
		writeErr(w, http.StatusNotFound, "notfound", "unknown checklist point")
		return
	}
	if err := s.setupHidden().Set(sess.User, id, hide); err != nil {
		s.log.Printf("einrichtung: %v", err)
	}
	s.result(w, nil, nil)
}

// outsideCheck: the off-site backup counts as set up when a history-service job has completed once; without that service the check keeps waiting.
func (s *Server) outsideCheck(ctx context.Context) model.SetupCheck {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := s.src.Chronik(ctx, http.MethodGet, "backups", nil, nil)
	if err != nil || resp.Status != http.StatusOK {
		return gettingstarted.Send(backup.SendNote())
	}
	var d struct {
		Jobs []struct {
			LastSuccess int64 `json:"last_success"`
		} `json:"jobs"`
	}
	if json.Unmarshal(resp.Body, &d) != nil || len(d.Jobs) == 0 {
		return gettingstarted.Send(backup.SendNote())
	}
	for _, a := range d.Jobs {
		if a.LastSuccess > 0 {
			return model.SetupCheck{Done: true}
		}
	}
	return model.SetupCheck{Hint: "die erste Sicherung läuft noch", HintEN: "the first backup is still running"}
}

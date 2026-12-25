package server

// Container image updates, energy schedules and network settings with automatic rollback.

import (
	"net"
	"net/http"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) v042Routes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/updates/images", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		writeJSON(w, http.StatusOK, s.src.ImageUpdates(s.actx(r, sess)))
	}))
	mux.HandleFunc("POST /api/updates/images/check", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		writeJSON(w, http.StatusOK, s.src.ImageUpdatesCheck(s.actx(r, sess)))
	}))

	mux.HandleFunc("GET /api/power-schedules", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		e, err := s.src.EnergyList(s.actx(r, sess))
		s.result(w, e, err)
	}))
	mux.HandleFunc("POST /api/power-schedules/check", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			Calendar string `json:"calendar"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		c, err := s.src.EnergyCheck(s.actx(r, sess), b.Calendar)
		s.result(w, c, err)
	}))
	mux.HandleFunc("POST /api/power-schedules", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			Action   string `json:"action"`
			Calendar string `json:"calendar"`
			Label    string `json:"label"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		sc, err := s.src.EnergyCreate(s.actx(r, sess), b.Action, b.Calendar, b.Label)
		s.result(w, sc, err)
	}))
	mux.HandleFunc("POST /api/power-schedules/{id}/delete", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.result(w, nil, s.src.EnergyDelete(s.actx(r, sess), r.PathValue("id")))
	}))

	mux.HandleFunc("GET /api/network/settings", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		c, err := s.src.NetStatus(s.actx(r, sess))
		s.result(w, c, err)
	}))
	mux.HandleFunc("POST /api/network/preview", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var ns model.NetSettings
		if !readJSON(w, r, &ns) {
			return
		}
		pv, err := s.src.NetPreview(s.actx(r, sess), ns)
		if err == nil && pv.AddressChange {
			pv.NewURL = s.portalURL(pv.Settings)
		}
		s.result(w, pv, err)
	}))
	mux.HandleFunc("POST /api/network/apply", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var ns model.NetSettings
		if !readJSON(w, r, &ns) {
			return
		}
		res, err := s.src.NetApply(s.actx(r, sess), ns)
		if err == nil {
			res.ConfirmURL = s.portalURL(res.Pending.Settings)
		}
		s.result(w, res, err)
	}))
	mux.HandleFunc("POST /api/network/revert", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			ID string `json:"id"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		s.result(w, nil, s.src.NetRevert(s.actx(r, sess), b.ID))
	}))
	// no session: the browser comes from the new address and has no cookie yet; the one-time token authorises it
	mux.HandleFunc("POST /api/network/confirm", s.handleNetConfirm)
}

// portalURL is the portal address after a static change ("" for DHCP).
func (s *Server) portalURL(ns model.NetSettings) string {
	if ns.Mode != "static" {
		return ""
	}
	ip, _, _ := strings.Cut(ns.Address, "/")
	if s.cfg.Server.HTTPS != "" {
		return "https://" + net.JoinHostPort(ip, config.ListenPort(s.cfg.Server.HTTPS)) + "/"
	}
	return "http://" + net.JoinHostPort(ip, config.ListenPort(s.cfg.Server.HTTP)) + "/"
}

func (s *Server) handleNetConfirm(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "csrf", "cross-site request refused")
		return
	}
	var b struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	ip := clientIP(r)
	if ok, wait := s.ipLimit.Attempt("ip:" + ipKey(ip)); !ok {
		s.writeRateLimit(w, int(wait.Seconds())+1)
		return
	}
	local := ""
	if addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		local, _, _ = net.SplitHostPort(addr.String())
	}
	ctx := priv.WithActor(r.Context(), model.Actor{User: "netzwerk-bestaetigung", IP: ip})
	err := s.src.NetConfirm(ctx, b.ID, b.Token, local)
	if model.KindOf(err) == model.KindDenied {
		time.Sleep(400 * time.Millisecond)
	} else if err == nil {
		s.ipLimit.Reset("ip:" + ipKey(ip))
	}
	s.result(w, nil, err)
}

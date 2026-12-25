package server

// App gateway (nginx in front of apps and VMs), see package gateway. Routes under /api/gateway:
// services, defaults, preview, vm-targets, import, direct-block.

import (
	"net/http"

	"nasportal/internal/auth"
	"nasportal/internal/gateway"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

func (s *Server) gatewayBackend(w http.ResponseWriter) (priv.GatewayBackend, bool) {
	be, ok := s.src.(priv.GatewayBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the gateway is not available in this setup")
	}
	return be, ok
}

func (s *Server) gatewayRoutes(mux muxer) {
	a := s.authed
	mux.HandleFunc("GET /api/gateway", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			st, err := be.GatewayState(s.actx(r, sess))
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("POST /api/gateway/services", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.gatewayBackend(w)
		if !ok {
			return
		}
		var b priv.GatewayApplyArgs
		if !readJSON(w, r, &b) {
			return
		}
		st, err := be.GatewayApply(s.actx(r, sess), b)
		s.result(w, st, err)
	}))
	mux.HandleFunc("POST /api/gateway/services/{id}/remove", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			if !gateway.ValidID(r.PathValue("id")) {
				writeErr(w, http.StatusBadRequest, "invalid", "invalid service id")
				return
			}
			st, err := be.GatewayRemove(s.actx(r, sess), r.PathValue("id"))
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("POST /api/gateway/services/{id}/test", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			if !gateway.ValidID(r.PathValue("id")) {
				writeErr(w, http.StatusBadRequest, "invalid", "invalid service id")
				return
			}
			c, err := be.GatewayTest(s.actx(r, sess), r.PathValue("id"))
			s.result(w, map[string]any{"checks": c}, err)
		}
	}))
	mux.HandleFunc("POST /api/gateway/preview", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.gatewayBackend(w)
		if !ok {
			return
		}
		var b struct {
			Service gateway.Service `json:"service"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		txt, err := be.GatewayPreview(s.actx(r, sess), b.Service)
		s.result(w, map[string]string{"config": txt}, err)
	}))
	mux.HandleFunc("POST /api/gateway/defaults", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		be, ok := s.gatewayBackend(w)
		if !ok {
			return
		}
		var b struct {
			Defaults gateway.Defaults `json:"defaults"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		st, err := be.GatewayDefaults(s.actx(r, sess), b.Defaults)
		s.result(w, st, err)
	}))
	mux.HandleFunc("GET /api/gateway/vm-targets", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			t, err := be.GatewayVMTargets(s.actx(r, sess))
			s.result(w, map[string]any{"vms": t}, err)
		}
	}))
	mux.HandleFunc("GET /api/gateway/import", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			c, err := be.GatewayImport(s.actx(r, sess))
			s.result(w, map[string]any{"candidates": c}, err)
		}
	}))
	mux.HandleFunc("GET /api/gateway/direct-block", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			st, err := be.GatewayDirect(s.actx(r, sess), "preview")
			s.result(w, st, err)
		}
	}))
	mux.HandleFunc("POST /api/gateway/direct-block/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if be, ok := s.gatewayBackend(w); ok {
			act := r.PathValue("action")
			if act != "apply" && act != "confirm" && act != "revert" {
				writeErr(w, http.StatusBadRequest, "invalid", "action must be apply, confirm or revert")
				return
			}
			st, err := be.GatewayDirect(s.actx(r, sess), act)
			s.result(w, st, err)
		}
	}))
}

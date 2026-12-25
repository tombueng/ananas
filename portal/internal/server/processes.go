package server

import (
	"context"
	"net/http"
	"strconv"
	"sync"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/processes"
)

var (
	processReader     *processes.Reader
	processReaderOnce sync.Once
)

func (s *Server) processesRoutes(mux muxer) {
	mux.HandleFunc("GET /api/processes", s.authed(s.handleProcesses))
	mux.HandleFunc("GET /api/processes/{pid}", s.authed(s.handleProcessDetail))
	mux.HandleFunc("POST /api/processes/{pid}/signal", s.authed(s.handleProcessSignal))
	mux.HandleFunc("POST /api/processes/{pid}/nice", s.authed(s.handleProcessNice))
	mux.HandleFunc("POST /api/processes/unit", s.authed(s.handleProcessUnit))
}

// processDemo is implemented by the demo source (mock mode).
type processDemo interface {
	ProcessesDemo(lang string, gen uint64) processes.Response
}

// handleProcessNice changes the priority of a process (admins, audited).
func (s *Server) handleProcessNice(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !s.onlyAdmin(w, sess) {
		return
	}
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid", "invalid process id")
		return
	}
	var b struct {
		Name string `json:"name"`
		Nice int    `json:"nice"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	pb, ok := s.src.(priv.ProcessBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "priorities cannot be changed in this setup")
		return
	}
	if err := pb.ProcessNice(s.actx(r, sess), priv.ProcessArgs{PID: pid, Name: b.Name, Nice: b.Nice}); err != nil {
		s.writeModelErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleProcessUnit restarts or stops a systemd service (admins, audited; critical units need "extra": true).
func (s *Server) handleProcessUnit(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !s.onlyAdmin(w, sess) {
		return
	}
	var b struct {
		Unit   string `json:"unit"`
		Action string `json:"action"`
		Extra  bool   `json:"extra"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	pb, ok := s.src.(priv.ProcessBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "services cannot be managed in this setup")
		return
	}
	if err := pb.ProcessUnit(s.actx(r, sess), priv.ProcessArgs{Unit: b.Unit, Action: b.Action, Extra: b.Extra}); err != nil {
		s.writeModelErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleProcessDetail returns details of one process; open files and connections are admin-only.
func (s *Server) handleProcessDetail(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	w.Header().Set("Cache-Control", "no-store")
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid", "invalid process id")
		return
	}
	var d processes.Detail
	if pb, ok := s.src.(priv.ProcessBackend); ok {
		d, err = pb.ProcessDetail(r.Context(), pid)
		if err != nil && !s.src.Mock() {
			var found bool
			if d, found = processes.LiesDetail("/proc", pid); found {
				err = nil
			}
		}
	} else {
		var found bool
		if d, found = processes.LiesDetail("/proc", pid); !found {
			err = model.Errorf(model.KindNotFound, "process %d is no longer running", pid)
		}
	}
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	if !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
		d.Files, d.Connections, d.Restricted = nil, nil, true
	}
	writeJSON(w, http.StatusOK, d)
}

// handleProcessSignal ends a process (root helper, admins only, audited).
func (s *Server) handleProcessSignal(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	if !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
		writeErr(w, http.StatusForbidden, "denied", "administrators only")
		return
	}
	pid, err := strconv.Atoi(r.PathValue("pid"))
	if err != nil || pid <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid", "invalid process id")
		return
	}
	var b struct {
		Name   string `json:"name"`
		Signal string `json:"signal"`
	}
	if !readJSON(w, r, &b) {
		return
	}
	pb, ok := s.src.(priv.ProcessBackend)
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, "unavailable", "processes cannot be ended in this setup")
		return
	}
	if err := pb.ProcessSignal(s.actx(r, sess), priv.ProcessArgs{PID: pid, Name: b.Name, Signal: b.Signal}); err != nil {
		s.writeModelErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleProcesses returns the process list and system figures (read-only); ?gen=N: only what is new since that generation.
func (s *Server) handleProcesses(w http.ResponseWriter, r *http.Request, _ auth.Session) {
	w.Header().Set("Cache-Control", "no-store")
	lang := "de"
	if r.URL.Query().Get("lang") == "en" {
		lang = "en"
	}
	gen, _ := strconv.ParseUint(r.URL.Query().Get("gen"), 10, 64)
	if d, ok := s.src.(processDemo); ok && s.src.Mock() {
		writeJSON(w, http.StatusOK, d.ProcessesDemo(lang, gen))
		return
	}
	processReaderOnce.Do(func() {
		l := processes.NewReader()
		l.Container = func() []model.Container { return s.src.Containers(context.Background()).Containers }
		if pb, ok := s.src.(priv.ProcessBackend); ok {
			l.IOSource = pb.ProcessIO
		}
		processReader = l
	})
	writeJSON(w, http.StatusOK, processReader.Lies(r.Context(), lang, gen))
}

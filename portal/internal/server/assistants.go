package server

// HTTP endpoints of the guided assistants (certificates, port forwardings, backup partner) and the initial
// setup. Everyone may read, only admin_groups may change (CSRF/origin by authed()); the root helper audits.

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// Progress of the initial setup per server (file in state_dir, demo: memory)
var (
	firstMu  sync.Mutex
	firstMap = map[*Server]*assistants.Memory{}
)

// ErsteinrichtungFile is the initial-setup progress file in server.state_dir.
const InitialSetupFile = "initial-setup.json"

func (s *Server) firstMemory() *assistants.Memory {
	firstMu.Lock()
	defer firstMu.Unlock()
	sp, ok := firstMap[s]
	if !ok {
		sp = &assistants.Memory{}
		if !s.src.Mock() && s.cfg.Server.StateDir != "" {
			sp.Path = stateFile(s.cfg.Server.StateDir, InitialSetupFile, "ersteinrichtung.json")
		}
		firstMap[s] = sp
	}
	return sp
}

func (s *Server) assist(w http.ResponseWriter) (assistants.Source, bool) {
	q, ok := s.src.(interface{ Assistants() assistants.Source })
	if !ok {
		writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "assistants are not available")
		return nil, false
	}
	return q.Assistants(), true
}

// onlyAdmin: writing endpoints only for members of admin_groups.
func (s *Server) onlyAdmin(w http.ResponseWriter, sess auth.Session) bool {
	if !auth.InAnyGroup(sess.Groups, s.cfg.Auth.AdminGroups) {
		writeErr(w, http.StatusForbidden, string(model.KindDenied), "administrators only")
		return false
	}
	return true
}

type assistHandler func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source)

// read/write: fetch the source; write additionally requires admin rights.
func (s *Server) read(h assistHandler) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if q, ok := s.assist(w); ok {
			h(w, r, sess, q)
		}
	})
}

func (s *Server) write(h assistHandler) http.HandlerFunc {
	return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.onlyAdmin(w, sess) {
			return
		}
		if q, ok := s.assist(w); ok {
			h(w, r, sess, q)
		}
	})
}

type certBody struct {
	Certificate string `json:"certificate"`
	Key         string `json:"key"`
}

func (s *Server) assistantsRoutes(mux muxer) {
	mux.HandleFunc("GET /api/assistants/certificates", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		u, err := q.Certificates(s.actx(r, sess))
		s.result(w, u, err)
	}))
	mux.HandleFunc("POST /api/assistants/certificates/renew", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b struct {
			Name    string `json:"name"`
			Enforce bool   `json:"enforce"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if !assistants.ValidLEName(b.Name) {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "invalid certificate name")
			return
		}
		ref, err := q.CertificateRenew(s.actx(r, sess), b.Name, b.Enforce)
		s.result(w, ref, err)
	}))
	mux.HandleFunc("POST /api/assistants/certificates/check", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b certBody
		if !readJSON(w, r, &b) {
			return
		}
		writeJSON(w, http.StatusOK, assistants.CheckCertificate(b.Certificate, b.Key, r.Host, nil, time.Now()))
	}))
	mux.HandleFunc("POST /api/assistants/certificates/install", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b certBody
		if !readJSON(w, r, &b) {
			return
		}
		p := assistants.CheckCertificate(b.Certificate, b.Key, r.Host, nil, time.Now())
		if !p.OK {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "certificate rejected", "code": string(model.KindInvalid), "check": p})
			return
		}
		res, err := q.CertificateInstall(s.actx(r, sess), b.Certificate, b.Key)
		if err == nil {
			s.log.Printf("certificate %s installed as portal certificate by %s", p.Certificate.Fingerprint, sess.User)
		}
		s.result(w, res, err)
	}))
	mux.HandleFunc("POST /api/assistants/certificates/watch", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b struct {
			Files []string `json:"files"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if len(b.Files) == 0 || len(b.Files) > 64 {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "choose between 1 and 64 files")
			return
		}
		ctx := s.actx(r, sess)
		if err := q.CertificatesWatch(ctx, b.Files); err != nil {
			s.writeModelErr(w, err)
			return
		}
		u, err := q.Certificates(ctx)
		s.result(w, u, err)
	}))
	// Demo: sample chain for trying out the upload (--mock only)
	mux.HandleFunc("GET /api/assistants/certificates/example", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		if !s.src.Mock() {
			writeErr(w, http.StatusNotFound, string(model.KindNotFound), "only in demo mode")
			return
		}
		host := onlyHost(r.Host)
		if host == "" {
			host = "localhost"
		}
		now := time.Now()
		k, err := assistants.NewTestChain([]string{host}, now.Add(-time.Hour), now.Add(397*24*time.Hour))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"certificate": string(k.CertPEM) + string(k.CAPEM), "key": string(k.KeyPEM)})
	}))
	mux.HandleFunc("GET /api/assistants/dns", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		name := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("name")))
		target := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("target")))
		if !assistants.ValidName(name) || (target != "" && !assistants.ValidName(target)) {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "invalid DNS name")
			return
		}
		writeJSON(w, http.StatusOK, q.DNSCheck(r.Context(), name, target))
	}))

	mux.HandleFunc("GET /api/assistants/port-forwards", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		writeJSON(w, http.StatusOK, q.PortForwards(r.Context()))
	}))
	mux.HandleFunc("GET /api/assistants/port-forwards/managed", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		writeJSON(w, http.StatusOK, q.PortForwardsManaged(r.Context()))
	}))
	mux.HandleFunc("POST /api/assistants/port-forwards/switch", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b assistants.SwitchRequest
		if !readJSON(w, r, &b) {
			return
		}
		o, err := q.PortForwardSwitch(s.actx(r, sess), b)
		if err == nil {
			s.log.Printf("port forward %s switched by %s", b.Name, sess.User)
		}
		s.portForwardResult(w, o, err)
	}))
	mux.HandleFunc("POST /api/assistants/port-forwards/renew", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b struct {
			Name string `json:"name"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		o, err := q.PortForwardRenew(s.actx(r, sess), b.Name)
		if err == nil {
			s.log.Printf("port forward %s renewed by %s", b.Name, sess.User)
		}
		s.portForwardResult(w, o, err)
	}))
	mux.HandleFunc("GET /api/assistants/backup-partner", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		p, err := q.BackupPartner(s.actx(r, sess))
		s.result(w, p, err)
	}))

	mux.HandleFunc("GET /api/initial-setup", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		writeJSON(w, http.StatusOK, map[string]any{"progress": s.firstMemory().Lies(), "steps": assistants.Steps,
			"values": q.Settings(r.Context()), "mock": s.src.Mock()})
	}))
	mux.HandleFunc("GET /api/initial-setup/timezones", s.read(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		writeJSON(w, http.StatusOK, map[string]any{"zones": q.Timezones(r.Context())})
	}))
	mux.HandleFunc("POST /api/initial-setup/step", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		var b struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		f, err := s.firstMemory().Set(b.Step, b.Status, sess.User, time.Now())
		if err != nil {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"progress": f})
	}))
	mux.HandleFunc("POST /api/initial-setup/cancel", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		f, err := s.firstMemory().Cancel(time.Now())
		s.result(w, map[string]any{"progress": f}, err)
	}))
	mux.HandleFunc("POST /api/initial-setup/reset", s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
		f, err := s.firstMemory().Reset()
		s.result(w, map[string]any{"progress": f}, err)
	}))
	set := func(step string, do func(r *http.Request, sess auth.Session, q assistants.Source, value string) (any, error)) http.HandlerFunc {
		return s.write(func(w http.ResponseWriter, r *http.Request, sess auth.Session, q assistants.Source) {
			var b struct {
				Value string `json:"value"`
			}
			if !readJSON(w, r, &b) {
				return
			}
			res, err := do(r, sess, q, b.Value)
			if err != nil {
				s.writeModelErr(w, err)
				return
			}
			f, _ := s.firstMemory().Set(step, "done", sess.User, time.Now())
			writeJSON(w, http.StatusOK, map[string]any{"result": res, "progress": f, "values": q.Settings(r.Context())})
		})
	}
	mux.HandleFunc("POST /api/initial-setup/name", set("name", func(r *http.Request, sess auth.Session, q assistants.Source, v string) (any, error) {
		return q.UISet(s.actx(r, sess), "title", strings.TrimSpace(v))
	}))
	mux.HandleFunc("POST /api/initial-setup/language", set("language", func(r *http.Request, sess auth.Session, q assistants.Source, v string) (any, error) {
		return q.UISet(s.actx(r, sess), "language", v)
	}))
	mux.HandleFunc("POST /api/initial-setup/timezone", set("timezone", func(r *http.Request, sess auth.Session, q assistants.Source, v string) (any, error) {
		return nil, q.TimezoneSet(s.actx(r, sess), v)
	}))
	mux.HandleFunc("POST /api/initial-setup/restart", set("restart", func(r *http.Request, sess auth.Session, q assistants.Source, v string) (any, error) {
		return nil, q.RestartTimeSet(s.actx(r, sess), v)
	}))
}

// hostOnly: host without port and brackets.
func onlyHost(h string) string {
	if x, _, err := net.SplitHostPort(h); err == nil {
		h = x
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

// portForwardResult maps the errors of the forward manager to HTTP codes.
func (s *Server) portForwardResult(w http.ResponseWriter, o assistants.ManagedOverview, err error) {
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, o)
	case errors.Is(err, assistants.ErrUnknown):
		writeErr(w, http.StatusNotFound, string(model.KindNotFound), err.Error())
	case errors.Is(err, assistants.ErrDisabled):
		writeErr(w, http.StatusConflict, string(model.KindUnavailable), err.Error())
	case errors.Is(err, assistants.ErrBadUntil):
		writeErr(w, http.StatusBadRequest, string(model.KindInvalid), err.Error())
	case errors.Is(err, assistants.ErrConflict), errors.Is(err, assistants.ErrExpired), errors.Is(err, assistants.ErrNotWanted), errors.Is(err, assistants.ErrNoOwnIP):
		writeErr(w, http.StatusConflict, string(model.KindConflict), err.Error())
	default:
		writeErr(w, http.StatusBadGateway, string(model.KindUnavailable), err.Error())
	}
}

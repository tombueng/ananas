package server

// HTTP endpoints of the administration functions. All POST routes go through authed() (session, CSRF,
// same-origin); the acting user travels with the context to the root helper, which validates again and
// writes the audit log.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

func (s *Server) actx(r *http.Request, sess auth.Session) context.Context {
	// the actor carries the tenant (and "acting as") for the audit log
	return priv.WithActor(r.Context(), tenant.FromContext(r.Context()).Actor(model.Actor{User: sess.User, IP: clientIP(r)}))
}

func (s *Server) result(w http.ResponseWriter, v any, err error) {
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	if v == nil {
		v = map[string]bool{"ok": true}
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) adminRoutes(mux muxer) {
	a := s.authed
	// change log and jobs
	mux.HandleFunc("GET /api/audit", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		n, _ := strconv.Atoi(r.URL.Query().Get("lines"))
		e, err := s.src.AuditTail(s.actx(r, sess), n)
		s.result(w, map[string]any{"entries": e}, err)
	}))
	mux.HandleFunc("GET /api/jobs", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		l, err := s.src.JobList(s.actx(r, sess))
		if l == nil {
			l = []model.JobInfo{}
		}
		s.result(w, map[string]any{"jobs": l}, err)
	}))
	mux.HandleFunc("GET /api/jobs/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		o, err := s.src.JobGet(s.actx(r, sess), r.PathValue("id"), from)
		s.result(w, o, err)
	}))
	mux.HandleFunc("GET /api/jobs/{id}/events", a(s.handleJobEvents))

	// accounts
	mux.HandleFunc("GET /api/accounts", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		acc, err := s.src.Accounts(s.actx(r, sess))
		acc.Me = sess.User
		s.result(w, acc, err)
	}))
	mux.HandleFunc("POST /api/accounts/users", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var nu model.NewUser
		if !readJSON(w, r, &nu) {
			return
		}
		s.result(w, nil, s.src.UserCreate(s.actx(r, sess), nu))
	}))
	mux.HandleFunc("POST /api/accounts/users/{name}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		ctx, name := s.actx(r, sess), r.PathValue("name")
		// sessions end at once when an account loses access (a password change keeps only the session that
		// made it); the same events end the trust of the user's devices
		actor := model.Actor{User: sess.User, IP: clientIP(r)}
		switch r.PathValue("action") {
		case "password":
			err := s.src.UserPassword(ctx, name, b.Password)
			if err == nil {
				s.endSessions(name, sess.Token, "password changed")
				s.revokeDevices(ctx, actor, name, "Passwort geändert")
				s.syncTrustCookie(w, r)
			}
			s.result(w, nil, err)
		case "lock":
			err := s.src.UserLock(ctx, name, b.Lock)
			if err == nil && b.Lock {
				s.endSessions(name, "", "account locked")
				s.revokeDevices(ctx, actor, name, "Konto gesperrt")
			}
			s.result(w, nil, err)
		case "groups":
			err := s.src.UserGroups(ctx, name, b.Groups)
			if err == nil {
				if auth.InAnyGroup(b.Groups, s.cfg.Auth.AdminGroups) {
					s.forgetAccount(name) // groups are re-read on the next request
				} else {
					s.endSessions(name, "", "admin rights removed")
					s.revokeDevices(ctx, actor, name, "nicht mehr in admin_groups")
				}
			}
			s.result(w, nil, err)
		case "ssh":
			s.result(w, nil, s.src.UserSSH(ctx, name, b.SSH))
		case "delete":
			ref, err := s.src.UserDelete(ctx, name, b.DeleteHome, b.Confirm)
			if err == nil {
				s.endSessions(name, "", "account deleted")
				s.revokeDevices(ctx, actor, name, "Konto gelöscht")
			}
			s.result(w, ref, err)
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))
	mux.HandleFunc("POST /api/accounts/groups", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		s.result(w, nil, s.src.GroupCreate(s.actx(r, sess), b.Name))
	}))
	mux.HandleFunc("POST /api/accounts/groups/{name}/delete", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.result(w, nil, s.src.GroupDelete(s.actx(r, sess), r.PathValue("name")))
	}))

	// shares
	mux.HandleFunc("GET /api/shares/manage", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		st, err := s.src.SambaManageStatus(s.actx(r, sess))
		s.result(w, st, err)
	}))
	mux.HandleFunc("POST /api/shares/migrate", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.result(w, nil, s.src.SambaMigrate(s.actx(r, sess)))
	}))
	mux.HandleFunc("POST /api/shares/create", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		if b.Spec == nil {
			writeErr(w, http.StatusBadRequest, "invalid", "missing spec")
			return
		}
		s.result(w, nil, s.src.ShareCreate(s.actx(r, sess), *b.Spec, b.ACL))
	}))
	mux.HandleFunc("GET /api/shares/{name}/acl", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		acl, err := s.src.ShareACL(s.actx(r, sess), r.PathValue("name"))
		s.result(w, acl, err)
	}))
	mux.HandleFunc("POST /api/shares/{name}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		ctx, name := s.actx(r, sess), r.PathValue("name")
		switch r.PathValue("action") {
		case "update":
			if b.Spec == nil || b.Spec.Name != name {
				writeErr(w, http.StatusBadRequest, "invalid", "spec.name must match the share")
				return
			}
			s.result(w, nil, s.src.ShareUpdate(ctx, *b.Spec))
		case "preview":
			if b.Spec == nil || b.Spec.Name != name {
				writeErr(w, http.StatusBadRequest, "invalid", "spec.name must match the share")
				return
			}
			pv, err := s.src.SharePreview(ctx, *b.Spec)
			s.result(w, pv, err)
		case "acl":
			ref, err := s.src.ShareSetACL(ctx, name, b.ACL, b.Recursive)
			s.result(w, ref, err)
		case "remove":
			s.result(w, nil, s.src.ShareRemove(ctx, name))
		case "delete-data":
			s.result(w, nil, s.src.ShareDeleteData(ctx, name, b.Confirm))
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))

	// snapshots
	mux.HandleFunc("GET /api/snapshots/browse", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		q := r.URL.Query()
		l, err := s.src.SnapshotBrowse(s.actx(r, sess), q.Get("snapshot"), q.Get("path"))
		s.result(w, l, err)
	}))
	mux.HandleFunc("POST /api/snapshots/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		ctx := s.actx(r, sess)
		switch r.PathValue("action") {
		case "restore":
			ref, err := s.src.SnapshotRestore(ctx, b.Snapshot, b.Path)
			s.result(w, ref, err)
		case "create":
			ref, err := s.src.SnapshotCreate(ctx, b.Name)
			s.result(w, ref, err)
		case "btrbk":
			ref, err := s.src.SnapshotBtrbk(ctx)
			s.result(w, ref, err)
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))

	// system
	mux.HandleFunc("GET /api/system/settings", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		writeJSON(w, http.StatusOK, map[string]any{"reboot": s.src.RebootSettings(r.Context())})
	}))
	mux.HandleFunc("POST /api/system/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		ctx := s.actx(r, sess)
		switch r.PathValue("action") {
		case "upgrade":
			ref, err := s.src.SystemUpgrade(ctx)
			s.result(w, ref, err)
		case "power":
			s.result(w, nil, s.src.SystemPower(ctx, b.Action))
		case "reboot-time":
			s.result(w, nil, s.src.RebootTimeSet(ctx, b.Time))
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))

	// tasks
	mux.HandleFunc("GET /api/tasks", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		t, err := s.src.Tasks(r.Context())
		if t == nil {
			t = []model.Task{}
		}
		s.result(w, map[string]any{"tasks": t}, err)
	}))
	mux.HandleFunc("POST /api/tasks/{timer}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		s.result(w, nil, s.src.TaskAction(s.actx(r, sess), r.PathValue("timer"), r.PathValue("action")))
	}))

	// storage maintenance
	mux.HandleFunc("POST /api/storage/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b priv.Args
		if !readJSON(w, r, &b) {
			return
		}
		ctx := s.actx(r, sess)
		switch r.PathValue("action") {
		case "scrub":
			s.result(w, nil, s.src.ScrubAction(ctx, b.Mount, b.Action))
		case "smart-test":
			s.result(w, nil, s.src.SmartTest(ctx, b.Device, b.Kind))
		case "fstrim":
			ref, err := s.src.Fstrim(ctx)
			s.result(w, ref, err)
		default:
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
		}
	}))

	// compose stacks
	mux.HandleFunc("GET /api/stacks", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		st, loose, err := s.src.Stacks(s.actx(r, sess))
		if st == nil {
			st = []model.Stack{}
		}
		if err != nil && model.KindOf(err) != model.KindUnavailable {
			s.writeModelErr(w, err)
			return
		}
		out := map[string]any{"available": err == nil, "stacks": st, "loose": loose}
		if err != nil {
			out["error"] = err.Error()
		}
		writeJSON(w, http.StatusOK, out)
	}))
	mux.HandleFunc("POST /api/stacks/{name}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		ref, err := s.src.StackAction(s.actx(r, sess), r.PathValue("name"), r.PathValue("action"))
		s.result(w, ref, err)
	}))
}

// handleJobEvents streams job output as SSE: "lines" (new output), "job" (state), "done".
func (s *Server) handleJobEvents(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	id := r.PathValue("id")
	ctx := s.actx(r, sess)
	first, err := s.src.JobGet(ctx, id, 0)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(ev string, v any) bool {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev, b); err != nil {
			return false
		}
		rc.Flush()
		return true
	}
	out := first
	for {
		if len(out.Lines) > 0 && !send("lines", map[string]any{"from": out.From, "lines": out.Lines}) {
			return
		}
		if !send("job", out.Job) {
			return
		}
		next := out.From + len(out.Lines)
		if out.Job.State != "running" && len(out.Lines) == 0 {
			send("done", out.Job)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
		if out, err = s.src.JobGet(ctx, id, next); err != nil {
			send("done", map[string]string{"error": err.Error()})
			return
		}
	}
}

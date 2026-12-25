package server

// Websites (internal/hosting). Off unless [hosting] enabled = true, then every route answers 404. The tenant
// comes from the Scope, never from the body; the root helper re-checks rights, a foreign site answers 404.

import (
	"net/http"
	"strconv"

	"nasportal/internal/auth"
	"nasportal/internal/hosting"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/tenant"
)

// hostingOn: switched on and Docker exists.
func (s *Server) hostingOn() bool {
	return s.cfg.Hosting.Enabled && s.capabilities()["docker"]
}

func (s *Server) hostingRoutes(mux muxer) {
	a := s.authed
	be := func(w http.ResponseWriter, r *http.Request) (priv.HostingBackend, bool) {
		if !s.hostingOn() {
			writeErr(w, http.StatusNotFound, "notfound", "not found")
			return nil, false
		}
		if err := tenant.FromContext(r.Context()).RequirePermission(tenant.PermHosting); err != nil {
			s.writeModelErr(w, err)
			return nil, false
		}
		b, ok := s.src.(priv.HostingBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "websites are not available in this setup")
		}
		return b, ok
	}
	// change runs one change and answers with the job.
	change := func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.HostingBackend, req hosting.Request) {
		if !tenant.FromContext(r.Context()).IsSystem() {
			req.Tenant = "" // the tenant of a request is the scope's, never the body's
		}
		ref, err := b.HostingApply(s.actx(r, sess), req)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": req.ID, "job": ref.Job, "target": ref.Target})
	}

	mux.HandleFunc("GET /api/hosting/runtimes", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		if !s.hostingOn() {
			writeErr(w, http.StatusNotFound, "notfound", "not found")
			return
		}
		if err := tenant.FromContext(r.Context()).RequirePermission(tenant.PermHosting); err != nil {
			s.writeModelErr(w, err)
			return
		}
		rts := hosting.Runtimes()
		type rt struct {
			hosting.Runtime
			Images map[string]string `json:"images"`
		}
		out := make([]rt, 0, len(rts))
		for _, x := range rts {
			imgs := map[string]string{}
			for _, v := range x.Versions {
				imgs[v] = hosting.ImageFor(x.ID, v, s.cfg.Hosting.Images)
			}
			out = append(out, rt{x, imgs})
		}
		writeJSON(w, http.StatusOK, map[string]any{"runtimes": out, "templates": hosting.Templates(),
			"update_window": s.cfg.Hosting.UpdateWindow, "web_image": hosting.WebImage(s.cfg.Hosting.Images)})
	}))
	mux.HandleFunc("GET /api/hosting/sites", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		ov, err := b.HostingList(s.actx(r, sess))
		s.result(w, ov, err)
	}))
	mux.HandleFunc("POST /api/hosting/sites", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		var req hosting.Request
		if !readJSON(w, r, &req) {
			return
		}
		req.Action, req.Confirm, req.DeleteData, req.Force = hosting.ActCreate, "", false, false
		change(w, r, sess, b, req)
	}))
	mux.HandleFunc("GET /api/hosting/sites/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		v, err := b.HostingGet(s.actx(r, sess), r.PathValue("id"))
		s.result(w, v, err)
	}))
	mux.HandleFunc("PATCH /api/hosting/sites/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		var req hosting.Request
		if !readJSON(w, r, &req) {
			return
		}
		req.Action, req.ID, req.Confirm, req.DeleteData, req.Force, req.Template = hosting.ActSettings, r.PathValue("id"), "", false, false, ""
		change(w, r, sess, b, req)
	}))
	mux.HandleFunc("DELETE /api/hosting/sites/{id}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		change(w, r, sess, b, hosting.Request{Action: hosting.ActDelete, ID: r.PathValue("id"), Confirm: q.Get("confirm"),
			DeleteData: q.Get("delete_data") == "1" || q.Get("delete_data") == "true"})
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/{action}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		act, known := map[string]string{"start": hosting.ActStart, "stop": hosting.ActStop, "restart": hosting.ActRestart, "update": hosting.ActRoll}[r.PathValue("action")]
		if !known {
			writeErr(w, http.StatusNotFound, "notfound", "unknown action")
			return
		}
		var body struct {
			Force bool `json:"force"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: act, ID: r.PathValue("id"), Force: body.Force})
	}))
	mux.HandleFunc("GET /api/hosting/sites/{id}/logs", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		tail, _ := strconv.Atoi(r.URL.Query().Get("tail"))
		lines, err := b.HostingLogs(s.actx(r, sess), r.PathValue("id"), tail)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
	}))
	mux.HandleFunc("GET /api/hosting/sites/{id}/stats", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		u, err := b.HostingStats(s.actx(r, sess), r.PathValue("id"))
		s.result(w, u, err)
	}))
	// domain assistant: check (read only) and certificate (job; the real request needs confirm = domain)
	mux.HandleFunc("GET /api/hosting/sites/{id}/domains/{domain}/check", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		rep, err := b.HostingDomainCheck(s.actx(r, sess), r.PathValue("id"), r.PathValue("domain"))
		s.result(w, rep, err)
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/domains/{domain}/certificate", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		var body struct {
			Test    bool   `json:"test"`
			Confirm string `json:"confirm"`
			Email   string `json:"email"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.HostingDomainCertificate(s.actx(r, sess), hosting.Request{ID: r.PathValue("id"), Domain: r.PathValue("domain"),
			Test: body.Test, Confirm: body.Confirm, Email: body.Email})
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": r.PathValue("id"), "job": ref.Job, "target": ref.Target})
	}))
	// cron jobs: the list itself is part of the site (PATCH "cron"); runs and "run now" are here
	mux.HandleFunc("GET /api/hosting/sites/{id}/cron", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		runs, err := b.HostingCronRuns(s.actx(r, sess), r.PathValue("id"))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
	}))
	hostingExtraRoutes(s, mux, be, change)
	mux.HandleFunc("POST /api/hosting/sites/{id}/cron/{job}/run", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := be(w, r)
		if !ok {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActCronRun, ID: r.PathValue("id"), Job: r.PathValue("job")})
	}))
}

// hostingExtraRoutes: databases and SFTP accounts. Each group answers 404 unless its own switch is on;
// a database password is returned only once, by the reveal route.
func hostingExtraRoutes(s *Server, mux muxer,
	be func(http.ResponseWriter, *http.Request) (priv.HostingBackend, bool),
	change func(http.ResponseWriter, *http.Request, auth.Session, priv.HostingBackend, hosting.Request)) {
	a := s.authed
	// the permission is checked first (403 for members without it), then the switch of the feature (404)
	gate := func(on func() bool) func(http.ResponseWriter, *http.Request) (priv.HostingBackend, bool) {
		return func(w http.ResponseWriter, r *http.Request) (priv.HostingBackend, bool) {
			b, ok := be(w, r)
			if !ok {
				return nil, false
			}
			if !on() {
				writeErr(w, http.StatusNotFound, "notfound", "not found")
				return nil, false
			}
			return b, true
		}
	}
	db := gate(func() bool { return s.cfg.Hosting.Databases })
	sf := gate(func() bool { return s.cfg.Hosting.SFTP })
	mux.HandleFunc("GET /api/hosting/sites/{id}/databases", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		v, err := b.HostingDBStatus(s.actx(r, sess), r.PathValue("id"))
		s.result(w, v, err)
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/databases", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		var body struct {
			Name   string `json:"name"`
			Engine string `json:"engine"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActDBCreate, ID: r.PathValue("id"), DB: body.Name, Engine: body.Engine})
	}))
	mux.HandleFunc("DELETE /api/hosting/sites/{id}/databases/{name}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		change(w, r, sess, b, hosting.Request{Action: hosting.ActDBDelete, ID: r.PathValue("id"), DB: r.PathValue("name"), Confirm: q.Get("confirm"),
			DumpFirst: q.Get("dump") == "1" || q.Get("dump") == "true"})
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/databases/{name}/password", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActDBPassword, ID: r.PathValue("id"), DB: r.PathValue("name")})
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/databases/{name}/dump", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActDBDump, ID: r.PathValue("id"), DB: r.PathValue("name")})
	}))
	mux.HandleFunc("POST /api/hosting/sites/{id}/databases/{name}/reveal", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := db(w, r)
		if !ok {
			return
		}
		c, err := b.HostingDBReveal(s.actx(r, sess), r.PathValue("id"), r.PathValue("name"))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, c)
	}))
	mux.HandleFunc("GET /api/hosting/sites/{id}/sftp", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := sf(w, r)
		if !ok {
			return
		}
		v, err := b.HostingSFTPStatus(s.actx(r, sess), r.PathValue("id"))
		s.result(w, v, err)
	}))
	mux.HandleFunc("GET /api/hosting/sites/{id}/sftp/log", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := sf(w, r)
		if !ok {
			return
		}
		l, err := b.HostingSFTPLog(s.actx(r, sess), r.PathValue("id"))
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"entries": l})
	}))
	type accountBody struct {
		Account       string   `json:"account"`
		Keys          []string `json:"keys"`
		Password      string   `json:"password"`
		ClearPassword bool     `json:"clear_password"`
	}
	mux.HandleFunc("POST /api/hosting/sites/{id}/sftp/accounts", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := sf(w, r)
		if !ok {
			return
		}
		var body accountBody
		if !readJSON(w, r, &body) {
			return
		}
		if body.Keys == nil {
			body.Keys = []string{}
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActSFTPCreate, ID: r.PathValue("id"), Account: body.Account, Keys: &body.Keys, Password: body.Password})
	}))
	mux.HandleFunc("PUT /api/hosting/sites/{id}/sftp/accounts/{account}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := sf(w, r)
		if !ok {
			return
		}
		var body accountBody
		if !readJSON(w, r, &body) {
			return
		}
		req := hosting.Request{Action: hosting.ActSFTPUpdate, ID: r.PathValue("id"), Account: r.PathValue("account"), Password: body.Password, ClearPassword: body.ClearPassword}
		if body.Keys != nil {
			req.Keys = &body.Keys
		}
		change(w, r, sess, b, req)
	}))
	mux.HandleFunc("DELETE /api/hosting/sites/{id}/sftp/accounts/{account}", a(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		b, ok := sf(w, r)
		if !ok {
			return
		}
		change(w, r, sess, b, hosting.Request{Action: hosting.ActSFTPDelete, ID: r.PathValue("id"), Account: r.PathValue("account")})
	}))
}

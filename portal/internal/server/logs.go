package server

// Log centre routes (internal/logs): administrator routes under /api/logs/ (not
// on the tenant allow-list) and tenant routes under /api/hosting/logs/ served by
// the same handlers. The helper limits what an account may read and refuses
// changes while [logs] manage = false.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/logs"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

// logsExportMax is the size limit of one export (tests lower it).
var logsExportMax = logs.MaxExportBytes

// queryFromURL reads the log filter parameters from the query string.
func queryFromURL(r *http.Request) (logs.Query, error) {
	v := r.URL.Query()
	var q logs.Query
	for _, s := range v["sources"] {
		for _, id := range strings.Split(s, ",") {
			if id = strings.TrimSpace(id); id != "" {
				q.Sources = append(q.Sources, id)
			}
		}
	}
	num := func(name string) (int64, error) {
		s := v.Get(name)
		if s == "" {
			return 0, nil
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 0 {
			return 0, model.Errorf(model.KindInvalid, "bad %s", name)
		}
		return n, nil
	}
	var err error
	if q.Since, err = num("since"); err != nil {
		return q, err
	}
	if q.Until, err = num("until"); err != nil {
		return q, err
	}
	lim, err := num("limit")
	if err != nil {
		return q, err
	}
	q.Limit = int(lim)
	q.Level, q.Text, q.Before, q.After, q.Boot = v.Get("level"), v.Get("q"), v.Get("before"), v.Get("after"), v.Get("boot")
	return q, nil
}

func (s *Server) logsRoutes(mux muxer) {
	be := func(w http.ResponseWriter) (priv.LogsBackend, bool) {
		b, ok := s.src.(priv.LogsBackend)
		if !ok {
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "the log centre is not available in this setup")
		}
		return b, ok
	}
	member := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend)) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if b, ok := be(w); ok {
				h(w, r, sess, b)
			}
		})
	}
	admin := func(h func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend)) http.HandlerFunc {
		return member(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
			if s.onlyAdmin(w, sess) {
				h(w, r, sess, b)
			}
		})
	}
	sources := func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		out, err := b.LogsSources(s.actx(r, sess))
		s.result(w, out, err)
	}
	query := func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		q, err := queryFromURL(r)
		if err != nil {
			s.writeModelErr(w, err)
			return
		}
		out, err := b.LogsQuery(s.actx(r, sess), q)
		s.result(w, out, err)
	}
	export := func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		s.logsExport(w, r, sess, b)
	}
	mux.HandleFunc("GET /api/logs/sources", admin(sources))
	mux.HandleFunc("GET /api/logs/query", admin(query))
	mux.HandleFunc("GET /api/logs/export", admin(export))
	mux.HandleFunc("GET /api/hosting/logs/sources", member(sources))
	mux.HandleFunc("GET /api/hosting/logs/query", member(query))
	mux.HandleFunc("GET /api/hosting/logs/export", member(export))

	mux.HandleFunc("GET /api/logs/overview", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		out, err := b.LogsOverview(s.actx(r, sess))
		s.result(w, out, err)
	}))
	mux.HandleFunc("GET /api/logs/health", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		out, err := b.LogsHealth(s.actx(r, sess))
		s.result(w, out, err)
	}))
	mux.HandleFunc("POST /api/logs/settings/plan", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		var req logs.Request
		if !readJSON(w, r, &req) {
			return
		}
		p, err := b.LogsPlan(s.actx(r, sess), req)
		s.result(w, p, err)
	}))
	mux.HandleFunc("POST /api/logs/settings/apply", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		var body struct {
			Request logs.Request `json:"request"`
			Confirm string       `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.LogsApply(s.actx(r, sess), body.Request, body.Confirm)
		s.result(w, ref, err)
	}))
	mux.HandleFunc("POST /api/logs/settings/revert", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		var body struct {
			Confirm string `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.LogsRevert(s.actx(r, sess), body.Confirm)
		s.result(w, ref, err)
	}))
	mux.HandleFunc("POST /api/logs/vacuum/plan", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		var req logs.VacuumRequest
		if !readJSON(w, r, &req) {
			return
		}
		p, err := b.LogsVacuumPlan(s.actx(r, sess), req)
		s.result(w, p, err)
	}))
	mux.HandleFunc("POST /api/logs/vacuum/apply", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
		var body struct {
			Request logs.VacuumRequest `json:"request"`
			Confirm string             `json:"confirm"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		ref, err := b.LogsVacuum(s.actx(r, sess), body.Request, body.Confirm)
		s.result(w, ref, err)
	}))
}

// formatLogLine renders an entry as one line of the text export.
func formatLogLine(e logs.Entry) string {
	lvl := [...]string{"EMERG", "ALERT", "CRIT", "ERROR", "WARN", "NOTICE", "INFO", "DEBUG"}
	p := e.P
	if p < 0 || p > 7 {
		p = 6
	}
	who := e.Ident
	if e.PID != "" {
		who += "[" + e.PID + "]"
	}
	msg := strings.ReplaceAll(strings.TrimRight(e.Msg, "\n"), "\n", "\n    ")
	return fmt.Sprintf("%s %-6s [%s] %s: %s\n", time.UnixMilli(e.T).UTC().Format("2006-01-02T15:04:05.000Z"), lvl[p], e.Src, who, msg)
}

// logsExport streams matching entries as a text file, newest first, up to logsExportMax bytes.
func (s *Server) logsExport(w http.ResponseWriter, r *http.Request, sess auth.Session, b priv.LogsBackend) {
	q, err := queryFromURL(r)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	q.Limit, q.After = logs.MaxLimit, ""
	ctx := s.actx(r, sess)
	// the first page is read before any header is sent, so a refused query is a normal error
	res, err := b.LogsQuery(ctx, q)
	if err != nil {
		s.writeModelErr(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="logs-`+time.Now().UTC().Format("20060102-150405")+`.txt"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	rc := http.NewResponseController(w)
	written := 0
	write := func(l string) bool {
		if written+len(l) > logsExportMax {
			return false
		}
		n, _ := fmt.Fprint(w, l)
		written += n
		return true
	}
	write(fmt.Sprintf("# log export, newest entry first, %s UTC, sources: %s\n", time.Now().UTC().Format("2006-01-02 15:04:05"), strings.Join(q.Sources, ", ")))
	truncated := false
	for page := 0; page < 400; page++ {
		for i := len(res.Entries) - 1; i >= 0; i-- {
			if !write(formatLogLine(res.Entries[i])) {
				truncated = true
				break
			}
		}
		_ = rc.Flush()
		if truncated || res.Older == "" || r.Context().Err() != nil {
			break
		}
		q.Before = res.Older
		if res, err = b.LogsQuery(ctx, q); err != nil {
			fmt.Fprintf(w, "# stopped: %v\n", err)
			return
		}
	}
	if truncated {
		fmt.Fprintf(w, "# stopped at %d bytes: narrow the time window or the filter\n", logsExportMax)
	}
}

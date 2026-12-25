// Package api is the HTTP interface: full access over the Unix socket, over
// TCP only with a token and only in the own namespace app.<name>.
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"ananas-chronik/internal/config"
	"ananas-chronik/internal/store"
)

const (
	maxBody   = 256 << 10
	maxData   = 16 << 10
	maxSeries = 100 // series per query
)

var (
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@:+-]{0,127}$`)
	appRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// Server serves the API.
type Server struct {
	Store *store.Store
	Cfg   *config.Config
	// Backups and Updates deliver the composed views.
	Backups func(ctx context.Context) (any, error)
	Updates func(from, to int64, limit int) (any, error)
	// Cleanup is started after the limits changed.
	Cleanup func()

	mu     sync.Mutex
	window map[string]*window
}

type window struct {
	minute           int64
	requests, points int
}

type apiError struct {
	code int
	text string
}

func (f apiError) Error() string { return f.text }

func bad(text string) error { return apiError{http.StatusBadRequest, text} }

func response(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func errorResponse(w http.ResponseWriter, err error) {
	var f apiError
	if errors.As(err, &f) {
		response(w, f.code, map[string]string{"error": f.text})
		return
	}
	log.Printf("API: %v", err)
	response(w, http.StatusInternalServerError, map[string]string{"error": "internal error (see journalctl -u ananas-chronik)"})
}

type handler func(r *http.Request, app string) (any, error)

// Handler returns the routes. withToken = true for TCP.
func (s *Server) Handler(withToken bool) http.Handler {
	mux := http.NewServeMux()
	wrap := func(forApps bool, h handler) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			app := ""
			if withToken {
				var err error
				if app, err = s.checkToken(r); err != nil {
					errorResponse(w, err)
					return
				}
				if !forApps {
					errorResponse(w, apiError{http.StatusForbidden, "only over the local socket"})
					return
				}
			}
			r.Body = http.MaxBytesReader(w, r.Body, maxBody)
			v, err := h(r, app)
			if err != nil {
				errorResponse(w, err)
				return
			}
			response(w, http.StatusOK, v)
		}
	}
	route := func(pattern string, forApps bool, h handler) { mux.HandleFunc(pattern, wrap(forApps, h)) }
	// deprecated: same handler, with the Deprecation header
	deprecated := func(pattern string, h handler) {
		inner := wrap(true, h)
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Deprecation", "true")
			inner(w, r)
		})
	}
	route("POST /v1/points", true, s.pointsWrite)
	route("GET /v1/points", true, s.pointsRead)
	route("GET /v1/series", true, s.seriesListRead)
	route("POST /v1/events", true, s.eventWrite)
	route("GET /v1/events", true, s.eventsRead)
	// deprecated write aliases with the old German body keys (old clients, e.g. an old ananas-appupdate)
	deprecated("POST /v1/punkte", s.pointsWriteLegacy)
	deprecated("POST /v1/ereignisse", s.eventWriteLegacy)
	route("GET /v1/backups", false, func(r *http.Request, _ string) (any, error) { return s.Backups(r.Context()) })
	route("GET /v1/updates", false, s.updatesRead)
	route("GET /v1/retention", false, func(*http.Request, string) (any, error) { return s.Store.Usage() })
	route("PUT /v1/retention", false, s.retentionSet)
	route("GET /v1/tokens", false, s.tokensRead)
	route("POST /v1/tokens", false, s.tokenNew)
	route("DELETE /v1/tokens", false, s.tokenDelete)
	route("DELETE /v1/tokens/{name}", false, s.tokenDelete)
	route("/", true, func(*http.Request, string) (any, error) {
		return nil, apiError{http.StatusNotFound, "unknown call"}
	})
	return mux
}

// Hash is the stored form of a token.
func Hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Server) checkToken(r *http.Request) (string, error) {
	t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || t == "" {
		return "", apiError{http.StatusUnauthorized, "Authorization: Bearer <token> missing"}
	}
	app, err := s.Store.TokenName(Hash(strings.TrimSpace(t)))
	if err != nil {
		return "", err
	}
	if app == "" {
		return "", apiError{http.StatusUnauthorized, "unknown token"}
	}
	if !s.count(app, 1, 0) {
		return "", apiError{http.StatusTooManyRequests, "too many requests per minute"}
	}
	return app, nil
}

// count checks the limits per app and minute.
func (s *Server) count(app string, requests, points int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.window == nil {
		s.window = map[string]*window{}
	}
	m := s.Store.Now().Unix() / 60
	f := s.window[app]
	if f == nil || f.minute != m {
		f = &window{minute: m}
		s.window[app] = f
	}
	if f.requests+requests > s.Cfg.Limits.RequestsPerMinute || f.points+points > s.Cfg.Limits.PointsPerMinute {
		return false
	}
	f.requests += requests
	f.points += points
	return true
}

func prefixFrom(app string) string {
	if app == "" {
		return ""
	}
	return "app." + app + "."
}

func allow(app, name string) error {
	if !strings.HasPrefix(name, prefixFrom(app)) {
		return apiError{http.StatusForbidden, "this token may only use names starting with " + prefixFrom(app)}
	}
	return nil
}

func read(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	if err := d.Decode(v); err != nil {
		var to *http.MaxBytesError
		if errors.As(err, &to) {
			return apiError{http.StatusRequestEntityTooLarge, "request too large"}
		}
		return bad("invalid JSON: " + err.Error())
	}
	if _, err := d.Token(); err != io.EOF {
		return bad("invalid JSON: trailing data after the object")
	}
	return nil
}

// when checks t (0 = now). Apps may only write within the retention.
func (s *Server) when(t float64, app string) (int64, error) {
	now := s.Store.Now().Unix()
	if t == 0 {
		return now, nil
	}
	if t < 0 || t > float64(now+86400) {
		return 0, bad("t outside the allowed range (Unix seconds)")
	}
	if app != "" {
		days, _ := s.Store.Limits()
		if int64(t) < now-int64(days)*86400 {
			return 0, bad("t is older than the retention")
		}
	}
	return int64(t), nil
}

type inPoint struct {
	Series string
	T      float64
	Value  *float64
}

func (s *Server) pointsWrite(r *http.Request, app string) (any, error) {
	var in struct {
		Points []struct {
			Series string   `json:"series"`
			T      float64  `json:"t"`
			Value  *float64 `json:"value"`
		} `json:"points"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	pts := make([]inPoint, len(in.Points))
	for i, p := range in.Points {
		pts[i] = inPoint{p.Series, p.T, p.Value}
	}
	return s.pointsStore(pts, app)
}

// pointsWriteLegacy takes the old German body {"punkte":[{"serie","t","wert"}]}.
func (s *Server) pointsWriteLegacy(r *http.Request, app string) (any, error) {
	var in struct {
		Points []struct {
			Series string   `json:"serie"`
			T      float64  `json:"t"`
			Value  *float64 `json:"wert"`
		} `json:"punkte"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	pts := make([]inPoint, len(in.Points))
	for i, p := range in.Points {
		pts[i] = inPoint{store.CanonicalSeries(p.Series), p.T, p.Value}
	}
	return s.pointsStore(pts, app)
}

func (s *Server) pointsStore(in []inPoint, app string) (any, error) {
	limit := s.Cfg.Limits.PointsPerRequest
	if app == "" {
		limit *= 5
	}
	if len(in) > limit {
		return nil, apiError{http.StatusRequestEntityTooLarge, "too many points in one request"}
	}
	ps := make([]store.Point, 0, len(in))
	names := make([]string, 0, len(in))
	for _, p := range in {
		if !nameRe.MatchString(p.Series) {
			return nil, bad("invalid series name")
		}
		if p.Value == nil {
			return nil, bad("value missing")
		}
		if err := allow(app, p.Series); err != nil {
			return nil, err
		}
		t, err := s.when(p.T, app)
		if err != nil {
			return nil, err
		}
		ps = append(ps, store.Point{Series: p.Series, T: t, Value: *p.Value})
		names = append(names, p.Series)
	}
	if app != "" {
		have, fresh := s.Store.SeriesCount(prefixFrom(app), names)
		if fresh > 0 && have+fresh > s.Cfg.Limits.SeriesPerApp {
			return nil, apiError{http.StatusTooManyRequests, "too many series for this app"}
		}
		if !s.count(app, 0, len(ps)) {
			return nil, apiError{http.StatusTooManyRequests, "too many points per minute"}
		}
	}
	if err := s.Store.Add(ps...); err != nil {
		return nil, err
	}
	return map[string]int{"accepted": len(ps)}, nil
}

func number(r *http.Request, name string, fallback int64) (int64, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 || n > 1<<40 {
		return 0, bad("invalid value for " + name)
	}
	return n, nil
}

func (s *Server) pointsRead(r *http.Request, app string) (any, error) {
	names := r.URL.Query()["series"]
	if len(names) == 0 || len(names) > maxSeries {
		return nil, bad("give series= 1 to 100 times")
	}
	for _, n := range names {
		if !nameRe.MatchString(n) {
			return nil, bad("invalid series name")
		}
		if err := allow(app, n); err != nil {
			return nil, err
		}
	}
	now := s.Store.Now().Unix()
	to, err := number(r, "to", now)
	if err != nil {
		return nil, err
	}
	if to == 0 {
		to = now
	}
	from, err := number(r, "from", 0)
	if err != nil {
		return nil, err
	}
	if from == 0 {
		from = to - 86400
	}
	step, err := number(r, "step", 0)
	if err != nil {
		return nil, err
	}
	if from > to {
		return nil, bad("from is after to")
	}
	step, m, err := s.Store.Points(names, from, to, step)
	if err != nil {
		return nil, err
	}
	out := map[string][][3]float64{}
	for n, ws := range m {
		l := make([][3]float64, len(ws))
		for i, w := range ws {
			l[i] = [3]float64{float64(w.T), w.Mean, w.Max}
		}
		out[n] = l
	}
	return map[string]any{"step": step, "series": out}, nil
}

func (s *Server) seriesListRead(r *http.Request, app string) (any, error) {
	p := r.URL.Query().Get("prefix")
	if app != "" {
		if p == "" {
			p = prefixFrom(app)
		}
		if err := allow(app, p); err != nil {
			return nil, err
		}
	}
	l, err := s.Store.SeriesList(p)
	if err != nil {
		return nil, err
	}
	return map[string]any{"series": l}, nil
}

func (s *Server) eventWrite(r *http.Request, app string) (any, error) {
	var in struct {
		Kind string          `json:"kind"`
		T    float64         `json:"t"`
		Data json.RawMessage `json:"data"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	return s.eventStore(in.Kind, in.T, in.Data, app)
}

// eventWriteLegacy takes the old German body {"art","t","daten"}.
func (s *Server) eventWriteLegacy(r *http.Request, app string) (any, error) {
	var in struct {
		Kind string          `json:"art"`
		T    float64         `json:"t"`
		Data json.RawMessage `json:"daten"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	in.Kind = store.CanonicalKind(in.Kind)
	return s.eventStore(in.Kind, in.T, in.Data, app)
}

func (s *Server) eventStore(kind string, at float64, data json.RawMessage, app string) (any, error) {
	if !nameRe.MatchString(kind) {
		return nil, bad("kind missing or invalid")
	}
	if err := allow(app, kind); err != nil {
		return nil, err
	}
	if len(data) > maxData {
		return nil, apiError{http.StatusRequestEntityTooLarge, "data too large (at most 16 KiB)"}
	}
	if d := strings.TrimSpace(string(data)); d == "null" {
		data = nil
	} else if d != "" && d[0] != '{' {
		return nil, bad("data must be an object")
	}
	t, err := s.when(at, app)
	if err != nil {
		return nil, err
	}
	if app != "" {
		n, err := s.Store.EventsSince(prefixFrom(app), s.Store.Now().Unix()-86400)
		if err != nil {
			return nil, err
		}
		if n >= s.Cfg.Limits.EventsPerDay {
			return nil, apiError{http.StatusTooManyRequests, "too many events per day"}
		}
	}
	id, _, err := s.Store.Event(t, kind, data, "")
	if err != nil {
		return nil, err
	}
	return map[string]int64{"id": id}, nil
}

func (s *Server) period(r *http.Request, fallback, maxCount int64) (from, to int64, limit int, err error) {
	if from, err = number(r, "from", 0); err != nil {
		return
	}
	if to, err = number(r, "to", 0); err != nil {
		return
	}
	if to == 0 {
		to = 1 << 40
	}
	l, err := number(r, "limit", fallback)
	if l <= 0 {
		l = fallback
	}
	return from, to, int(min(l, maxCount)), err
}

func (s *Server) eventsRead(r *http.Request, app string) (any, error) {
	kind := r.URL.Query().Get("kind")
	if kind != "" && !nameRe.MatchString(kind) {
		return nil, bad("invalid kind")
	}
	if app != "" {
		if kind == "" {
			kind = prefixFrom(app)
		}
		if err := allow(app, kind); err != nil {
			return nil, err
		}
	}
	from, to, limit, err := s.period(r, 100, 1000)
	if err != nil {
		return nil, err
	}
	l, err := s.Store.Events(kind, from, to, limit)
	if err != nil {
		return nil, err
	}
	return map[string]any{"events": l}, nil
}

func (s *Server) updatesRead(r *http.Request, _ string) (any, error) {
	from, to, limit, err := s.period(r, 200, 2000)
	if err != nil {
		return nil, err
	}
	return s.Updates(from, to, limit)
}

func (s *Server) retentionSet(r *http.Request, _ string) (any, error) {
	var in struct {
		Days  *int   `json:"max_age_days"`
		Bytes *int64 `json:"max_size_bytes"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	days, bytes := s.Store.Limits()
	if in.Days != nil {
		days = *in.Days
	}
	if in.Bytes != nil {
		bytes = *in.Bytes
	}
	if days < 1 || days > store.MaxAgeDays || bytes < store.MinBytes {
		return nil, bad("max_age_days 1 to 3650, max_size_bytes at least 16 MiB")
	}
	if err := s.Store.SetLimits(days, bytes); err != nil {
		return nil, err
	}
	if s.Cleanup != nil {
		s.Cleanup()
	}
	return s.Store.Usage()
}

func (s *Server) tokensRead(*http.Request, string) (any, error) {
	l, err := s.Store.Tokens()
	if err != nil {
		return nil, err
	}
	return map[string]any{"tokens": l}, nil
}

func (s *Server) tokenNew(r *http.Request, _ string) (any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := read(r, &in); err != nil {
		return nil, err
	}
	if !appRe.MatchString(in.Name) {
		return nil, bad("name: 1 to 32 characters a-z, 0-9, - and _")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	token := "chr_" + hex.EncodeToString(b)
	if err := s.Store.TokenNew(in.Name, Hash(token)); errors.Is(err, store.ErrPresent) {
		return nil, apiError{http.StatusConflict, "token " + in.Name + " exists already (delete it first)"}
	} else if err != nil {
		return nil, err
	}
	log.Printf("token for app %q created", in.Name)
	return map[string]string{"name": in.Name, "token": token}, nil
}

// tokenDelete takes the name from the path, from ?name= or from {"name"}.
func (s *Server) tokenDelete(r *http.Request, _ string) (any, error) {
	name := r.PathValue("name")
	if name == "" {
		name = r.URL.Query().Get("name")
	}
	if name == "" {
		var in struct {
			Name string `json:"name"`
		}
		if err := read(r, &in); err != nil {
			return nil, err
		}
		name = in.Name
	}
	ok, err := s.Store.TokenDelete(name)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, apiError{http.StatusNotFound, "no token with this name"}
	}
	log.Printf("token for app %q deleted", name)
	return map[string]string{"name": name}, nil
}

// Service returns an HTTP server with tight time limits.
func Service(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
}

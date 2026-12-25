package server

// History database (ananas-chronik): forwards a fixed set of endpoints to its Unix socket. Reading is for
// every session; retention and app tokens need admin_groups plus CSRF. A missing service answers
// {"available": false, "reason": …}.

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"nasportal/internal/auth"
	"nasportal/internal/chronik"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

const (
	chronikMaxSeries = 100
	chronikMaxLimit  = 2000
	// bounds of the retention settings
	chronikMinDays, chronikMaxDays   = 1, 3650
	chronikMinBytes, chronikMaxBytes = 100 << 20, 1 << 40
)

var (
	// series, prefixes and event kinds (systemd unit names may contain @ and \x2d)
	chronikNameRe  = regexp.MustCompile(`^[A-Za-z0-9_.:@\\/-]{1,160}$`)
	chronikTokenRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

// query parameters each endpoint may receive
var chronikParams = map[string][]string{
	"backups":   nil,
	"updates":   {"from", "to", "limit"},
	"series":    {"prefix"},
	"points":    {"series", "from", "to", "step"},
	"events":    {"kind", "from", "to", "limit"},
	"retention": nil,
	"tokens":    nil,
}

func chronikQuery(endpoint string, in url.Values) (url.Values, error) {
	out := url.Values{}
	for _, key := range chronikParams[endpoint] {
		vals := in[key]
		if len(vals) == 0 {
			continue
		}
		if key != "series" {
			vals = vals[:1]
		} else if len(vals) > chronikMaxSeries {
			return nil, errors.New("too many series")
		}
		for _, v := range vals {
			if v == "" {
				continue
			}
			switch key {
			case "from", "to", "step", "limit":
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil || n < 0 {
					return nil, errors.New("invalid number: " + key)
				}
				if key == "limit" && n > chronikMaxLimit {
					v = strconv.Itoa(chronikMaxLimit)
				}
			default:
				if !chronikNameRe.MatchString(v) {
					return nil, errors.New("invalid value: " + key)
				}
			}
			out.Add(key, v)
		}
	}
	return out, nil
}

// chronikForward sends the request on and translates the answer.
func (s *Server) chronikForward(w http.ResponseWriter, r *http.Request, method, endpoint string, query url.Values, body []byte) bool {
	resp, err := s.src.Chronik(r.Context(), method, endpoint, query, body)
	if err != nil {
		var u chronik.Unavailable
		if errors.As(err, &u) {
			if method == http.MethodGet {
				writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason": u.Reason})
				return false
			}
			writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), err.Error())
			return false
		}
		s.log.Printf("chronik %s %s: %v", method, endpoint, err)
		writeErr(w, http.StatusBadGateway, string(model.KindUnavailable), err.Error())
		return false
	}
	if resp.Status >= 300 {
		var e struct {
			Failure string `json:"error"`
		}
		_ = json.Unmarshal(resp.Body, &e)
		if e.Failure == "" {
			e.Failure = "history service answered " + strconv.Itoa(resp.Status)
		}
		status, code := http.StatusBadGateway, model.KindUnavailable
		switch resp.Status {
		case http.StatusBadRequest:
			status, code = resp.Status, model.KindInvalid
		case http.StatusNotFound:
			status, code = resp.Status, model.KindNotFound
		case http.StatusConflict:
			status, code = resp.Status, model.KindConflict
		case http.StatusTooManyRequests:
			status, code = resp.Status, model.KindBusy
		}
		writeErr(w, status, string(code), e.Failure)
		return false
	}
	if len(resp.Body) == 0 {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return true
	}
	if !json.Valid(resp.Body) {
		writeErr(w, http.StatusBadGateway, string(model.KindUnavailable), "history service sent no JSON")
		return false
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp.Body)
	return true
}

func (s *Server) chronikRoutes(mux muxer) {
	for endpoint := range chronikParams {
		mux.HandleFunc("GET /api/chronik/"+endpoint, s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if endpoint == "tokens" && !s.onlyAdmin(w, sess) {
				return
			}
			q, err := chronikQuery(endpoint, r.URL.Query())
			if err != nil {
				writeErr(w, http.StatusBadRequest, string(model.KindInvalid), err.Error())
				return
			}
			s.chronikForward(w, r, http.MethodGet, endpoint, q, nil)
		}))
	}
	admin := func(h authedHandler) http.HandlerFunc {
		return s.authed(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			if s.onlyAdmin(w, sess) {
				h(w, r, sess)
			}
		})
	}
	// pause or resume a backup job (root helper, audited)
	for _, action := range []string{"pause", "resume"} {
		mux.HandleFunc("POST /api/backup/{job}/"+action, admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			pb, ok := s.src.(priv.BackupBackend)
			if !ok {
				writeErr(w, http.StatusServiceUnavailable, string(model.KindUnavailable), "backups cannot be paused in this setup")
				return
			}
			if err := pb.BackupPause(s.actx(r, sess), r.PathValue("job"), action); err != nil {
				s.writeModelErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		}))
	}
	mux.HandleFunc("PUT /api/chronik/retention", admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
		var b struct {
			Days  int64 `json:"max_age_days"`
			Bytes int64 `json:"max_size_bytes"`
		}
		if !readJSON(w, r, &b) {
			return
		}
		if b.Days < chronikMinDays || b.Days > chronikMaxDays || b.Bytes < chronikMinBytes || b.Bytes > chronikMaxBytes {
			writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "retention: 1 to 3650 days, 100 MiB to 1 TiB")
			return
		}
		body, _ := json.Marshal(b)
		if s.chronikForward(w, r, http.MethodPut, "retention", nil, body) {
			s.log.Printf("chronik retention %d days, %d bytes by %s", b.Days, b.Bytes, sess.User)
		}
	}))
	token := func(method string) http.HandlerFunc {
		return admin(func(w http.ResponseWriter, r *http.Request, sess auth.Session) {
			var b struct {
				Name string `json:"name"`
			}
			if !readJSON(w, r, &b) {
				return
			}
			if !chronikTokenRe.MatchString(b.Name) {
				writeErr(w, http.StatusBadRequest, string(model.KindInvalid), "name: lower-case letters, digits, - and _ (at most 32)")
				return
			}
			body, _ := json.Marshal(b)
			var q url.Values
			if method == http.MethodDelete {
				q = url.Values{"name": {b.Name}}
			}
			if s.chronikForward(w, r, method, "tokens", q, body) {
				s.log.Printf("chronik token %s %q by %s", method, b.Name, sess.User) // never the token itself
			}
		})
	}
	mux.HandleFunc("POST /api/chronik/tokens", token(http.MethodPost))
	mux.HandleFunc("DELETE /api/chronik/tokens", token(http.MethodDelete))
}

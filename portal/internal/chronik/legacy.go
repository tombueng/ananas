package chronik

// Compatibility with ananas-chronik 0.1.x, which still speaks German
// (/v1/punkte, "serie", "wert" ...). The portal always asks with the new
// names; when the service answers an unknown call in the old error format
// ({"fehler": ...}) the client switches to the old names for that socket
// for a while and translates the answers back, so that the portal only ever
// sees the new format.

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"

	"nasportal/internal/legacyfields"
)

// legacyFor how long a socket stays in old mode before the new names are tried again.
const legacyFor = 10 * time.Minute

var (
	legacyMu    sync.Mutex
	legacyUntil = map[string]time.Time{}
)

func legacyOn(socket string) bool {
	legacyMu.Lock()
	defer legacyMu.Unlock()
	return time.Now().Before(legacyUntil[socket])
}

func markLegacy(socket string) {
	legacyMu.Lock()
	legacyUntil[socket] = time.Now().Add(legacyFor)
	legacyMu.Unlock()
}

// Legacy reports whether the socket is currently talked to in the old format
// (for tests and the log).
func Legacy(socket string) bool { return legacyOn(socket) }

// Do sends one request; endpoint is the part below /v1/ (new names).
func (c Client) Do(ctx context.Context, method, endpoint string, query url.Values, body []byte) (Response, error) {
	if legacyOn(c.Socket) {
		return c.doLegacy(ctx, method, endpoint, query, body)
	}
	resp, err := c.do(ctx, method, endpoint, query, body)
	if err == nil && resp.Status == 404 && oldUnknownCall(resp.Body) {
		if _, changed := oldEndpoints[endpoint]; changed {
			markLegacy(c.Socket)
			return c.doLegacy(ctx, method, endpoint, query, body)
		}
	}
	return resp, err
}

// oldUnknownCall: an old service answers {"fehler": "..."}, a new one {"error": "..."}.
func oldUnknownCall(b []byte) bool {
	var e map[string]any
	if json.Unmarshal(b, &e) != nil {
		return false
	}
	_, old := e["fehler"]
	_, nw := e["error"]
	return old && !nw
}

var oldEndpoints = map[string]string{
	"points": "punkte", "series": "serien", "events": "ereignisse", "backups": "sicherungen", "retention": "aufbewahrung",
}

var oldQueryNames = map[string]string{"from": "von", "to": "bis", "series": "serie", "step": "schritt", "kind": "art"}

var oldBodyNames = map[string]string{"max_age_days": "max_alter_tage", "max_size_bytes": "max_groesse_bytes"}

func (c Client) doLegacy(ctx context.Context, method, endpoint string, query url.Values, body []byte) (Response, error) {
	if o, ok := oldEndpoints[endpoint]; ok {
		endpoint = o
	}
	q := url.Values{}
	for k, vs := range query {
		nk := k
		if o, ok := oldQueryNames[k]; ok {
			nk = o
		}
		for _, v := range vs {
			switch k {
			case "series":
				v = seriesToOld(v)
			case "kind":
				v = eventKindToOld(v)
			}
			q.Add(nk, v)
		}
	}
	if body != nil {
		var tree map[string]any
		if json.Unmarshal(body, &tree) == nil {
			for n, o := range oldBodyNames {
				if v, ok := tree[n]; ok {
					tree[o] = v
					delete(tree, n)
				}
			}
			if nb, err := json.Marshal(tree); err == nil {
				body = nb
			}
		}
	}
	resp, err := c.do(ctx, method, endpoint, q, body)
	if err != nil || len(resp.Body) == 0 {
		return resp, err
	}
	var tree any
	if json.Unmarshal(resp.Body, &tree) != nil {
		return resp, nil
	}
	if nb, err := json.Marshal(fromOld(tree, false)); err == nil {
		resp.Body = nb
	}
	return resp, nil
}

// ---- names of series and event kinds ----

func seriesToOld(s string) string {
	switch {
	case s == "sys.mem_used":
		return "sys.mem_belegt"
	case strings.HasPrefix(s, "fs.") && strings.HasSuffix(s, ".used"):
		return strings.TrimSuffix(s, ".used") + ".belegt"
	case strings.HasPrefix(s, "fs.") && strings.HasSuffix(s, ".free"):
		return strings.TrimSuffix(s, ".free") + ".frei"
	case strings.HasPrefix(s, "backup."):
		for n, o := range map[string]string{".new_b": ".neu_b", ".uploaded_b": ".hochgeladen_b", ".total_b": ".gesamt_b", ".duration_s": ".dauer_s"} {
			if strings.HasSuffix(s, n) {
				return "sicherung." + strings.TrimSuffix(strings.TrimPrefix(s, "backup."), n) + o
			}
		}
		return "sicherung." + strings.TrimPrefix(s, "backup.")
	}
	return s
}

func seriesFromOld(s string) string {
	switch {
	case s == "sys.mem_belegt":
		return "sys.mem_used"
	case strings.HasPrefix(s, "fs.") && strings.HasSuffix(s, ".belegt"):
		return strings.TrimSuffix(s, ".belegt") + ".used"
	case strings.HasPrefix(s, "fs.") && strings.HasSuffix(s, ".frei"):
		return strings.TrimSuffix(s, ".frei") + ".free"
	case strings.HasPrefix(s, "sicherung."):
		rest := strings.TrimPrefix(s, "sicherung.")
		for o, n := range map[string]string{".neu_b": ".new_b", ".hochgeladen_b": ".uploaded_b", ".gesamt_b": ".total_b", ".dauer_s": ".duration_s"} {
			if strings.HasSuffix(rest, o) {
				return "backup." + strings.TrimSuffix(rest, o) + n
			}
		}
		return "backup." + rest
	}
	return s
}

func eventKindToOld(k string) string {
	// a kind or a prefix of one ("backup." asks for all backup events)
	for _, p := range [][2]string{{"backup.run", "sicherung.lauf"}, {"update.package", "update.paket"}} {
		if strings.HasPrefix(p[0], k) && len(k) > len("update.") {
			return p[1][:min(len(k), len(p[1]))]
		}
		if k == p[0] {
			return p[1]
		}
	}
	if rest, ok := strings.CutPrefix(k, "backup."); ok {
		return "sicherung." + rest
	}
	return k
}

func eventKindFromOld(k string) string {
	r := strings.NewReplacer("sicherung.lauf", "backup.run", "update.paket", "update.package")
	if strings.HasPrefix(k, "sicherung.") || strings.HasPrefix(k, "update.") {
		return r.Replace(k)
	}
	return k
}

// keys of the old answers that are no JSON fields of the portal itself
var extraKeys = map[string]string{"serien": "series", "sicherungen": "backups", "aufbewahrung": "retention", "angenommen": "accepted"}

// values of enumerations by (new) key name
var valuesFromOld = map[string]map[string]string{
	"state":              {"laeuft": "running", "wartet": "waiting", "fehler": "error", "nie": "never", "pausiert": "paused", "fertig": "done", "angehalten": "halted", "offen": "open"},
	"size_from":          {"fertig": "done", "geschaetzt": "estimated", "letzter_lauf": "last_run"},
	"expected_source":    {"fertig": "done", "geschaetzt": "estimated", "letzter_lauf": "last_run"},
	"kind":               {"keine": "none", "klassen": "classes", "unbekannt": "unknown", "paket": "package"},
	"result":             {"fehler": "error", "zurueckgerollt": "rolled_back", "nur_gemeldet": "reported_only"},
	"unthrottled_reason": {"keine_drossel": "no_throttle"},
}

// fromOld translates a decoded answer of the old service. Keys with a dot
// (series names) are never renamed; the data of app events (kind "app.…")
// belongs to the app and stays as it is.
func fromOld(v any, inSeriesMap bool) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		kind, _ := x["art"].(string)
		app := strings.HasPrefix(kind, "app.")
		for k, val := range x {
			nk := k
			if inSeriesMap {
				nk = seriesFromOld(k)
			} else if !strings.Contains(k, ".") {
				if n, ok := legacyfields.Fields[k]; ok {
					nk = n
				} else if n, ok := extraKeys[k]; ok {
					nk = n
				}
			}
			if (k == "daten" || k == "data") && app {
				out[nk] = val
				continue
			}
			child := fromOld(val, nk == "series" && isObject(val))
			if s, ok := child.(string); ok {
				child = valueFromOld(nk, s)
			}
			out[nk] = child
		}
		return out
	case []any:
		for i, e := range x {
			x[i] = fromOld(e, false)
		}
		return x
	}
	return v
}

func isObject(v any) bool { _, ok := v.(map[string]any); return ok }

func valueFromOld(key, s string) string {
	if key == "kind" && (strings.HasPrefix(s, "sicherung.") || strings.HasPrefix(s, "update.")) {
		return eventKindFromOld(s)
	}
	if key == "name" {
		return seriesFromOld(s)
	}
	if m, ok := valuesFromOld[key]; ok {
		if n, ok := m[s]; ok {
			return n
		}
	}
	return s
}

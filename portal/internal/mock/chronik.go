package mock

// Simulation of ananas-chronik: one backup run that keeps progressing, a
// year of update history and performance series. All values follow from the
// clock, so reloading shows the same history.

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/chronik"
	"nasportal/internal/model"
	"nasportal/internal/priv"
)

var _ priv.BackupBackend = (*Source)(nil)

type chronikState struct {
	mu     sync.Mutex
	days   int64
	size   int64
	tokens []chronikToken
	// paused jobs: since when, and the frozen state of the run that was stopped
	paused map[string]*paused
}

type paused struct {
	since   int64
	start   int64
	current obj
	done    []obj
	total   obj
	// frozen figures of the amount view
	sources []obj
	amount  obj
	tempo   obj
}

type chronikToken struct {
	Name    string `json:"name"`
	Created int64  `json:"created"`
}

type obj = map[string]any

func (s *Source) chronikSt() *chronikState {
	s.chronikOnce.Do(func() {
		s.chronik = &chronikState{days: 365, size: 10 << 30,
			tokens: []chronikToken{{Name: "teddycloud", Created: time.Now().Add(-19 * 24 * time.Hour).Unix()}},
			// the HA backup was paused over a day ago: shows the warning colour in the demo
			paused: map[string]*paused{"ha-nach-remote": {since: time.Now().Add(-30 * time.Hour).Unix(), done: []obj{}}}}
	})
	return s.chronik
}

// zufall is a stable pseudo-random number in [0,1) for a key.
func random(parts ...any) float64 {
	h := fnv.New64a()
	for _, p := range parts {
		switch v := p.(type) {
		case string:
			h.Write([]byte(v))
		case int:
			h.Write([]byte(strconv.Itoa(v)))
		case int64:
			h.Write([]byte(strconv.FormatInt(v, 10)))
		}
		h.Write([]byte{0})
	}
	x := h.Sum64()
	// final mixing: FNV alone changes little in the high bits for close keys
	x ^= x >> 33
	x *= 0xff51afd7ed558ccd
	x ^= x >> 33
	return float64(x>>11) / float64(1<<53)
}

func chronikJSON(status int, v any) (chronik.Response, error) {
	b, err := json.Marshal(v)
	return chronik.Response{Status: status, Body: b}, err
}

func chronikFailure(status int, msg string) (chronik.Response, error) {
	return chronikJSON(status, obj{"error": msg})
}

// Chronik answers like ananas-chronik; with [chronik] socket = "" the
// service counts as switched off.
func (s *Source) Chronik(_ context.Context, method, endpoint string, q url.Values, body []byte) (chronik.Response, error) {
	if s.cfg.Chronik.Socket == "" {
		return chronik.Response{}, chronik.Unavailable{Reason: chronik.Off}
	}
	st := s.chronikSt()
	now := time.Now()
	num := func(key string, def int64) int64 {
		if n, err := strconv.ParseInt(q.Get(key), 10, 64); err == nil && n > 0 {
			return n
		}
		return def
	}
	switch endpoint {
	case "backups":
		return chronikJSON(http.StatusOK, s.chronikBackups(now))
	case "updates":
		return chronikJSON(http.StatusOK, chronikUpdates(now, num("from", 0), num("to", now.Unix()), int(num("limit", 200))))
	case "series":
		return chronikJSON(http.StatusOK, obj{"series": chronikSeries(now, q.Get("prefix"))})
	case "points":
		return chronikJSON(http.StatusOK, s.chronikPoints(now, q["series"], num("from", now.Unix()-86400), num("to", now.Unix()), num("step", 0)))
	case "events":
		if strings.HasPrefix(q.Get("kind"), "backup.") {
			return chronikJSON(http.StatusOK, obj{"events": mockRuns(now, num("from", 0), int(num("limit", 100)))})
		}
		ev := []obj{}
		for i, u := range chronikUpdates(now, num("from", 0), num("to", now.Unix()), 0).Entries {
			art := "update." + u.Art
			if i < int(num("limit", 100)) && strings.HasPrefix(art, q.Get("kind")) {
				ev = append(ev, obj{"id": 10000 - i, "t": u.T, "kind": art, "data": u})
			}
		}
		return chronikJSON(http.StatusOK, obj{"events": ev})
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	switch endpoint {
	case "retention":
		if method == http.MethodPut {
			var b struct {
				Days  int64 `json:"max_age_days"`
				Bytes int64 `json:"max_size_bytes"`
			}
			if err := json.Unmarshal(body, &b); err != nil || b.Days < 1 || b.Bytes < 1 {
				return chronikFailure(http.StatusBadRequest, "ungültige Aufbewahrung")
			}
			st.days, st.size = b.Days, b.Bytes
		}
		age := min(st.days, 212)
		used := min(int64(412_700_000)*age/212, st.size)
		return chronikJSON(http.StatusOK, obj{"max_age_days": st.days, "max_size_bytes": st.size,
			"used_bytes": used, "oldest": now.Unix() - age*86400, "points": 4_812_330 * age / 212, "events": 1874 * age / 212})
	case "tokens":
		var b struct {
			Name string `json:"name"`
		}
		if method != http.MethodGet {
			if err := json.Unmarshal(body, &b); err != nil || b.Name == "" {
				return chronikFailure(http.StatusBadRequest, "Name fehlt")
			}
		}
		i := slices.IndexFunc(st.tokens, func(t chronikToken) bool { return t.Name == b.Name })
		switch method {
		case http.MethodPost:
			if i >= 0 {
				return chronikFailure(http.StatusConflict, "ein Token mit diesem Namen gibt es schon")
			}
			st.tokens = append(st.tokens, chronikToken{Name: b.Name, Created: now.Unix()})
			// an obviously fake value: the demo accepts no data
			return chronikJSON(http.StatusOK, obj{"name": b.Name, "token": "demo-" + b.Name + "-kein-echtes-token"})
		case http.MethodDelete:
			if i < 0 {
				return chronikFailure(http.StatusNotFound, "unbekanntes Token")
			}
			st.tokens = slices.Delete(st.tokens, i, i+1)
			return chronikJSON(http.StatusOK, obj{"ok": true})
		}
		return chronikJSON(http.StatusOK, obj{"tokens": st.tokens})
	}
	return chronikFailure(http.StatusNotFound, "unbekannt")
}

// ---------------- backup ----------------

type mockSource struct {
	path    string
	size    float64 // size of the source in GB
	fresh   float64 // new data of the running run in GB
	seconds int64
	files   int
}

var mockSources = []mockSource{
	{"/volume1/homes", 212.4, 0.41, 260, 184_220},
	{"/volume1/photo", 486.9, 1.32, 520, 96_411},
	{"/volume1/Fotos-Archiv", 301.2, 0, 140, 61_004},
	{"/volume1/Dokumente", 18.6, 0.06, 45, 22_930},
	{"/volume1/music", 74.0, 0, 60, 14_802},
	{"/volume1/video", 640.5, 11.8, 3300, 1_911},
	{"/volume1/docker/paperless", 9.7, 0.12, 80, 31_550},
	{"/volume1/docker/immich", 38.2, 0.94, 330, 74_090},
	{"/volume1/docker/teddycloud", 6.1, 0.02, 30, 2_115},
	{"/volume1/homeassistant-backup", 21.3, 1.7, 450, 64},
	{"/volume1/Familie", 52.8, 0.03, 70, 18_377},
	{"/volume1/Software", 33.5, 0, 25, 4_120},
	{"/volume1/scans", 2.2, 0.01, 12, 1_302},
	{"/etc", 0.012, 0.001, 8, 2_940},
}

const gb = 1e9

// tagRun: the finished run of the day d days ago (d >= 1).
func tagRun(job string, day time.Time) (start, duration int64, fresh, up, total float64, failure bool) {
	key := day.Format("2006-01-02")
	hour, min := 2, 0
	scale := 1.0
	if job != "nach-remote" {
		hour, min, scale = 4, 30, 0.08
	}
	start = time.Date(day.Year(), day.Month(), day.Day(), hour, min, 12, 0, day.Location()).Unix()
	r := random(job, key)
	fresh = (0.15 + 2.6*r*r) * gb * scale
	if random(job, key, "gross") > 0.9 { // a film or a holiday's photos
		fresh += (8 + 22*random(job, key, "menge")) * gb * scale
	}
	up = fresh * (0.62 + 0.3*random(job, key, "dedup"))
	age := time.Since(day).Hours() / 24
	total = 1897*gb - age*0.9*gb
	if job != "nach-remote" {
		total = 21.3*gb - age*0.01*gb
	}
	duration = int64(900*scale + up/(3.9e6))
	failure = job == "nach-remote" && int(math.Round(age)) == 12
	return
}

func tagStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func daysList(job string, now time.Time) []obj {
	var out []obj
	today := tagStart(now)
	for d := 30; d >= 0; d-- {
		day := today.AddDate(0, 0, -d)
		e := obj{"day": day.Format("2006-01-02"), "new_b": 0, "uploaded_b": 0, "runs": 0, "error": 0}
		if d > 0 {
			_, _, fresh, up, _, fail := tagRun(job, day)
			if fail {
				e["runs"], e["error"], e["new_b"], e["uploaded_b"] = 1, 1, int64(fresh/3), int64(up/3)
			} else {
				e["runs"], e["new_b"], e["uploaded_b"] = 1, int64(fresh), int64(up)
			}
		}
		out = append(out, e)
	}
	return out
}

func lastRun(job string, now time.Time) obj {
	start, duration, fresh, up, total, _ := tagRun(job, tagStart(now).AddDate(0, 0, -1))
	return obj{"start": start, "end": start + duration, "rc": 0, "uploaded_b": int64(up), "read_b": int64(fresh), "total_b": int64(total)}
}

// laufend describes the run in progress: it started 38 minutes before the
// demo and starts over when it is through.
func (s *Source) running(now time.Time) (start int64, current obj, finished []obj, totals obj) {
	var total int64
	for _, q := range mockSources {
		total += q.seconds
	}
	elapsed := (now.Unix() - s.started + 38*60) % total
	if elapsed < 0 {
		elapsed += total
	}
	start = now.Unix() - elapsed
	var done, up, expected float64
	for _, q := range mockSources {
		expected += q.size * gb
	}
	finished = []obj{}
	rest := elapsed
	for i, q := range mockSources {
		fresh := q.fresh * gb
		if rest >= q.seconds {
			rest -= q.seconds
			done += q.size * gb
			up += fresh * 0.78
			finished = append(finished, obj{"source": q.path, "read_b": int64(fresh), "unchanged_b": int64(q.size*gb - fresh),
				"uploaded_b": int64(fresh * 0.78), "files": q.files, "seconds": q.seconds})
			continue
		}
		p := float64(rest) / float64(q.seconds)
		// unchanged files are checked quickly, new data takes the time
		read := fresh * p
		un := (q.size*gb - fresh) * math.Min(1, p*1.15)
		cur := read + un
		done += cur
		up += read * 0.78
		tempo := mockSendRate(start, now.Unix())
		current = obj{"source_no": i + 1, "sources": len(mockSources), "source": q.path,
			"read_b": int64(read), "unchanged_b": int64(un), "uploaded_b": int64(read * 0.78),
			"estimated_b": int64(q.size * gb), "percent": math.Round(1000*cur/(q.size*gb)) / 10,
			"rate_bps": int64(tempo), "remaining_s": q.seconds - rest, "as_of": now.Unix() - now.Unix()%20}
		break
	}
	totals = obj{"processed_b": int64(done), "uploaded_b": int64(up), "expected_b": int64(expected),
		"remaining_s": max(total-elapsed, 0)}
	return
}

func (s *Source) chronikBackups(now time.Time) obj {
	folder := make([]string, len(mockSources))
	for i, q := range mockSources {
		folder[i] = q.path
	}
	to := obj{"target": "10.213.218.2", "name": "nas2 (Remote)"}
	start, current, done, total := s.running(now)
	last := lastRun("nach-remote", now)
	today := tagStart(now)
	next := func(h, m int) int64 {
		t := today.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute)
		if !t.After(now) {
			t = t.AddDate(0, 0, 1)
		}
		return t.Unix()
	}
	ha := lastRun("ha-nach-remote", now)
	sourcesN, amountN, tempoN := s.mockAmount(now, start, now.Unix(), false, current, done)
	list := []obj{
		{"name": "nach-remote", "from": obj{"host": "nas1", "folders": folder}, "destination": to,
			"state": "running", "first_backup": false, "start": start, "next": next(2, 0),
			"current": current, "finished_sources": done, "total": total,
			"last_success": last["end"], "last_run": last, "days": daysList("nach-remote", now),
			"sources": sourcesN, "rate": tempoN},
		{"name": "ha-nach-remote", "from": obj{"host": "nas1", "folders": []string{"/volume1/homeassistant-backup"}}, "destination": to,
			"state": "waiting", "first_backup": false, "next": next(4, 30),
			"finished_sources": []obj{}, "total": obj{"processed_b": 0, "uploaded_b": 0, "expected_b": 0, "remaining_s": 0},
			"last_success": ha["end"], "last_run": ha, "days": daysList("ha-nach-remote", now),
			"rate": obj{"mean_bps": nil, "current_bps": nil, "peak_bps": nil, "active_s": 0}},
	}
	if cj := s.mockCloudJob(now); cj != nil {
		cj["total"].(obj)["expected_complete"], cj["total"].(obj)["sources_done"], cj["total"].(obj)["sources_total"] = true, 0, len(cj["from"].(obj)["folders"].([]string))
		list = append(list, cj)
	}
	for k, v := range amountN {
		list[0]["total"].(obj)[k] = v
	}
	for k, v := range (obj{"backed_up_b": 0, "open_b": 0, "percent": nil, "to_transfer_b_estimated": nil, "new_share": nil,
		"sources_done": 0, "sources_total": 1, "expected_complete": true, "expected_source": "estimated", "pass": false}) {
		list[1]["total"].(obj)[k] = v
	}
	bandwidth := mockBandwidth(now)
	history := s.mockHistory(now)
	for _, j := range list {
		j["bandwidth"], j["rate_history"] = bandwidth, history
	}
	// paused: the rest of the run stays visible, the schedule rests
	st := s.chronikSt()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, j := range list {
		if p := st.paused[j["name"].(string)]; p != nil {
			j["state"], j["paused_since"], j["next"] = "paused", p.since, int64(0)
			if p.current != nil {
				j["start"], j["current"], j["finished_sources"], j["total"] = p.start, p.current, p.done, p.total
				j["sources"], j["rate"] = p.sources, p.tempo
			} else {
				delete(j, "aktuell")
			}
		}
	}
	return obj{"jobs": list}
}

// SicherungPausieren pauses or resumes a job in the demo (the run in progress
// is frozen at its current state, like the real script stops it).
func (s *Source) BackupPause(_ context.Context, job, action string) error {
	if err := priv.CheckBackupName(job, action); err != nil {
		return err
	}
	if job != "nach-remote" && job != "ha-nach-remote" && job != "cloud" {
		return model.Errorf(model.KindNotFound, "backup job %q does not exist", job)
	}
	st := s.chronikSt()
	now := time.Now()
	st.mu.Lock()
	defer st.mu.Unlock()
	if action == "resume" {
		delete(st.paused, job)
		return nil
	}
	if st.paused[job] != nil {
		return nil
	}
	p := &paused{since: now.Unix(), done: []obj{}}
	if job == "nach-remote" {
		var a obj
		p.start, a, p.done, p.total = s.running(now)
		a["rate_bps"], a["remaining_s"] = int64(0), int64(0)
		p.current = a
		p.total["remaining_s"] = int64(0)
		p.sources, p.amount, p.tempo = s.mockAmount(now, p.start, now.Unix(), true, a, p.done)
		for k, v := range p.amount {
			p.total[k] = v
		}
	}
	st.paused[job] = p
	return nil
}

// ---------------- amount, speed and limit of the tunnel ----------------

const mockLine = 41_400_000 // bit/s of upload, as the router reports it

// mockDrossel: the limit of the tunnel at a time (50 % by day, 80 % from 1 to 6 o'clock).
func mockThrottle(t time.Time) (bit int64, share int) {
	share = 50
	if h := t.Hour(); h >= 1 && h < 6 {
		share = 80
	}
	return mockLine * int64(share) / 100, share
}

// mockSendeRate: bytes per second the running run sends at time t (beginn =
// start of the run): the new data of the source in progress, below the limit.
func mockSendRate(start, t int64) float64 {
	rest := t - start
	for _, q := range mockSources {
		if rest < q.seconds {
			bit, _ := mockThrottle(time.Unix(t, 0))
			limit := float64(bit) / 8
			// several streams keep the tunnel busy even while small sources are hashed
			r := math.Max(q.fresh*gb*0.78/float64(max(q.seconds, 1)), 0.35*limit) + 0.04*limit*math.Sin(float64(t)/55)
			return math.Min(r, 0.97*limit)
		}
		rest -= q.seconds
	}
	return 0
}

// mockLaufFenster: when the run sent (until now, or until the pause).
func (s *Source) mockRunWindow(now time.Time) (from, to int64) {
	st := s.chronikSt()
	st.mu.Lock()
	p := st.paused["nach-remote"]
	st.mu.Unlock()
	if p != nil {
		return p.start, p.since
	}
	start, _, _, _ := s.running(now)
	return start, now.Unix()
}

// txWert: the tunnel's send rate at a time: the run's rate inside its window [von, bis], else the usual series.
func txValue(t, step, from, to int64) (v, peak float64, ok bool) {
	if t >= from && t <= to {
		v = math.Round(mockSendRate(from, t))
		return v, math.Round(v * (1.01 + 0.04*random("tx", t))), true
	}
	return mockValue("net.wg-remote.tx", t, step)
}

// mockMenge: the figures of the amount view, like the API computes them (state at stand).
func (s *Source) mockAmount(stand time.Time, start, to int64, paused bool, current obj, done []obj) (sources []obj, amount obj, tempo obj) {
	var expected, backedUp, up, fTot, fUp float64
	running, _ := current["source"].(string)
	sources = []obj{}
	nDone := 0
	for _, q := range mockSources {
		size := q.size * gb
		expected += size
		z := obj{"source": q.path[strings.LastIndex(q.path, "/")+1:], "path": q.path, "size_b": int64(size), "backed_up_b": int64(0),
			"uploaded_b": int64(0), "percent": 0.0, "state": "open", "size_from": "estimated"}
		for _, f := range done {
			if f["source"] == q.path {
				g := float64(f["read_b"].(int64) + f["unchanged_b"].(int64))
				h := float64(f["uploaded_b"].(int64))
				z["backed_up_b"], z["uploaded_b"], z["percent"], z["state"], z["files"], z["size_from"] = int64(g), int64(h), 100.0, "done", q.files, "done"
				backedUp += g
				up += h
				fTot += g
				fUp += h
				nDone++
			}
		}
		if q.path == running {
			g := float64(current["read_b"].(int64) + current["unchanged_b"].(int64))
			h := float64(current["uploaded_b"].(int64))
			z["backed_up_b"], z["uploaded_b"], z["percent"] = int64(g), int64(h), math.Round(1000*g/size)/10
			z["state"] = "running"
			if paused {
				z["state"] = "halted"
			}
			backedUp += g
			up += h
		}
		sources = append(sources, z)
	}
	open := math.Max(expected-backedUp, 0)
	share := fUp / math.Max(fTot, 1)
	zu := int64(open*share + 0.5)
	amount = obj{"processed_b": int64(backedUp), "uploaded_b": int64(up), "backed_up_b": int64(backedUp), "open_b": int64(open),
		"percent": math.Round(1000*backedUp/expected) / 10, "to_transfer_b_estimated": zu, "new_share": share,
		"sources_done": nDone, "sources_total": len(mockSources), "expected_complete": true, "expected_source": "estimated", "pass": true}
	// speed: average of the whole run, now (last 5 minutes), peak
	active := math.Max(float64(stand.Unix()-start), 1)
	mean := int64(up / active)
	var sum, peak float64
	n := 0
	for t := stand.Unix() - 300; t <= stand.Unix(); t += 60 {
		v, _, _ := txValue(t, 60, start, to)
		sum += v
		n++
	}
	for t := start; t <= stand.Unix(); t += 60 {
		_, pk, _ := txValue(t, 60, start, to)
		peak = math.Max(peak, pk)
	}
	tempo = obj{"mean_bps": mean, "current_bps": int64(sum / float64(n)), "peak_bps": int64(peak), "active_s": int64(active), "since": start,
		"current_at": stand.Unix(), "series": "net.wg-remote.tx"}
	if mean > 0 && zu > 0 {
		tempo["remaining_s_rough"] = zu / mean
	}
	return
}

// mockGrenzen: the limit of the last 24 hours, a value at the start and at every change.
func mockLimits(now time.Time) [][2]int64 {
	var out [][2]int64
	t := now.Add(-24 * time.Hour)
	for !t.After(now) {
		if b, _ := mockThrottle(t); len(out) == 0 || out[len(out)-1][1] != b {
			out = append(out, [2]int64{t.Unix(), b})
		}
		t = time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
	}
	return out
}

func mockBandwidth(now time.Time) obj {
	bit, share := mockThrottle(now)
	return obj{"interface": "wg-remote", "present": true, "known": true, "throttle_bit_s": bit, "share_percent": share,
		"line_bit_s": mockLine, "limit_history": mockLimits(now), "schedule": obj{"day_share": 50, "night_share": 80, "night_from": 1, "night_to": 6},
		"priority": obj{"kind": "none", "qdisc": "tbf", "text": "Keine Prioritätsmarkierung (DSCP) und keine Prioritätsklassen auf wg-remote gesetzt (Warteschlange tbf). Videotelefonie wird durch die Drossel geschützt, nicht durch Vorrang."}}
}

func (s *Source) mockHistory(now time.Time) obj {
	const step = 300
	to := now.Unix()
	from, end := s.mockRunWindow(now)
	pts := [][3]float64{}
	for t := (to-86400)/step*step + step; t < to-step; t += step {
		if age := to - t; age > 3*86400+3600 && age < 3*86400+3*3600 {
			continue
		}
		if v, peak, ok := txValue(t, step, from, end); ok {
			pts = append(pts, [3]float64{float64(t), v, peak})
		}
	}
	return obj{"series": "net.wg-remote.tx", "from": to - 86400, "to": to, "step": step, "points": pts}
}

// ---------------- updates ----------------

type mockUpdate struct {
	T         int64  `json:"t"`
	Art       string `json:"kind"`
	Name      string `json:"name"`
	Alt       string `json:"old,omitempty"`
	Fresh     string `json:"new,omitempty"`
	Action    string `json:"action"`
	Published int64  `json:"published,omitempty"`
	Delay     int64  `json:"delay_s,omitempty"`
	Auto      bool   `json:"auto"`
	Result    string `json:"result"`
}

type mockMonth struct {
	Month  string `json:"month"`
	Count  int    `json:"count"`
	Median int64  `json:"delay_median_s"`
}

type mockUpdates struct {
	Entries    []mockUpdate `json:"entries"`
	Statistics struct {
		Count   int         `json:"count"`
		Median  int64       `json:"delay_median_s"`
		Max     int64       `json:"delay_max_s"`
		JeMonth []mockMonth `json:"per_month"`
	} `json:"statistics"`
}

var mockPackages = []struct{ name, base string }{
	{"openssl", "3.5.4-1~deb13u"}, {"libssl3t64", "3.5.4-1~deb13u"}, {"openssh-server", "1:10.0p1-7+deb13u"},
	{"linux-image-amd64", "6.12.57-"}, {"systemd", "257.9-1~deb13u"}, {"samba", "2:4.22.6+dfsg-0+deb13u"},
	{"nginx", "1.26.3-3+deb13u"}, {"docker-ce", "5:29.0."}, {"containerd.io", "2.2."}, {"libc6", "2.41-12+deb13u"},
	{"curl", "8.14.1-2+deb13u"}, {"tzdata", "2025c-0+deb13u"}, {"sudo", "1.9.16p2-3+deb13u"},
	{"libvirt-daemon", "11.3.0-3+deb13u"}, {"smartmontools", "7.4-3+deb13u"}, {"nasportal", "0.7."},
}

func median(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	v = slices.Clone(v)
	slices.Sort(v)
	if n := len(v); n%2 == 0 {
		return (v[n/2-1] + v[n/2]) / 2
	}
	return v[len(v)/2]
}

// mockUpdateLog: every third day or so something was installed, over a year.
func mockUpdateLog(now time.Time) []mockUpdate {
	var out []mockUpdate
	today := tagStart(now)
	versions := map[string]int{}
	for d := 364; d >= 0; d-- {
		day := today.AddDate(0, 0, -d)
		key := day.Format("2006-01-02")
		if random(key, "tag") > 0.34 && d != 1 {
			continue
		}
		manual := random(key, "manuell") > 0.88
		t := day.Add(6*time.Hour + time.Duration(random(key, "uhr")*40)*time.Minute)
		if manual {
			t = day.Add(19*time.Hour + time.Duration(random(key, "uhr")*90)*time.Minute)
		}
		if t.After(now) {
			continue
		}
		n := 1 + int(random(key, "wieviel")*4)
		start := int(random(key, "welche") * float64(len(mockPackages)))
		for i := range n {
			p := mockPackages[(start+i*5)%len(mockPackages)]
			if versions[p.name] == 0 {
				versions[p.name] = 1
			}
			r := random(key, p.name)
			delay := int64(3*3600 + r*r*5*86400)
			if r > 0.93 {
				delay = int64((14 + 30*random(key, p.name, "lang")) * 86400)
			}
			out = append(out, mockUpdate{T: t.Unix() + int64(i*7), Art: "package", Name: p.name,
				Alt: p.base + strconv.Itoa(versions[p.name]), Fresh: p.base + strconv.Itoa(versions[p.name]+1),
				Action: "upgrade", Published: t.Unix() - delay, Delay: delay, Auto: !manual, Result: "ok"})
			versions[p.name]++
		}
	}
	// app updates by the nightly updater
	app := func(days int, name, alt, fresh, result string, delay int64, auto bool) {
		t := today.AddDate(0, 0, -days).Add(3*time.Hour + 40*time.Minute).Unix()
		if t > now.Unix() {
			t -= 86400
		}
		out = append(out, mockUpdate{T: t, Art: "app", Name: name, Alt: alt, Fresh: fresh, Action: "upgrade",
			Published: t - delay, Delay: delay, Auto: auto, Result: result})
	}
	app(2, "immich", "v2.3.1", "v2.4.0", "ok", 2*86400+7200, true)
	app(5, "paperless", "2.19.5", "2.19.6", "ok", 86400+3600, true)
	app(9, "teddycloud", "0.6.4", "0.6.5", "rolled_back", 4*86400, true)
	app(16, "dockge", "1.4.2", "1.5.0", "reported_only", 11*86400, true)
	app(23, "immich", "v2.2.3", "v2.3.1", "ok", 3*86400, true)
	app(41, "paperless", "2.19.2", "2.19.5", "ok", 2*86400, true)
	app(77, "teddycloud", "0.6.3", "0.6.4", "ok", 9*86400, false)
	out = append(out, mockUpdate{T: today.AddDate(0, 0, -33).Add(20 * time.Hour).Unix(), Art: "package", Name: "kopia",
		Fresh: "0.21.1", Action: "install", Published: today.AddDate(0, 0, -60).Unix(), Delay: 27*86400 + 20*3600, Result: "ok"})
	out = append(out, mockUpdate{T: today.AddDate(0, 0, -52).Add(21 * time.Hour).Unix(), Art: "package", Name: "exim4-base",
		Alt: "4.98.2-1", Action: "remove", Result: "ok"})
	slices.SortStableFunc(out, func(a, b mockUpdate) int { return int(b.T - a.T) })
	return out
}

func chronikUpdates(now time.Time, from, to int64, limit int) mockUpdates {
	res := mockUpdates{Entries: []mockUpdate{}}
	res.Statistics.JeMonth = []mockMonth{}
	var all []int64
	months := map[string][]int64{}
	counts := map[string]int{}
	for _, u := range mockUpdateLog(now) {
		if u.T < from || u.T > to {
			continue
		}
		res.Statistics.Count++
		m := time.Unix(u.T, 0).Format("2006-01")
		counts[m]++
		if u.Delay > 0 {
			all = append(all, u.Delay)
			months[m] = append(months[m], u.Delay)
			res.Statistics.Max = max(res.Statistics.Max, u.Delay)
		}
		if limit == 0 || len(res.Entries) < limit {
			res.Entries = append(res.Entries, u)
		}
	}
	res.Statistics.Median = median(all)
	for m, n := range counts {
		res.Statistics.JeMonth = append(res.Statistics.JeMonth, mockMonth{m, n, median(months[m])})
	}
	slices.SortFunc(res.Statistics.JeMonth, func(a, b mockMonth) int { return strings.Compare(a.Month, b.Month) })
	return res
}

// ---------------- performance series ----------------

var mockUnits = []struct {
	name     string
	cpu, mem float64 // typical percent / bytes
}{
	{"immich_server", 6.5, 720e6}, {"immich_postgres", 1.4, 410e6}, {"immich_machine_learning", 2.1, 1250e6},
	{"paperless-webserver", 3.2, 640e6}, {"teddycloud", 0.3, 48e6}, {"libvirt-homeassistant", 8.4, 4100e6},
	{"smbd.service", 1.8, 96e6}, {"kopia-nach-remote.service", 11.5, 520e6}, {"nginx.service", 0.2, 24e6},
	{"docker.service", 0.9, 130e6}, {"nasportal.service", 0.4, 31e6}, {"ananas-chronik.service", 0.2, 22e6},
}

func chronikSeries(now time.Time, prefix string) []obj {
	var out []obj
	add := func(name, unit string, days int) {
		if strings.HasPrefix(name, prefix) {
			out = append(out, obj{"name": name, "unit": unit, "first": now.Unix() - int64(days)*86400, "last": now.Unix() - 20})
		}
	}
	for _, n := range []struct{ name, unit string }{
		{"sys.cpu", "%"}, {"sys.load1", ""}, {"sys.mem_used", "B"}, {"sys.swap", "B"}, {"sys.temp.cpu", "°C"},
		{"sys.disk.sda.temp", "°C"}, {"net.eth0.rx", "B/s"}, {"net.eth0.tx", "B/s"}, {"net.wg-remote.rx", "B/s"},
		{"net.wg-remote.tx", "B/s"}, {"disk.sda.read", "B/s"}, {"disk.sda.write", "B/s"},
		{"fs.root.used", "B"}, {"fs.root.free", "B"}, {"fs.volume1.used", "B"}, {"fs.volume1.free", "B"},
	} {
		add(n.name, n.unit, 212)
	}
	for _, app := range []string{"paperless-ngx", "vaultwarden", "uptime-kuma"} {
		for _, m := range []struct{ n, u string }{{"cpu", "%"}, {"mem", "B"}, {"net_rx", "B/s"}, {"net_tx", "B/s"}, {"io_read", "B/s"}, {"io_write", "B/s"}} {
			add("app."+app+"."+m.n, m.u, 30)
		}
	}
	// VM memory: homeassistant reports balloon statistics (guest usage), debian-test does not
	for _, m := range []string{"vm.homeassistant.mem_assigned", "vm.homeassistant.mem_rss", "vm.homeassistant.mem_used", "vm.debian-test.mem_assigned", "vm.debian-test.mem_rss"} {
		add(m, "B", 30)
	}
	for _, u := range mockUnits {
		add("proc."+u.name+".cpu", "%", 212)
		add("proc."+u.name+".mem", "B", 212)
	}
	return out
}

// mockWert: value and peak of a series for the bucket at t.
func mockValue(name string, t, step int64) (float64, float64, bool) {
	hour := float64(time.Unix(t, 0).Hour()) + float64(time.Unix(t, 0).Minute())/60
	night := math.Exp(-math.Pow(hour-2.8, 2) / 2.5) // the backup window
	evening := math.Exp(-math.Pow(hour-20, 2) / 8)  // streaming in the evening
	r := random(name, t/max(step, 300))
	r2 := random(name, t, "fein")
	wave := 0.5 + 0.5*math.Sin(float64(t)/(3600*7)+random(name)*6)
	v := 0.0
	switch {
	case name == "sys.cpu":
		v = 5 + 6*r + 3*r2 + 34*night + 14*evening
	case name == "sys.load1":
		v = 0.15 + 0.25*r + 1.4*night + 0.5*evening
	case name == "sys.mem_used":
		v = 6.1e9 + 6e8*wave + 2e8*r + 5e8*night
	case name == "sys.swap":
		v = 1.1e8 + 4e7*wave
	case name == "sys.temp.cpu":
		v = 41 + 3*r + 11*night + 4*evening + 3*math.Sin(float64(t)/(86400*30))
	case strings.HasPrefix(name, "sys.disk."):
		v = 33 + 1.5*r + 5*night + 2*math.Sin(float64(t)/(86400*30))
	case name == "net.eth0.rx":
		v = 4e4 + 3e5*r*r + 9e5*evening
	case name == "net.eth0.tx":
		v = 6e4 + 4e5*r*r + 4.4e6*night + 7e6*evening*r
	case name == "net.wg-remote.rx":
		v = 800 + 1500*r + 9e4*night
	case name == "net.wg-remote.tx":
		v = 900 + 2000*r + 3.7e6*night
	case name == "disk.sda.read":
		v = 6e4 + 8e5*r*r*r + 6.2e7*night*r
	case name == "disk.sda.write":
		v = 3e5 + 9e5*r*r + 5e6*evening*r
	case name == "fs.root.used":
		v = 17.8e9 + 1.4e9*wave
	case name == "fs.root.free":
		v = 52e9 - (17.8e9 + 1.4e9*wave)
	case name == "fs.volume1.used", name == "fs.volume1.free":
		v = 2.14e12 - float64(time.Now().Unix()-t)/86400*1.1e9
		if name == "fs.volume1.free" {
			v = 3.93e12 - v
		}
	case strings.HasPrefix(name, "vm."):
		switch name {
		case "vm.homeassistant.mem_assigned":
			v = 4096 * 1048576
		case "vm.homeassistant.mem_rss":
			v = 3900e6 + 1e8*wave
		case "vm.homeassistant.mem_used":
			v = 1.3e9 + 2e8*wave + 5e7*r
		case "vm.debian-test.mem_assigned":
			v = 1024 * 1048576
		case "vm.debian-test.mem_rss":
			v = 6e8 + 1e8*wave
		default:
			return 0, 0, false
		}
	case strings.HasPrefix(name, "app."):
		// app.<id>.<metric>: any app id, the metric decides the shape
		i := strings.LastIndex(name, ".")
		base := 0.4 + 2.5*random(name[:i])
		switch name[i+1:] {
		case "cpu":
			v = base * (0.6 + 0.8*wave + 0.5*r)
		case "mem":
			v = (40 + 400*random(name[:i], "mem")) * 1e6 * (0.95 + 0.08*wave)
		case "net_rx":
			v = 2e3 + 2e4*r*r*base
		case "net_tx":
			v = 1e3 + 1e4*r*r*base
		case "io_read":
			v = 5e3 + 3e5*r*r*r*base
		case "io_write":
			v = 2e4 + 2e5*r*r*base + 3e6*night*r
		default:
			return 0, 0, false
		}
	case strings.HasPrefix(name, "proc."):
		rest := strings.TrimPrefix(name, "proc.")
		for _, u := range mockUnits {
			switch rest {
			case u.name + ".cpu":
				v = u.cpu * (0.55 + 0.6*wave + 0.5*r + 0.05*r2)
				if strings.HasPrefix(u.name, "kopia") {
					v = 0.1 + 26*night
				}
			case u.name + ".mem":
				v = u.mem * (0.92 + 0.1*wave + 0.04*r)
			}
		}
		if v == 0 {
			return 0, 0, false
		}
	default:
		return 0, 0, false
	}
	peak := v * (1.05 + 0.5*r2*r2)
	if step <= 60 {
		peak = v
	}
	if strings.HasSuffix(name, ".mem_assigned") {
		peak = v
	}
	if name == "sys.cpu" {
		peak = math.Min(peak, 100)
	}
	return math.Round(v*100) / 100, math.Round(peak*100) / 100, true
}

func (s *Source) chronikPoints(now time.Time, names []string, from, to, step int64) obj {
	to = min(to, now.Unix())
	from = max(from, now.Unix()-212*86400)
	if step <= 0 {
		for _, c := range []int64{60, 120, 300, 900, 1800, 3600, 4 * 3600, 12 * 3600, 86400} {
			step = c
			if (to-from)/c <= 600 {
				break
			}
		}
	}
	// raw data is kept for 31 days, older data in 15 minute steps
	if from < now.Unix()-31*86400 {
		step = max(step, 900)
	}
	step = max(step, 60)
	series := obj{}
	tx0, tx1 := s.mockRunWindow(now)
	for _, name := range names {
		if strings.HasPrefix(name, "backup.") {
			series[name] = backupPoints(now, name, from, to)
			continue
		}
		pts := [][3]float64{}
		for t := (from/step + 1) * step; t <= to && len(pts) < 5000; t += step {
			// a short gap: the NAS was switched off for maintenance
			if age := now.Unix() - t; age > 3*86400+3600 && age < 3*86400+3*3600 {
				continue
			}
			value := mockValue
			if name == "net.wg-remote.tx" {
				value = func(_ string, t, step int64) (float64, float64, bool) { return txValue(t, step, tx0, tx1) }
			}
			if v, peak, ok := value(name, t, step); ok {
				pts = append(pts, [3]float64{float64(t), v, peak})
			}
		}
		series[name] = pts
	}
	return obj{"step": step, "series": series}
}

// sicherungsPunkte: one point per successful run (sicherung.<job>.<value>).
func backupPoints(now time.Time, name string, from, to int64) [][3]float64 {
	parts := strings.Split(name, ".")
	pts := [][3]float64{}
	if len(parts) != 3 || (parts[1] != "nach-remote" && parts[1] != "ha-nach-remote") {
		return pts
	}
	today := tagStart(now)
	for d := 30; d >= 1; d-- {
		start, duration, fresh, up, total, fail := tagRun(parts[1], today.AddDate(0, 0, -d))
		if fail || start < from || start > to {
			continue
		}
		v, ok := map[string]float64{"new_b": fresh, "uploaded_b": up, "total_b": total, "duration_s": float64(duration)}[parts[2]]
		if !ok {
			break
		}
		pts = append(pts, [3]float64{float64(start), math.Round(v), math.Round(v)})
	}
	return pts
}

// mockLaeufe: the finished runs as events "backup.run" (newest first).
func mockRuns(now time.Time, from int64, limit int) []obj {
	var out []obj
	today := tagStart(now)
	for d := 1; d <= 30; d++ {
		day := today.AddDate(0, 0, -d)
		for _, job := range []string{"nach-remote", "ha-nach-remote"} {
			start, duration, fresh, up, total, fail := tagRun(job, day)
			if start < from {
				continue
			}
			folder := []string{"/volume1/homeassistant-backup"}
			if job == "nach-remote" {
				folder = nil
				for _, q := range mockSources {
					folder = append(folder, q.path)
				}
			}
			rc, end := 0, start+duration
			if fail {
				rc, end, fresh, up = 1, start+300, fresh/3, up/3
			}
			n := float64(len(folder))
			sources := []obj{}
			for _, o := range folder {
				sources = append(sources, obj{"path": o, "read_b": int64(fresh / n), "unchanged_b": int64((total - fresh) / n), "uploaded_b": int64(up / n), "files": 1000, "seconds": duration / int64(n)})
			}
			out = append(out, obj{"id": 5000 + d*2, "t": end, "kind": "backup.run",
				"data": obj{"job": job, "start": start, "end": end, "rc": rc, "folders": folder, "sources": sources}})
		}
	}
	slices.SortFunc(out, func(a, b obj) int { return int(b["t"].(int64) - a["t"].(int64)) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

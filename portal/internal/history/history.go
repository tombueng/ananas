// Package history keeps the resource history: 1-minute averages for 48 hours
// and 15-minute averages for 30 days. Values live in fixed ring buffers in
// RAM (float32, about 12 KB per series and tier) and are appended to small
// JSON-lines files every 10 minutes, so the SSD sees only a few KB per
// flush. Files rotate daily; old ones are deleted.
package history

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/model"
)

const (
	MinuteSlots  = 48 * 60     // 48 h of 1-minute points
	QuarterSlots = 30 * 24 * 4 // 30 days of 15-minute points
	FlushEvery   = 10 * time.Minute
	MaxPoints    = 300
)

type tier struct {
	res   int64
	size  int
	times []int64
	data  map[string][]float32
}

func newTier(res int64, size int) *tier {
	return &tier{res: res, size: size, times: make([]int64, size), data: map[string][]float32{}}
}

func nanSlice(n int) []float32 {
	s := make([]float32, n)
	for i := range s {
		s[i] = float32(math.NaN())
	}
	return s
}

// put stores the values of bucket ts (aligned to res).
func (t *tier) put(ts int64, vals map[string]float64) {
	slot := int((ts / t.res) % int64(t.size))
	if t.times[slot] != ts {
		for _, s := range t.data {
			s[slot] = float32(math.NaN())
		}
		t.times[slot] = ts
	}
	for k, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		s, ok := t.data[k]
		if !ok {
			s = nanSlice(t.size)
			t.data[k] = s
		}
		s[slot] = float32(v)
	}
}

func (t *tier) get(name string, ts int64) (float64, bool) {
	slot := int((ts / t.res) % int64(t.size))
	if t.times[slot] != ts {
		return 0, false
	}
	s, ok := t.data[name]
	if !ok || math.IsNaN(float64(s[slot])) {
		return 0, false
	}
	return float64(s[slot]), true
}

type acc struct {
	sum float64
	n   int
}

type line struct {
	T int64              `json:"t"`
	V map[string]float64 `json:"v"`
}

// Recorder collects samples and answers queries. Safe for concurrent use.
type Recorder struct {
	Dir string // "" = keep in RAM only (mock, tests)

	mu        sync.Mutex
	min, qtr  *tier
	acc       map[string]*acc
	accStart  int64
	qacc      map[string]*acc
	qStart    int64
	pend1     []line
	pend15    []line
	lastFlush time.Time
}

func New(dir string) *Recorder {
	return &Recorder{Dir: dir, min: newTier(60, MinuteSlots), qtr: newTier(900, QuarterSlots),
		acc: map[string]*acc{}, qacc: map[string]*acc{}, lastFlush: time.Now()}
}

func average(m map[string]*acc) map[string]float64 {
	out := make(map[string]float64, len(m))
	for k, a := range m {
		if a.n > 0 {
			out[k] = a.sum / float64(a.n)
		}
	}
	return out
}

func addAll(m map[string]*acc, vals map[string]float64) {
	for k, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		a := m[k]
		if a == nil {
			a = &acc{}
			m[k] = a
		}
		a.sum += v
		a.n++
	}
}

// Add records one sample (gauges and rates) taken at t.
func (r *Recorder) Add(t time.Time, vals map[string]float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	minute := t.Unix() - t.Unix()%60
	if r.accStart != 0 && minute != r.accStart {
		r.closeMinuteLocked()
	}
	if r.accStart == 0 || minute != r.accStart {
		r.accStart = minute
	}
	addAll(r.acc, vals)
}

func (r *Recorder) closeMinuteLocked() {
	avg := average(r.acc)
	r.acc = map[string]*acc{}
	if len(avg) == 0 {
		return
	}
	ts := r.accStart
	r.min.put(ts, avg)
	r.pend1 = append(r.pend1, line{T: ts, V: round(avg)})
	q := ts - ts%900
	if r.qStart != 0 && q != r.qStart {
		qa := average(r.qacc)
		r.qacc = map[string]*acc{}
		if len(qa) > 0 {
			r.qtr.put(r.qStart, qa)
			r.pend15 = append(r.pend15, line{T: r.qStart, V: round(qa)})
		}
	}
	if r.qStart == 0 || q != r.qStart {
		r.qStart = q
	}
	addAll(r.qacc, avg)
}

func round(m map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(m))
	for k, v := range m {
		switch {
		case math.Abs(v) >= 1000:
			out[k] = math.Round(v)
		default:
			out[k] = math.Round(v*100) / 100
		}
	}
	return out
}

// Due reports whether a flush is due.
func (r *Recorder) Due(now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return now.Sub(r.lastFlush) >= FlushEvery
}

// Flush appends finished points to the files and removes old files.
func (r *Recorder) Flush(now time.Time) error {
	r.mu.Lock()
	p1, p15 := r.pend1, r.pend15
	r.pend1, r.pend15 = nil, nil
	r.lastFlush = now
	r.mu.Unlock()
	if r.Dir == "" {
		return nil
	}
	if err := os.MkdirAll(r.Dir, 0o750); err != nil {
		return err
	}
	if err := appendLines(r.Dir, "1m", p1); err != nil {
		return err
	}
	if err := appendLines(r.Dir, "15m", p15); err != nil {
		return err
	}
	return prune(r.Dir, now)
}

func fileFor(dir, prefix string, ts int64) string {
	return filepath.Join(dir, prefix+"-"+time.Unix(ts, 0).UTC().Format("20060102")+".jsonl")
}

func appendLines(dir, prefix string, lines []line) error {
	byFile := map[string][]line{}
	for _, l := range lines {
		f := fileFor(dir, prefix, l.T)
		byFile[f] = append(byFile[f], l)
	}
	for f, ls := range byFile {
		fh, err := os.OpenFile(f, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o640)
		if err != nil {
			return err
		}
		w := bufio.NewWriter(fh)
		for _, l := range ls {
			b, _ := json.Marshal(l)
			w.Write(append(b, '\n'))
		}
		if err := w.Flush(); err != nil {
			fh.Close()
			return err
		}
		if err := fh.Close(); err != nil {
			return err
		}
	}
	return nil
}

// prune deletes 1m files older than 3 days and 15m files older than 32 days.
func prune(dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		var keep time.Duration
		switch {
		case strings.HasPrefix(name, "1m-"):
			keep = 3 * 24 * time.Hour
		case strings.HasPrefix(name, "15m-"):
			keep = 32 * 24 * time.Hour
		default:
			continue
		}
		day := strings.TrimSuffix(name[strings.IndexByte(name, '-')+1:], ".jsonl")
		d, err := time.Parse("20060102", day)
		if err != nil {
			continue
		}
		if now.Sub(d) > keep {
			os.Remove(filepath.Join(dir, name))
		}
	}
	return nil
}

// Load reads the files back into the ring buffers (at start-up).
func (r *Recorder) Load(now time.Time) error {
	if r.Dir == "" {
		return nil
	}
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		var t *tier
		var keep int64
		switch {
		case strings.HasPrefix(name, "1m-"):
			t, keep = r.min, 48*3600
		case strings.HasPrefix(name, "15m-"):
			t, keep = r.qtr, 30*86400
		default:
			continue
		}
		f, err := os.Open(filepath.Join(r.Dir, name))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			var l line
			if json.Unmarshal(sc.Bytes(), &l) != nil || l.T%t.res != 0 || now.Unix()-l.T > keep {
				continue
			}
			t.put(l.T, l.V)
		}
		f.Close()
	}
	return nil
}

// Seed fills the rings with generated values (mock mode).
func (r *Recorder) Seed(now time.Time, gen func(t time.Time) map[string]float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	end := now.Unix() - now.Unix()%60
	for ts := end - 48*3600; ts < end; ts += 60 {
		r.min.put(ts, gen(time.Unix(ts, 0)))
	}
	qend := now.Unix() - now.Unix()%900
	for ts := qend - 30*86400; ts < qend; ts += 900 {
		r.qtr.put(ts, gen(time.Unix(ts, 0)))
	}
}

// ---------------- queries ----------------

// Metrics maps a metric name to its series prefix and unit.
var Metrics = map[string]struct{ Prefix, Unit string }{
	"cpu":  {"cpu", "%"},
	"mem":  {"mem", "B"},
	"load": {"load", ""},
	"net":  {"net.", "B/s"},
	"disk": {"disk.", "B/s"},
	"temp": {"temp.", "°C"},
	"fan":  {"fan", "%"},
	"fs":   {"fs.", "B"},
}

var ranges = map[string]struct {
	dur     int64
	quarter bool
}{
	"1h": {3600, false}, "6h": {6 * 3600, false}, "24h": {86400, false}, "48h": {2 * 86400, false},
	"7d": {7 * 86400, true}, "30d": {30 * 86400, true},
}

func matches(series, prefix string) bool {
	if strings.HasSuffix(prefix, ".") {
		return strings.HasPrefix(series, prefix)
	}
	return series == prefix
}

// Query returns the series of one or more metrics (comma-separated) over a
// range, averaged down to at most MaxPoints points.
func (r *Recorder) Query(metric, rng string, now time.Time) (model.History, error) {
	rd, ok := ranges[rng]
	if !ok {
		return model.History{}, model.Errorf(model.KindInvalid, "range must be 1h, 6h, 24h, 48h, 7d or 30d")
	}
	var prefixes []string
	units := map[string]string{}
	for _, m := range strings.Split(metric, ",") {
		md, ok := Metrics[strings.TrimSpace(m)]
		if !ok {
			return model.History{}, model.Errorf(model.KindInvalid, "unknown metric %q", m)
		}
		prefixes = append(prefixes, md.Prefix)
		units[strings.TrimSpace(m)] = md.Unit
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.min
	if rd.quarter {
		t = r.qtr
	}
	end := now.Unix() - now.Unix()%t.res
	start := end - rd.dur
	n := int(rd.dur / t.res)
	bucket := (n + MaxPoints - 1) / MaxPoints
	out := model.History{Metric: metric, Range: rng, Resolution: int(t.res) * bucket, From: start, To: end,
		Series: map[string][]model.HistoryPoint{}, Units: units}
	for name := range t.data {
		want := false
		for _, p := range prefixes {
			want = want || matches(name, p)
		}
		if !want {
			continue
		}
		pts := make([]model.HistoryPoint, 0, n/bucket+1)
		for b := start; b < end; b += t.res * int64(bucket) {
			sum, cnt := 0.0, 0
			for i := 0; i < bucket; i++ {
				if v, ok := t.get(name, b+int64(i)*t.res); ok {
					sum += v
					cnt++
				}
			}
			ts := float64(b)
			p := model.HistoryPoint{&ts, nil}
			if cnt > 0 {
				v := math.Round(sum/float64(cnt)*100) / 100
				p[1] = &v
			}
			pts = append(pts, p)
		}
		out.Series[name] = pts
	}
	return out, nil
}

// SeriesNames lists all known series (for /api/history without metric).
func (r *Recorder) SeriesNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]bool{}
	for k := range r.min.data {
		seen[k] = true
	}
	for k := range r.qtr.data {
		seen[k] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// String is for debugging.
func (r *Recorder) String() string {
	return fmt.Sprintf("history(%d series)", len(r.SeriesNames()))
}

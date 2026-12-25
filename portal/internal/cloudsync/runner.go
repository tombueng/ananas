package cloudsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// StreamFunc starts a program, copies its output (standard output and error together) to w and returns the exit
// code. Tests replace it.
type StreamFunc func(ctx context.Context, w io.Writer, name string, args ...string) (int, error)

// execStream is the real StreamFunc: a minimal environment, SIGTERM when the context ends (rclone then stops
// cleanly), a hard stop 30 seconds later.
func (s *Service) execStream(ctx context.Context, w io.Writer, name string, args ...string) (int, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + s.homeDir(), "XDG_CACHE_HOME=" + filepath.Join(s.dir(), "cache")}
	c.Stdout, c.Stderr = w, w
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 30 * time.Second
	err := c.Run()
	if err == nil {
		return 0, nil
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), nil
	}
	return -1, err
}

func (s *Service) stream() StreamFunc {
	if s.Stream != nil {
		return s.Stream
	}
	return s.execStream
}

// lineWriter splits what rclone writes into lines.
type lineWriter struct {
	buf []byte
	fn  func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.fn(strings.TrimRight(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 1<<20 { // a line that never ends
		w.fn(string(w.buf))
		w.buf = nil
	}
	return len(p), nil
}

func (w *lineWriter) flush() {
	if len(w.buf) > 0 {
		w.fn(string(w.buf))
		w.buf = nil
	}
}

// rcloneLine is one line of --use-json-log.
type rcloneLine struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Object string `json:"object"`
	Time   string `json:"time"`
	Stats  *struct {
		Bytes       int64   `json:"bytes"`
		Checks      int     `json:"checks"`
		Deletes     int     `json:"deletes"`
		Errors      int     `json:"errors"`
		Transfers   int     `json:"transfers"`
		TotalBytes  int64   `json:"totalBytes"`
		Speed       float64 `json:"speed"`
		FatalError  bool    `json:"fatalError"`
		LastError   string  `json:"lastError"`
		ElapsedTime float64 `json:"elapsedTime"`
	} `json:"stats"`
}

var (
	sizeRe     = regexp.MustCompile(`\(size ([0-9]+(?:\.[0-9]+)?)([KMGTPE]i?)?B?\)`)
	checksumRe = regexp.MustCompile(`(?i)corrupted on transfer|hash(es)? differ|checksum|md5 hash|sha1 hash|sizes differ after`)
)

func parseSizeMsg(msg string) int64 {
	m := sizeRe.FindStringSubmatch(msg)
	if m == nil {
		return 0
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"": 1, "K": 1 << 10, "Ki": 1 << 10, "M": 1 << 20, "Mi": 1 << 20, "G": 1 << 30, "Gi": 1 << 30,
		"T": 1 << 40, "Ti": 1 << 40, "P": 1 << 50, "Pi": 1 << 50, "E": 1 << 60, "Ei": 1 << 60}
	return int64(f * mult[m[2]])
}

// dryCollector turns the DEBUG stream of a dry run into the summary: new, changed, to delete.
type dryCollector struct {
	flag    map[string]string // object -> new | changed
	res     *DryRun
	perKind map[string]int
}

func newDryCollector(res *DryRun) *dryCollector {
	return &dryCollector{flag: map[string]string{}, res: res, perKind: map[string]int{}}
}

func (d *dryCollector) add(kind, path string, size int64) {
	switch kind {
	case "new":
		d.res.New++
	case "changed":
		d.res.Changed++
	case "delete":
		d.res.Delete++
	}
	if kind != "delete" {
		d.res.Bytes += size
	}
	if d.perKind[kind] < DryFilesShown {
		d.perKind[kind]++
		d.res.Files = append(d.res.Files, DryFile{Kind: kind, Path: path, Size: size})
	}
}

func (d *dryCollector) feed(l rcloneLine) {
	if l.Object == "" {
		return
	}
	msg := l.Msg
	switch {
	case strings.Contains(msg, "Skipped delete as --dry-run"):
		if strings.Contains(msg, "(size") {
			d.add("delete", l.Object, parseSizeMsg(msg))
		}
	case strings.Contains(msg, "Skipped copy as --dry-run"):
		kind := d.flag[l.Object]
		if kind == "" {
			kind = "new"
		}
		delete(d.flag, l.Object)
		d.add(kind, l.Object, parseSizeMsg(msg))
	case strings.Contains(msg, "File not found at Destination") || strings.Contains(msg, "Couldn't find file"):
		if len(d.flag) < 200000 {
			d.flag[l.Object] = "new"
		}
	case strings.Contains(msg, "differ"):
		if len(d.flag) < 200000 {
			d.flag[l.Object] = "changed"
		}
	case strings.Contains(msg, "Unchanged skipping") || strings.Contains(msg, "Size and modification time the same") ||
		strings.Contains(msg, "Size and ") && strings.Contains(msg, "same"):
		delete(d.flag, l.Object)
	}
}

func runID(t time.Time, mode string) string {
	id := t.Format("20060102T150405")
	if mode == "dry" {
		id += "-dry"
	}
	return id
}

// Execute runs one job in this process: mode "run" (the real thing) or "dry" (--dry-run, result for the arming
// of a mirror job). It is what the unit of a job calls. Output lines (without secrets) go to out as well as to the
// log of the run. The returned error is nil only when rclone ended with exit code 0.
func (s *Service) Execute(ctx context.Context, name, mode string, out io.Writer) error {
	if mode != "run" && mode != "dry" {
		return fmt.Errorf("unknown mode %q", mode)
	}
	say := func(f string, a ...any) { fmt.Fprintf(out, f+"\n", a...) }
	if !nameRe.MatchString(name) {
		return fmt.Errorf("invalid job name")
	}
	j, i := s.loadState().find(name)
	if i < 0 {
		return fmt.Errorf("no job %s", name)
	}
	if !s.rcloneInstalled() {
		return fmt.Errorf("rclone is missing: %s", InstallHint)
	}
	if r := s.ramMB(); r < MinRAMMB {
		return fmt.Errorf("this device has %d MB of RAM, cloud sync needs %d MB", r, MinRAMMB)
	}
	lock, err := s.acquire(name, 3*time.Second)
	if err != nil {
		return err
	}
	defer lock.release()

	trigger := "manual"
	if mode == "run" {
		trigger = "schedule"
		if b, err := os.ReadFile(s.triggerPath(name)); err == nil {
			trigger = strings.TrimSpace(string(b))
			_ = os.Remove(s.triggerPath(name))
		}
	}
	start := s.now()
	rec := RunRecord{ID: runID(start, mode), Mode: mode, Trigger: trigger, Start: start.Unix(), Result: "running", MaxDelete: -1}
	_ = os.MkdirAll(s.runsDir(name), 0o700)
	var ring []string
	push := func(l string) {
		ring = append(ring, l)
		if len(ring) > LogLines {
			ring = ring[len(ring)-LogLines:]
		}
	}
	conf := s.loadConf()
	sec := conf.find(j.Remote)
	known := secretValues(sec)
	mask := func(t string) string { return Mask(t, known...) }
	flush := func() {
		rec.DurationS = int(s.now().Sub(start).Seconds())
		_ = s.saveRun(name, rec)
		s.writeLog(name, rec.ID, ring)
	}
	finish := func(result, why string, exit int) error {
		rec.Result, rec.ExitCode, rec.End = result, exit, s.now().Unix()
		if why != "" {
			rec.LastError = Short(mask(why), 300)
			push(start.Format("15:04:05") + " ERROR " + rec.LastError)
		}
		flush()
		s.writeStatusFile()
		if result == "ok" {
			return nil
		}
		if why == "" {
			why = result
		}
		return fmt.Errorf("%s", rec.LastError)
	}
	flush()
	s.writeStatusFile()

	if mode == "run" && j.Direction == DirMirror && !j.Armed {
		return finish("skipped", "the mirror job is not armed (a dry run must be looked at first)", 0)
	}
	if sec == nil {
		return finish("error", "the connection "+j.Remote+" does not exist any more", 0)
	}
	if why := unmanaged(sec); why != "" {
		return finish("error", "the connection "+j.Remote+" is not one the portal manages ("+why+"): it is not run", 0)
	}
	rtype, _ := sec.get("type")
	if f := s.checkLocal(j.Local); f != nil {
		return finish("error", "the folder "+j.Local+" is not allowed or not there ("+f.Code+")", 0)
	}
	opts := RunOpts{DryRun: mode == "dry", Date: start.Format("2006-01-02"), MaxDelete: -1}
	var destFiles int64 = -1
	if j.Direction == DirMirror {
		var buf bytes.Buffer
		code, err := s.stream()(ctx, &buf, s.rclone(), s.SizeArgs(j)...)
		destFiles = 0
		if err == nil && code == 0 {
			destFiles = parseSizeJSON(buf.String())
		} else if code != 3 && code != 4 { // 3, 4: the folder is not there yet, so nothing can be deleted
			return finish("error", "the files in the cloud could not be counted: "+Short(mask(buf.String()), 200), code)
		}
		opts.MaxDelete = MaxDelete(destFiles, j.MaxDeletePercent, j.MaxDeleteFiles)
		rec.MaxDelete = opts.MaxDelete
		push(start.Format("15:04:05") + fmt.Sprintf(" INFO %d files in the cloud folder, at most %d may be deleted", destFiles, opts.MaxDelete))
	}
	args := s.Args(j, rtype, opts)
	push(start.Format("15:04:05") + " INFO rclone " + args[0] + " " + args[1] + " -> " + args[2])
	say("%s: rclone %s %s -> %s", mode, args[0], args[1], args[2])

	var dry *dryCollector
	var dres DryRun
	if mode == "dry" {
		dres = DryRun{Job: name, Direction: j.Direction, Fingerprint: Fingerprint(j), Time: start.Unix(), Result: "ok", Files: []DryFile{}, DestFiles: destFiles, MaxDelete: -1}
		dry = newDryCollector(&dres)
	}
	lastFlush := time.Now()
	w := &lineWriter{}
	w.fn = func(raw string) {
		if raw == "" {
			return
		}
		var l rcloneLine
		if !strings.HasPrefix(raw, "{") || json.Unmarshal([]byte(raw), &l) != nil || l.Msg == "" && l.Stats == nil {
			t := mask(raw)
			push(t)
			return
		}
		if l.Stats != nil {
			st := l.Stats
			rec.Bytes, rec.Checks, rec.Deletes, rec.Errors, rec.Transfers = st.Bytes, st.Checks, st.Deletes, st.Errors, st.Transfers
			if st.LastError != "" {
				rec.LastError = Short(mask(st.LastError), 300)
			}
			if mode == "run" {
				push(fmt.Sprintf("%s STATS %d of %d bytes, %d files, %d checks, %d deletes, %d errors", clock(l.Time), st.Bytes, st.TotalBytes, st.Transfers, st.Checks, st.Deletes, st.Errors))
			}
			if time.Since(lastFlush) > 15*time.Second {
				lastFlush = time.Now()
				flush()
			}
			return
		}
		lv := strings.ToUpper(l.Level)
		if dry != nil {
			dry.feed(l)
		}
		keep := lv != "DEBUG"
		if mode == "dry" && lv == "NOTICE" && strings.Contains(l.Msg, "dry-run") {
			keep = false // one line per file would drown the log; the summary has them
		}
		text := l.Msg
		if l.Object != "" {
			text = l.Object + ": " + l.Msg
		}
		text = mask(text)
		if lv == "ERROR" {
			rec.LastError = Short(text, 300)
			if checksumRe.MatchString(l.Msg) {
				rec.ChecksumErrors++
			}
		}
		if keep {
			push(clock(l.Time) + " " + lv + " " + Short(text, 400))
		}
	}
	code, err := s.stream()(ctx, w, s.rclone(), args...)
	w.flush()
	rec.ExitCode = code
	if dry != nil {
		dres.DurationS = int(s.now().Sub(start).Seconds())
		if dres.DestFiles >= 0 {
			dres.MaxDelete = opts.MaxDelete
			dres.Exceeds = j.Direction == DirMirror && dres.Delete > MaxDelete(destFiles, j.MaxDeletePercent, j.MaxDeleteFiles)
		}
		if ctx.Err() != nil || err != nil || code != 0 {
			dres.Result, dres.Error = "error", Short(rec.LastError, 300)
			if dres.Error == "" {
				dres.Error = fmt.Sprintf("rclone ended with code %d", code)
			}
		}
		if ctx.Err() == nil {
			_ = s.saveDry(dres)
		}
	}
	switch {
	case ctx.Err() != nil:
		return finish("aborted", "cancelled", code)
	case err != nil:
		return finish("error", "rclone could not be run: "+err.Error(), code)
	case code != 0:
		why := rec.LastError
		if why == "" {
			why = fmt.Sprintf("rclone ended with code %d", code)
		}
		return finish("error", why, code)
	}
	e := finish("ok", "", 0)
	s.pruneRuns(name)
	return e
}

func clock(t string) string {
	if len(t) >= 19 {
		return t[11:19]
	}
	return time.Now().Format("15:04:05")
}

// parseSizeJSON reads {"count":N,"bytes":B} from the output of `rclone size --json`.
func parseSizeJSON(out string) int64 {
	lines := strings.Split(out, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "{") {
			continue
		}
		var v struct {
			Count int64 `json:"count"`
		}
		if json.Unmarshal([]byte(l), &v) == nil {
			return v.Count
		}
	}
	return 0
}

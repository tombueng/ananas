// Package journal reads the last lines of a systemd unit's journal.
package journal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

// MaxLines bounds one request.
const MaxLines = 1000

// Allowed reports whether unit is in the configured list. Only those units
// may be read (the list comes from [services].units).
func Allowed(unit string, units []string) bool {
	for _, u := range units {
		if u == unit {
			return true
		}
	}
	return false
}

// Read runs journalctl for one unit (needs root or the systemd-journal group).
func Read(ctx context.Context, unit string, lines int, units []string) ([]model.LogLine, error) {
	if !Allowed(unit, units) {
		return nil, model.Errorf(model.KindInvalid, "unit %q is not in [services].units", unit)
	}
	if lines < 1 || lines > MaxLines {
		lines = 200
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return nil, model.Errorf(model.KindUnavailable, "journalctl not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := []string{"-u", unit}
	if base, ok := strings.CutSuffix(unit, ".timer"); ok {
		// a timer's own journal only says "started"; the work is logged by its service
		args = append(args, "-u", base+".service")
	}
	args = append(args, "-n", strconv.Itoa(lines), "-o", "json",
		"--output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_PID,_COMM", "--no-pager", "-q")
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Env = []string{"LC_ALL=C.UTF-8", "PATH=/usr/bin:/bin", "SYSTEMD_COLORS=0"}
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		msg := err.Error()
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg = strings.TrimSpace(string(ee.Stderr))
		}
		return nil, model.Errorf(model.KindUnavailable, "journalctl: %s", msg)
	}
	return Parse(out), nil
}

type entry struct {
	Realtime string          `json:"__REALTIME_TIMESTAMP"`
	Message  json.RawMessage `json:"MESSAGE"`
	Priority string          `json:"PRIORITY"`
	Identity string          `json:"SYSLOG_IDENTIFIER"`
	Comm     string          `json:"_COMM"`
	PID      string          `json:"_PID"`
}

// Parse reads journalctl -o json output (one object per line).
func Parse(out []byte) []model.LogLine {
	lines := []model.LogLine{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		var e entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		us, _ := strconv.ParseInt(e.Realtime, 10, 64)
		priority := 6
		if p, err := strconv.Atoi(e.Priority); err == nil && p >= 0 && p <= 7 {
			priority = p
		}
		identity := e.Identity
		if identity == "" {
			identity = e.Comm
		}
		msg := message(e.Message)
		if len(msg) > 4000 {
			msg = msg[:4000] + " …"
		}
		lines = append(lines, model.LogLine{T: us / 1000, Priority: priority, Identity: identity, PID: e.PID, Msg: msg})
	}
	return lines
}

// message decodes MESSAGE, which journald exports as a string, as null, or
// as an array of bytes when it is not valid UTF-8.
func message(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var b []byte
	var nums []int
	if json.Unmarshal(raw, &nums) == nil {
		b = make([]byte, 0, len(nums))
		for _, n := range nums {
			b = append(b, byte(n))
		}
		return strings.ToValidUTF8(string(b), "�")
	}
	return ""
}

// Record is one journal entry with the fields the log centre needs.
type Record struct {
	T         int64 // unix milliseconds
	Priority  int
	Identity  string
	PID       string
	Unit      string // _SYSTEMD_UNIT
	Transport string // _TRANSPORT (kernel, journal, syslog, stdout, ...)
	Msg       string
}

type rawEntry struct {
	Realtime  string          `json:"__REALTIME_TIMESTAMP"`
	Message   json.RawMessage `json:"MESSAGE"`
	Priority  string          `json:"PRIORITY"`
	Identity  string          `json:"SYSLOG_IDENTIFIER"`
	Comm      string          `json:"_COMM"`
	PID       string          `json:"_PID"`
	Unit      string          `json:"_SYSTEMD_UNIT"`
	Transport string          `json:"_TRANSPORT"`
}

// RecordFields is the --output-fields list that ParseRecords understands.
const RecordFields = "MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_PID,_COMM,_SYSTEMD_UNIT,_TRANSPORT"

// ParseRecords reads journalctl -o json output (one object per line). Lines that are not
// JSON are skipped; messages are cut at maxMsg bytes (0 = 4000).
func ParseRecords(out []byte, maxMsg int) []Record {
	if maxMsg <= 0 {
		maxMsg = 4000
	}
	var recs []Record
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 4<<20)
	for sc.Scan() {
		var e rawEntry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		us, _ := strconv.ParseInt(e.Realtime, 10, 64)
		priority := 6
		if p, err := strconv.Atoi(e.Priority); err == nil && p >= 0 && p <= 7 {
			priority = p
		}
		identity := e.Identity
		if identity == "" {
			identity = e.Comm
		}
		msg := message(e.Message)
		if len(msg) > maxMsg {
			msg = strings.ToValidUTF8(msg[:maxMsg], "") + " …"
		}
		recs = append(recs, Record{T: us / 1000, Priority: priority, Identity: identity, PID: e.PID,
			Unit: e.Unit, Transport: e.Transport, Msg: msg})
	}
	return recs
}

// MaxOutput bounds the output of one journalctl run of Exec.
const MaxOutput = 48 << 20

// Exec runs journalctl with the given arguments (the caller builds them from validated
// values; there is no shell) and returns stdout, cut at MaxOutput.
func Exec(ctx context.Context, args []string) ([]byte, error) {
	if _, err := exec.LookPath("journalctl"); err != nil {
		return nil, model.Errorf(model.KindUnavailable, "journalctl not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "journalctl", args...)
	cmd.Env = []string{"LC_ALL=C.UTF-8", "PATH=/usr/bin:/bin", "SYSTEMD_COLORS=0"}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, model.Errorf(model.KindUnavailable, "journalctl: %v", err)
	}
	out, rerr := io.ReadAll(io.LimitReader(stdout, MaxOutput))
	if len(out) >= MaxOutput {
		cancel() // more than we want: stop the program
	}
	werr := cmd.Wait()
	if len(out) >= MaxOutput {
		return out, nil
	}
	if rerr != nil {
		return nil, rerr
	}
	if werr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = werr.Error()
		}
		return nil, model.Errorf(model.KindUnavailable, "journalctl: %s", msg)
	}
	return out, nil
}

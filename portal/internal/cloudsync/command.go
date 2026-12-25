package cloudsync

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// defaultExcludes are never synchronised: folders the NAS makes for itself.
var defaultExcludes = []string{"@eaDir/**", "#recycle/**", ".snapshots/**", "lost+found/**", ".Trash-*/**"}

// RunOpts are the values of one run that are not part of the job.
type RunOpts struct {
	DryRun bool
	// MaxDelete is the --max-delete limit of a mirror run (computed from the files in the cloud); ignored otherwise.
	MaxDelete int
	// Date names the backup folder (YYYY-MM-DD).
	Date string
}

// remoteSpec is "name:path" for rclone. A path that starts with "/" stays absolute.
func remoteSpec(remote, path string) string { return remote + ":" + path }

// Target is the cloud side of a job as text for the page and the logs.
func (j Job) Target() string { return remoteSpec(j.Remote, j.RemotePath) }

// BackupPath is the folder deleted and overwritten files go to: next to the target, never inside it.
func BackupPath(rtype, remotePath, date string) (string, bool) {
	lead := ""
	if strings.HasPrefix(remotePath, "/") {
		lead = "/"
	}
	body := strings.Trim(remotePath, "/")
	min := 1
	if rtype == "s3" || rtype == "b2" {
		min = 2 // the first part is the bucket
	}
	if body == "" || len(strings.Split(body, "/")) < min {
		return "", false
	}
	return lead + body + "-deleted/" + date, true
}

// MaxDelete turns "at most pct percent, at most abs files" into the --max-delete value, given the number of files
// that are in the cloud folder now. An empty cloud folder allows no deletion at all.
func MaxDelete(destFiles int64, pct, abs int) int {
	if destFiles <= 0 {
		return 0
	}
	if pct < 1 {
		pct = DefaultDeletePct
	}
	n := int((destFiles*int64(pct) + 99) / 100)
	if n < 1 {
		n = 1
	}
	if abs > 0 && n > abs {
		n = abs
	}
	return n
}

// Args builds the rclone command line (without the program). Every value is its own list element; secrets are never
// part of it (they stay in rclone.conf).
func (s *Service) Args(j Job, rtype string, o RunOpts) []string {
	remote := remoteSpec(j.Remote, j.RemotePath)
	var a []string
	switch j.Direction {
	case DirMirror:
		a = []string{"sync", j.Local, remote}
	case DirDownload:
		a = []string{"copy", remote, j.Local}
	default:
		a = []string{"copy", j.Local, remote}
	}
	level := "INFO"
	if o.DryRun {
		// the dry run needs the DEBUG lines that say why a file would be copied; the runner reads them as a stream
		level = "DEBUG"
	}
	a = append(a,
		"--config", ConfPath,
		"--use-json-log", "--log-level", level, "--stats", "15s",
		"--skip-links",
		"--transfers", strconv.Itoa(orInt(j.Transfers, DefaultTransfers)),
		"--checkers", strconv.Itoa(orInt(j.Checkers, DefaultCheckers)),
		"--bwlimit", orStr(j.Bwlimit, DefaultBwlimit),
		"--contimeout", "30s", "--timeout", "5m",
		"--retries", "3", "--low-level-retries", "8",
		"--cache-dir", filepath.Join(s.StateDir, "cloudsync", "cache"),
	)
	if rtype == "s3" {
		a = append(a, "--s3-no-check-bucket")
	}
	if j.MaxSize != "" {
		a = append(a, "--max-size", j.MaxSize)
	}
	if j.MinAge != "" {
		a = append(a, "--min-age", j.MinAge)
	}
	// first match wins: excludes, then includes, then "everything else out" when includes exist
	for _, p := range defaultExcludes {
		a = append(a, "--filter", "- "+p)
	}
	for _, p := range j.Exclude {
		a = append(a, "--filter", "- "+p)
	}
	for _, p := range j.Include {
		a = append(a, "--filter", "+ "+p)
	}
	if len(j.Include) > 0 {
		a = append(a, "--filter", "- **")
	}
	if j.Direction == DirMirror {
		a = append(a, "--delete-after")
		if !o.DryRun {
			a = append(a, "--max-delete", strconv.Itoa(o.MaxDelete))
			if j.BackupDir {
				if bp, ok := BackupPath(rtype, j.RemotePath, o.Date); ok {
					a = append(a, "--backup-dir", remoteSpec(j.Remote, bp))
				}
			}
		}
	}
	if o.DryRun {
		a = append(a, "--dry-run")
	}
	return a
}

// SizeArgs counts the files in the cloud folder (for --max-delete).
func (s *Service) SizeArgs(j Job) []string {
	return []string{"size", "--json", remoteSpec(j.Remote, j.RemotePath), "--config", ConfPath,
		"--contimeout", "30s", "--timeout", "5m", "--retries", "2", "--cache-dir", filepath.Join(s.StateDir, "cloudsync", "cache")}
}

func orInt(v, d int) int {
	if v <= 0 {
		return d
	}
	return v
}

func orStr(v, d string) string {
	if v == "" {
		return d
	}
	return v
}

// Fingerprint identifies what a dry run was about. It covers everything that changes what a run would do and
// nothing else (limits on speed, the schedule and the comment do not matter).
func Fingerprint(j Job) string {
	x := struct {
		D, L, R, P string
		I, E       []string
		S, A       string
		Pc, F      int
		B          bool
	}{j.Direction, j.Local, j.Remote, j.RemotePath, j.Include, j.Exclude, j.MaxSize, j.MinAge, j.MaxDeletePercent, j.MaxDeleteFiles, j.BackupDir}
	b, _ := json.Marshal(x)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

// ---------------------------------------------------------------- schedule

var weekdays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
var dayNames = map[string]string{"mon": "Mon", "tue": "Tue", "wed": "Wed", "thu": "Thu", "fri": "Fri", "sat": "Sat", "sun": "Sun"}

func validDay(d string) bool { _, ok := dayNames[d]; return ok }

// OnCalendar is the timer expression of a schedule ("" = no timer).
func (sc Schedule) OnCalendar() string {
	switch sc.Kind {
	case "daily":
		return "*-*-* " + sc.Time + ":00"
	case "weekly":
		return dayNames[sc.Day] + " *-*-* " + sc.Time + ":00"
	}
	return ""
}

// NextRun is the next planned start (without the random delay of the timer); the zero time = none.
func (sc Schedule) NextRun(now time.Time) time.Time {
	if sc.Kind != "daily" && sc.Kind != "weekly" {
		return time.Time{}
	}
	var h, m int
	if _, err := fmt.Sscanf(sc.Time, "%d:%d", &h, &m); err != nil {
		return time.Time{}
	}
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, now.Location())
	for i := 0; i < 8; i++ {
		if t.After(now) && (sc.Kind == "daily" || strings.EqualFold(t.Weekday().String()[:3], dayNames[sc.Day])) {
			return t
		}
		t = t.AddDate(0, 0, 1)
	}
	return time.Time{}
}

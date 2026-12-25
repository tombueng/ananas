package logs

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	MiB = 1 << 20

	// Limits of the settings the page may change.
	MinMaxUseMiB = 50
	MaxMaxUseMiB = 8192
	MinDays      = 1
	MaxDays      = 730

	dropinRel = "etc/systemd/journald.conf.d/90-ananas.conf"
	dropinNam = "90-ananas.conf"
)

// Conf is the journald configuration as systemd would read it, and what the page owns of it.
type Conf struct {
	Storage       string `json:"storage"` // as configured ("" = auto)
	Persistent    bool   `json:"persistent"`
	MaxUse        string `json:"max_use,omitempty"` // SystemMaxUse as written
	MaxUseMiB     int    `json:"max_use_mib"`       // 0 = not set (journald default: 10 % of the disk, at most 4 GiB)
	Retention     string `json:"retention,omitempty"`
	RetentionDays int    `json:"retention_days"` // 0 = not set (no time limit)
	// Ours: the drop-in written by the page exists.
	Ours             bool `json:"ours"`
	OurMaxUseMiB     int  `json:"our_max_use_mib"`
	OurRetentionDays int  `json:"our_retention_days"`
	// Overrides lists files that set the same keys after the drop-in of the page and so win.
	Overrides []string `json:"overrides"`
}

var timeUnits = map[string]float64{
	"us": 1e-6, "ms": 1e-3, "": 1, "s": 1, "sec": 1, "second": 1, "seconds": 1,
	"m": 60, "min": 60, "minute": 60, "minutes": 60,
	"h": 3600, "hr": 3600, "hour": 3600, "hours": 3600,
	"d": 86400, "day": 86400, "days": 86400,
	"w": 7 * 86400, "week": 7 * 86400, "weeks": 7 * 86400,
	"month": 2629800, "months": 2629800,
	"y": 31557600, "year": 31557600, "years": 31557600,
}

var spanRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s*([a-z]*)\s*`)

// ParseTimespan reads a systemd time span ("30day", "1week 2days", "3600") into seconds.
func ParseTimespan(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return 0, false
	}
	total := 0.0
	for s != "" {
		m := spanRe.FindStringSubmatch(s)
		if m == nil {
			return 0, false
		}
		n, _ := strconv.ParseFloat(m[1], 64)
		mult, ok := timeUnits[m[2]]
		if !ok {
			return 0, false
		}
		total += n * mult
		s = s[len(m[0]):]
	}
	return total, true
}

// ParseSize reads a size with the systemd suffixes (K, M, G, T = powers of 1024) into bytes.
func ParseSize(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	mult := uint64(1)
	switch strings.ToUpper(s[len(s)-1:]) {
	case "K":
		mult = 1 << 10
	case "M":
		mult = 1 << 20
	case "G":
		mult = 1 << 30
	case "T":
		mult = 1 << 40
	}
	if mult > 1 {
		s = s[:len(s)-1]
	}
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return n * mult, true
}

// parseKV returns the Key=Value lines of the [Journal] section of a file.
func parseJournalSection(content string) map[string]string {
	out := map[string]string{}
	in := false
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' || l[0] == ';' {
			continue
		}
		if l[0] == '[' {
			in = strings.EqualFold(l, "[Journal]")
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok && in {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// ReadConf reads the journald configuration below root: journald.conf, then the drop-ins of
// /usr/lib and /etc (a file of /etc replaces one of the same name) in the order of their names.
func ReadConf(root string) Conf {
	if root == "" {
		root = "/"
	}
	p := func(rel string) string { return filepath.Join(root, rel) }
	type file struct{ name, path string }
	files := map[string]string{}
	for _, d := range []string{"usr/lib/systemd/journald.conf.d", "etc/systemd/journald.conf.d"} {
		ents, _ := os.ReadDir(p(d))
		for _, e := range ents {
			if strings.HasSuffix(e.Name(), ".conf") && !e.IsDir() {
				files[e.Name()] = filepath.Join(p(d), e.Name())
			}
		}
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	order := []file{{"journald.conf", p("etc/systemd/journald.conf")}}
	for _, n := range names {
		order = append(order, file{n, files[n]})
	}
	vals := map[string]string{}
	setBy := map[string]string{}
	var c Conf
	for _, f := range order {
		b, err := os.ReadFile(f.path)
		if err != nil {
			continue
		}
		kv := parseJournalSection(string(b))
		for _, k := range []string{"Storage", "SystemMaxUse", "MaxRetentionSec"} {
			if v, ok := kv[k]; ok {
				vals[k], setBy[k] = v, f.name
				if f.name != dropinNam && c.Ours {
					c.Overrides = appendUnique(c.Overrides, f.name)
				}
			}
		}
		if f.name == dropinNam {
			c.Ours = true
			if v, ok := kv["SystemMaxUse"]; ok {
				if n, ok := ParseSize(v); ok {
					c.OurMaxUseMiB = int(n / MiB)
				}
			}
			if v, ok := kv["MaxRetentionSec"]; ok {
				if sec, ok := ParseTimespan(v); ok {
					c.OurRetentionDays = int(math.Round(sec / 86400))
				}
			}
		}
	}
	c.Overrides = nonNil(c.Overrides)
	c.Storage = vals["Storage"]
	c.MaxUse, c.Retention = vals["SystemMaxUse"], vals["MaxRetentionSec"]
	if n, ok := ParseSize(c.MaxUse); ok {
		c.MaxUseMiB = int(n / MiB)
	}
	if sec, ok := ParseTimespan(c.Retention); ok {
		c.RetentionDays = int(math.Round(sec / 86400))
	}
	switch strings.ToLower(c.Storage) {
	case "persistent":
		c.Persistent = true
	case "", "auto":
		if st, err := os.Stat(p("var/log/journal")); err == nil && st.IsDir() {
			c.Persistent = true
		}
	}
	return c
}

func appendUnique(l []string, s string) []string {
	for _, x := range l {
		if x == s {
			return l
		}
	}
	return append(l, s)
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

// ---------------------------------------------------------------- plan

// Step is one thing a change does; the page translates Code.
type Step struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Finding is a note or a reason why a change is refused.
type Finding struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// Request changes the journald limits. Zero values leave a limit as it is.
type Request struct {
	MaxUseMiB     int `json:"max_use_mib,omitempty"`
	RetentionDays int `json:"retention_days,omitempty"`
	// Reset removes the drop-in of the page (back to the system defaults).
	Reset bool `json:"reset,omitempty"`
	// Restart restarts systemd-journald so that the limits apply now (else with the next start).
	Restart bool `json:"restart,omitempty"`
}

// Plan is the dry run of a Request. Confirm is the text that Apply wants back.
type Plan struct {
	Title    string    `json:"title"`
	Confirm  string    `json:"confirm"`
	Steps    []Step    `json:"steps"`
	Warnings []Finding `json:"warnings"`
	Blockers []Finding `json:"blockers"`
	OK       bool      `json:"ok"`
}

func newPlan() Plan { return Plan{Steps: []Step{}, Warnings: []Finding{}, Blockers: []Finding{}} }

// dropin renders the file of the page.
func dropin(maxUse, days int) string {
	var b strings.Builder
	b.WriteString("# Written by the nasportal page Logs > Settings. Remove the file (or use \"Reset\" there) to return to the defaults.\n[Journal]\n")
	if maxUse > 0 {
		fmt.Fprintf(&b, "SystemMaxUse=%dM\n", maxUse)
	}
	if days > 0 {
		fmt.Fprintf(&b, "MaxRetentionSec=%dday\n", days)
	}
	return b.String()
}

// PlanChange checks a request against the current configuration and the size of the journal
// (usage, bytes) and says what Apply would do. It touches nothing.
func PlanChange(cur Conf, usage uint64, req Request) (Plan, string) {
	p := newPlan()
	block := func(code string, args map[string]any) { p.Blockers = append(p.Blockers, Finding{code, args}) }
	warn := func(code string, args map[string]any) { p.Warnings = append(p.Warnings, Finding{code, args}) }
	content := ""
	switch {
	case req.Reset && (req.MaxUseMiB != 0 || req.RetentionDays != 0):
		block("reset_with_values", nil)
	case req.Reset:
		if !cur.Ours {
			block("nothing_to_do", nil)
		} else {
			p.Steps = append(p.Steps, Step{Code: "remove_dropin"})
			p.Title = "journald: remove the limits of the portal"
		}
	case req.MaxUseMiB == 0 && req.RetentionDays == 0:
		block("nothing_to_do", nil)
	default:
		maxUse, days := cur.OurMaxUseMiB, cur.OurRetentionDays
		if req.MaxUseMiB != 0 {
			if req.MaxUseMiB < MinMaxUseMiB || req.MaxUseMiB > MaxMaxUseMiB {
				block("range_max_use", map[string]any{"min": MinMaxUseMiB, "max": MaxMaxUseMiB})
			}
			maxUse = req.MaxUseMiB
		}
		if req.RetentionDays != 0 {
			if req.RetentionDays < MinDays || req.RetentionDays > MaxDays {
				block("range_retention", map[string]any{"min": MinDays, "max": MaxDays})
			}
			days = req.RetentionDays
		}
		if len(p.Blockers) == 0 {
			var parts []string
			if maxUse > 0 {
				parts = append(parts, fmt.Sprintf("SystemMaxUse=%dM", maxUse))
			}
			if days > 0 {
				parts = append(parts, fmt.Sprintf("MaxRetentionSec=%dd", days))
			}
			p.Title = "journald: " + strings.Join(parts, ", ")
			content = dropin(maxUse, days)
			p.Steps = append(p.Steps, Step{Code: "write_dropin", Args: map[string]any{"max_use_mib": maxUse, "retention_days": days}})
			if maxUse > 0 && usage > uint64(maxUse)*MiB && req.Restart {
				warn("shrinks", map[string]any{"usage": usage, "limit": uint64(maxUse) * MiB})
			}
			if days > 0 && days < 7 {
				warn("retention_short", map[string]any{"days": days})
			}
			for _, f := range cur.Overrides {
				warn("overridden", map[string]any{"file": f})
			}
			if !cur.Persistent {
				warn("not_persistent", nil)
			}
		}
	}
	if len(p.Blockers) == 0 && len(p.Steps) > 0 {
		if req.Restart {
			p.Steps = append(p.Steps, Step{Code: "restart"})
			p.Title += " (restart journald)"
		} else {
			p.Steps = append(p.Steps, Step{Code: "restart_later"})
			warn("no_restart", nil)
		}
	}
	p.Confirm = p.Title
	p.OK = len(p.Blockers) == 0 && len(p.Steps) > 0
	return p, content
}

// ---------------------------------------------------------------- vacuum

// JournalFile is one journal file on disk.
type JournalFile struct {
	Path   string `json:"path"`
	Size   uint64 `json:"size"`
	MTime  int64  `json:"mtime"` // unix seconds
	Active bool   `json:"active"`
}

// VacuumRequest: delete archived journal files until the journal fits SizeMiB, and archived
// files older than Days. At least one of them.
type VacuumRequest struct {
	SizeMiB int `json:"size_mib,omitempty"`
	Days    int `json:"days,omitempty"`
}

// VacuumPlan is the preview of a vacuum.
type VacuumPlan struct {
	Title    string    `json:"title"`
	Confirm  string    `json:"confirm"`
	Current  uint64    `json:"current"` // bytes in use
	After    uint64    `json:"after"`   // bytes after the vacuum (an estimate)
	Freed    uint64    `json:"freed"`
	Files    int       `json:"files"` // archived files that would be deleted
	Warnings []Finding `json:"warnings"`
	Blockers []Finding `json:"blockers"`
	OK       bool      `json:"ok"`
}

// PlanVacuum estimates what journalctl --vacuum-size / --vacuum-time deletes: only archived
// files (never the ones journald writes to), oldest first for the size limit, those older than
// the cut-off for the time limit.
func PlanVacuum(files []JournalFile, req VacuumRequest, now time.Time) VacuumPlan {
	p := VacuumPlan{Warnings: []Finding{}, Blockers: []Finding{}}
	if req.SizeMiB == 0 && req.Days == 0 {
		p.Blockers = append(p.Blockers, Finding{"nothing_to_do", nil})
	}
	if req.SizeMiB != 0 && (req.SizeMiB < MinMaxUseMiB || req.SizeMiB > MaxMaxUseMiB) {
		p.Blockers = append(p.Blockers, Finding{"range_max_use", map[string]any{"min": MinMaxUseMiB, "max": MaxMaxUseMiB}})
	}
	if req.Days != 0 && (req.Days < MinDays || req.Days > MaxDays) {
		p.Blockers = append(p.Blockers, Finding{"range_retention", map[string]any{"min": MinDays, "max": MaxDays}})
	}
	var activeBytes uint64
	for _, f := range files {
		p.Current += f.Size
		if f.Active {
			activeBytes += f.Size
		}
	}
	if len(p.Blockers) > 0 {
		p.Confirm = ""
		return p
	}
	if req.SizeMiB > 0 && activeBytes > uint64(req.SizeMiB)*MiB {
		p.Warnings = append(p.Warnings, Finding{"active_exceeds", map[string]any{"active": activeBytes, "limit": uint64(req.SizeMiB) * MiB}})
	}
	for _, f := range SelectVacuum(files, req, now) {
		p.Freed += f.Size
		p.Files++
	}
	p.After = p.Current - p.Freed
	var parts []string
	if req.SizeMiB > 0 {
		parts = append(parts, fmt.Sprintf("size %dM", req.SizeMiB))
	}
	if req.Days > 0 {
		parts = append(parts, fmt.Sprintf("older than %d days", req.Days))
	}
	p.Title = "vacuum journal: " + strings.Join(parts, ", ")
	p.Confirm = p.Title
	p.Warnings = append(p.Warnings, Finding{"irreversible", nil})
	p.OK = true
	if p.Files == 0 {
		p.OK = false
		p.Blockers = append(p.Blockers, Finding{"nothing_to_free", nil})
	}
	return p
}

// SelectVacuum returns the files a vacuum deletes: only archived ones (never the files journald
// writes to), those older than the cut-off for the time limit, and the oldest ones until the
// journal fits for the size limit.
func SelectVacuum(files []JournalFile, req VacuumRequest, now time.Time) []JournalFile {
	var arch []JournalFile
	var total uint64
	for _, f := range files {
		total += f.Size
		if !f.Active {
			arch = append(arch, f)
		}
	}
	sort.SliceStable(arch, func(i, j int) bool { return arch[i].MTime < arch[j].MTime })
	del := make([]bool, len(arch))
	if req.Days > 0 {
		cut := now.Add(-time.Duration(req.Days) * 24 * time.Hour).Unix()
		for i, f := range arch {
			if f.MTime < cut {
				del[i] = true
				total -= f.Size
			}
		}
	}
	if req.SizeMiB > 0 {
		limit := uint64(req.SizeMiB) * MiB
		for i := range arch {
			if total <= limit {
				break
			}
			if !del[i] {
				del[i] = true
				total -= arch[i].Size
			}
		}
	}
	var out []JournalFile
	for i, f := range arch {
		if del[i] {
			out = append(out, f)
		}
	}
	return out
}

// vacuumArgs are the journalctl arguments of a vacuum.
func vacuumArgs(req VacuumRequest) []string {
	var a []string
	if req.SizeMiB > 0 {
		a = append(a, "--vacuum-size="+strconv.Itoa(req.SizeMiB)+"M")
	}
	if req.Days > 0 {
		a = append(a, "--vacuum-time="+strconv.Itoa(req.Days)+"d")
	}
	return a
}

// ListJournalFiles reads the journal directories below root. Only names and sizes are read.
func ListJournalFiles(root string) []JournalFile {
	if root == "" {
		root = "/"
	}
	var out []JournalFile
	for _, base := range []string{"var/log/journal", "run/log/journal"} {
		dirs, _ := os.ReadDir(filepath.Join(root, base))
		for _, d := range dirs {
			if !d.IsDir() {
				continue
			}
			ents, _ := os.ReadDir(filepath.Join(root, base, d.Name()))
			for _, e := range ents {
				n := e.Name()
				if !strings.HasSuffix(n, ".journal") && !strings.HasSuffix(n, ".journal~") {
					continue
				}
				fi, err := e.Info()
				if err != nil || !fi.Mode().IsRegular() {
					continue
				}
				active := n == "system.journal" || (strings.HasPrefix(n, "user-") && !strings.Contains(n, "@"))
				out = append(out, JournalFile{Path: filepath.Join("/", base, d.Name(), n), Size: uint64(fi.Size()), MTime: fi.ModTime().Unix(), Active: active})
			}
		}
	}
	return out
}

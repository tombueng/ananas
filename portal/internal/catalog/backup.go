package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
)

// SpecFile is written into every installed app folder and read by
// hw/sicherung/ananas-app-dump (POSIX sh, no TOML parser there).
const SpecFile = ".ananas-backup"

// DumpStateFile is written by ananas-app-dump into the app folder.
const DumpStateFile = ".app-dump.json"

// Backup is the [backup] table of meta.toml: how to take a consistent copy of
// the app data before the Kopia run.
//
//	dump_command  prints a consistent dump of the app database to standard output,
//	              e.g. pg_dumpall. It runs with sh -c INSIDE the container
//	              dump_service (compose service name) via "docker compose exec -T".
//	              Without dump_service it runs on the host in the app folder and may
//	              contain {out}: the path of the dump file (for "sqlite3 db .backup").
//	dump_needs    path relative to the app folder; no dump while it does not exist
//	dump_file     name of the result in <app>/.ananas-dump/ (default dump.sql)
//	exclude       gitignore-style patterns relative to the app folder (caches,
//	              thumbnails, transcodes): written to <app>/.kopiaignore
//	quiesce       none (default): copy while running; stop: ananas-app-dump stops the
//	              containers during the Kopia run and starts them afterwards;
//	              snapshot: the job copies a read-only Btrfs snapshot, nothing to stop
type Backup struct {
	DumpCommand string `toml:"dump_command"`
	DumpService string `toml:"dump_service"`
	DumpFile    string `toml:"dump_file"`
	// DumpNeeds: path (relative to the app folder) that must exist, otherwise the dump is
	// skipped (a host command like sqlite3 would create an empty database)
	DumpNeeds string   `toml:"dump_needs"`
	Exclude   []string `toml:"exclude"`
	Quiesce   string   `toml:"quiesce"`
}

var (
	dumpFileRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	composeSvcRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	excludeBadRe = regexp.MustCompile(`[\x00-\x1f]|(^|/)\.\.(/|$)|^/|^!|^#`)
)

// IsZero reports whether the template says nothing about backup.
func (b Backup) IsZero() bool {
	return b.DumpCommand == "" && len(b.Exclude) == 0 && (b.Quiesce == "" || b.Quiesce == "none")
}

func (b Backup) quiesce() string {
	if b.Quiesce == "" {
		return "none"
	}
	return b.Quiesce
}

func (b Backup) file() string {
	if b.DumpFile == "" {
		return "dump.sql"
	}
	return b.DumpFile
}

func (b Backup) errors(compose []byte) []string {
	var errs []string
	switch b.Quiesce {
	case "", "none", "stop", "snapshot":
	default:
		errs = append(errs, fmt.Sprintf("backup.quiesce %q: expected none, stop or snapshot", b.Quiesce))
	}
	if b.DumpCommand == "" {
		if b.DumpService != "" || b.DumpFile != "" {
			errs = append(errs, "backup.dump_service/dump_file need dump_command")
		}
	} else {
		if strings.ContainsAny(b.DumpCommand, "\n\r\x00") {
			errs = append(errs, "backup.dump_command must be one line")
		}
		if n := b.DumpNeeds; n != "" && (strings.ContainsAny(n, "\n\r\x00") || strings.HasPrefix(n, "/") || strings.Contains(n, "..")) {
			errs = append(errs, fmt.Sprintf("backup.dump_needs %q must be a path inside the app folder", n))
		}
		if !dumpFileRe.MatchString(b.file()) {
			errs = append(errs, fmt.Sprintf("backup.dump_file %q must be a simple file name", b.file()))
		}
		if b.DumpService != "" {
			if !composeSvcRe.MatchString(b.DumpService) {
				errs = append(errs, fmt.Sprintf("backup.dump_service %q invalid", b.DumpService))
			} else if !bytes.Contains(compose, []byte("\n  "+b.DumpService+":\n")) {
				errs = append(errs, fmt.Sprintf("backup.dump_service %q is not a service of compose.yaml", b.DumpService))
			}
			if strings.Contains(b.DumpCommand, "{out}") {
				errs = append(errs, "backup.dump_command: {out} only works on the host (without dump_service)")
			}
		}
	}
	for _, e := range b.Exclude {
		if e == "" || excludeBadRe.MatchString(e) {
			errs = append(errs, fmt.Sprintf("backup.exclude %q: no empty, absolute, .., ! or # patterns", e))
		}
	}
	return errs
}

func (b Backup) api() *model.CatalogBackup {
	if b.IsZero() {
		return nil
	}
	c := &model.CatalogBackup{DumpCommand: b.DumpCommand, DumpService: b.DumpService, Exclude: append([]string{}, b.Exclude...), Quiesce: b.quiesce()}
	if b.DumpCommand != "" {
		c.DumpFile = b.file()
		c.DumpNeeds = b.DumpNeeds
	}
	return c
}

// SpecText is the content of SpecFile: one "key=value" per line (the value is
// everything after the first "="; "exclude" may repeat). Empty for an app
// without backup information.
func (b Backup) SpecText() string {
	if b.IsZero() {
		return ""
	}
	var s strings.Builder
	s.WriteString("# written by nasportal (catalogue template), read by ananas-app-dump; do not edit\n")
	fmt.Fprintf(&s, "quiesce=%s\n", b.quiesce())
	if b.DumpCommand != "" {
		fmt.Fprintf(&s, "service=%s\nfile=%s\nneeds=%s\ncommand=%s\n", b.DumpService, b.file(), b.DumpNeeds, b.DumpCommand)
	}
	for _, e := range b.Exclude {
		fmt.Fprintf(&s, "exclude=%s\n", e)
	}
	return s.String()
}

// WriteSpec writes (or removes) SpecFile in an installed app folder; it
// reports whether the file changed.
func WriteSpec(dir string, b Backup) (bool, error) {
	return writeSpecFile(filepath.Join(dir, SpecFile), b)
}

// writeSpecFile writes (or removes) the recipe at path p.
func writeSpecFile(p string, b Backup) (bool, error) {
	want := b.SpecText()
	old, err := os.ReadFile(p)
	if want == "" {
		if err != nil {
			return false, nil
		}
		return true, os.Remove(p)
	}
	if err == nil && string(old) == want {
		return false, nil
	}
	return true, fsx.WriteFileAtomic(p, []byte(want), 0o644)
}

// SyncBackupSpecs refreshes SpecFile of every installed app from the current
// templates (after a template update, for apps installed before the field
// existed). Returns the ids that changed.
func (m *Manager) SyncBackupSpecs() ([]string, error) {
	ts, _ := m.templates()
	var changed []string
	var firstErr error
	for _, t := range ts {
		dir := m.Dir(t.Meta.ID)
		if mk := ReadMarker(dir); mk == nil || mk.Removed {
			continue
		}
		c, err := WriteSpec(dir, t.Meta.Backup)
		if err != nil && firstErr == nil {
			firstErr = err
		}
		// root-owned copy outside the app folder: ananas-app-dump prefers it
		if m.RecipeDir != "" {
			if err := os.MkdirAll(m.RecipeDir, 0o755); err == nil {
				_, err = writeSpecFile(filepath.Join(m.RecipeDir, t.Meta.ID+".recipe"), t.Meta.Backup)
			}
			if err != nil && firstErr == nil {
				firstErr = err
			}
		}
		if c {
			changed = append(changed, t.Meta.ID)
		}
	}
	return changed, firstErr
}

// readDumpState reads <app>/.app-dump.json (nil if there is none).
func readDumpState(dir string) *model.CatalogDumpState {
	b, err := os.ReadFile(filepath.Join(dir, DumpStateFile))
	if err != nil {
		return nil
	}
	var s model.CatalogDumpState
	if json.Unmarshal(b, &s) != nil || s.Time == 0 {
		return nil
	}
	return &s
}

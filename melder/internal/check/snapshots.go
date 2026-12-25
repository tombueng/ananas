package check

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Snapshots checks that every share in the snapshot directory has a recent
// snapshot. An older snapshot is fine if the share has not changed since:
// btrbk with snapshot_create onchange then creates no new one. The shares are
// expected next to the snapshot directory (btrbk: volume/<share>,
// volume/.snapshots).
type Snapshots struct{ Cfg config.Snapshots }

func (*Snapshots) Name() string { return "snapshots" }

// snapRe matches btrbk names: <name>.<YYYYMMDD>[T<hhmm>[ss]][±zzzz][_N].
var snapRe = regexp.MustCompile(`^(.+)\.(\d{8})(?:T(\d{4})(\d{2})?)?([+-]\d{4})?(?:_\d+)?$`)

// ParseSnapshotName splits a snapshot name into share and time (local time
// unless the name carries an offset).
func ParseSnapshotName(name string, loc *time.Location) (string, time.Time, bool) {
	m := snapRe.FindStringSubmatch(name)
	if m == nil {
		return "", time.Time{}, false
	}
	ts, layout := m[2], "20060102"
	if m[3] != "" {
		ts += m[3]
		layout += "1504"
		if m[4] != "" {
			ts += m[4]
			layout += "05"
		}
	}
	var t time.Time
	var err error
	if m[5] != "" {
		t, err = time.Parse(layout+"-0700", ts+m[5])
	} else {
		t, err = time.ParseInLocation(layout, ts, loc)
	}
	if err != nil {
		return "", time.Time{}, false
	}
	return m[1], t, true
}

// NewestSnapshots returns the newest snapshot time per share.
func NewestSnapshots(names []string, loc *time.Location) map[string]time.Time {
	newest := map[string]time.Time{}
	for _, n := range names {
		share, t, ok := ParseSnapshotName(n, loc)
		if !ok {
			continue
		}
		if t.After(newest[share]) {
			newest[share] = t
		}
	}
	return newest
}

const snapshotImpact = "Was seit dem letzten Snapshot geändert wurde und jetzt gelöscht oder überschrieben wird, lässt sich über „Vorherige Versionen“ nicht zurückholen."

func (c *Snapshots) Run(ctx context.Context, env *Env) []model.Result {
	dir := c.Cfg.Dir
	entries, err := env.Sys.ReadDir(dir)
	if err != nil {
		title, text := "Snapshots: Verzeichnis nicht lesbar", fmt.Sprintf("%s konnte nicht gelesen werden: %v.", dir, err)
		if errors.Is(err, fs.ErrNotExist) {
			title, text = "Snapshots: Verzeichnis fehlt", dir+" gibt es nicht. Entweder ist das Volume nicht eingehängt, oder es werden keine Snapshots angelegt."
		}
		return append(keepAll("snapshots", "snapshots."), problem("snapshots", "snapshots", model.Warn, title, text,
			"Ohne Snapshots lassen sich gelöschte oder überschriebene Dateien nicht über „Vorherige Versionen“ zurückholen.",
			"In der Weboberfläche unter Snapshots nachsehen. Läuft btrbk nicht: „systemctl status btrbk.timer“. Sollen absichtlich keine Snapshots entstehen, in /etc/nasmelder/config.toml unter [checks.snapshots] enabled = false setzen."))
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	newest := NewestSnapshots(names, time.Local)
	latest := map[string]string{} // share -> name of its newest snapshot
	for _, n := range names {
		if share, t, ok := ParseSnapshotName(n, time.Local); ok && t.Equal(newest[share]) {
			latest[share] = n
		}
	}
	for _, ig := range c.Cfg.Ignore {
		delete(newest, ig)
	}
	if len(newest) == 0 {
		return []model.Result{problem("snapshots", "snapshots", model.Warn, "Snapshots: keine vorhanden",
			fmt.Sprintf("In %s liegt kein einziger Snapshot (erwartet: <freigabe>.<JJJJMMTTThhmm>, wie btrbk sie anlegt).", dir),
			"Ohne Snapshots lassen sich gelöschte oder überschriebene Dateien nicht über „Vorherige Versionen“ zurückholen.",
			"Prüfen, ob btrbk läuft („systemctl status btrbk.timer“) und was ein Probelauf sagt („sudo btrbk -n run“).")}
	}
	shares := make([]string, 0, len(newest))
	for s := range newest {
		shares = append(shares, s)
	}
	sort.Strings(shares)
	var out []model.Result
	for _, s := range shares {
		t := newest[s]
		ago := env.Now.Sub(t)
		key := "snapshots." + s
		if ago <= c.Cfg.MaxAge.D() {
			out = append(out, okResult("snapshots", key, fmt.Sprintf("Snapshot %s: vor %s", s, age(ago)),
				fmt.Sprintf("Neuester Snapshot von „%s“: %s.", s, when(t))))
			continue
		}
		same, known := false, false
		if latest[s] != "" {
			same, known = unchanged(ctx, env, filepath.Join(filepath.Dir(dir), s), filepath.Join(dir, latest[s]))
		}
		if same {
			out = append(out, okResult("snapshots", key, fmt.Sprintf("Snapshot %s: unverändert seit %s", s, when(t)),
				fmt.Sprintf("„%s“ hat sich seit dem letzten Snapshot (%s, vor %s) nicht geändert. btrbk legt erst nach der nächsten Änderung einen neuen an.", s, when(t), age(ago))))
			continue
		}
		text := fmt.Sprintf("Der neueste Snapshot von „%s“ ist vom %s (vor %s). ", s, when(t), age(ago))
		if known {
			text += fmt.Sprintf("Seitdem hat sich in der Freigabe etwas geändert, btrbk hätte nach spätestens %s einen neuen Snapshot anlegen sollen.", span(c.Cfg.MaxAge.D()))
		} else {
			text += fmt.Sprintf("Erwartet wird mindestens alle %s einer, sobald sich etwas ändert; ob sich etwas geändert hat, ließ sich nicht prüfen.", span(c.Cfg.MaxAge.D()))
		}
		r := problem("snapshots", key, model.Warn, fmt.Sprintf("Freigabe „%s“: letzter Snapshot vor %s", s, age(ago)), text, snapshotImpact,
			fmt.Sprintf("In der Weboberfläche unter Snapshots für „%s“ „Jetzt erstellen“ versuchen. Klappt das nicht, nennt der Protokollauszug von btrbk den Grund. Wird die Freigabe nicht mehr gebraucht, sie in /etc/nasmelder/config.toml unter [checks.snapshots] ignore eintragen.", s))
		r.Log = unitLog(ctx, env, "btrbk.service")
		out = append(out, r)
	}
	return out
}

// unchanged reports whether the subvolume share has not changed since the
// snapshot snap was taken (same) and whether that could be determined
// (known). Like btrbk it compares the generation of the share with the
// generation of the snapshot at its creation and, if they differ, asks
// `btrfs subvolume find-new` whether files were really written since.
func unchanged(ctx context.Context, env *Env, share, snap string) (same, known bool) {
	g, ok := subvolumeField(ctx, env, share, "Generation:")
	if !ok {
		return false, false
	}
	c, ok := subvolumeField(ctx, env, snap, "Gen at creation:")
	if !ok {
		return false, false
	}
	if g == c {
		return true, true
	}
	// The generation also rises when someone merely takes a snapshot of the
	// share (e.g. for Kopia) without any file changing.
	// Like btrbk, check whether anything was really written since c.
	o, err := env.Sys.Run(ctx, "btrfs", "subvolume", "find-new", share, strconv.FormatInt(c, 10))
	if err != nil || o.ExitCode != 0 {
		return false, true
	}
	for _, line := range strings.Split(string(o.Stdout), "\n") {
		t := strings.TrimSpace(line)
		if t != "" && !strings.HasPrefix(t, "transid marker") {
			return false, true
		}
	}
	return true, true
}

// subvolumeField reads a number from `btrfs subvolume show <path>`.
func subvolumeField(ctx context.Context, env *Env, path, field string) (int64, bool) {
	o, err := env.Sys.Run(ctx, "btrfs", "subvolume", "show", path)
	if err != nil || o.ExitCode != 0 {
		return 0, false
	}
	for _, line := range strings.Split(string(o.Stdout), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), field); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}

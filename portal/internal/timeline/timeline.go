// Package timeline builds the event timeline (/api/events?range=…) from
// several sources: system boots (journal), apt history, btrbk snapshots,
// the boot-attempt counter, portal logins and changes (audit log),
// container crashes (Docker events) and nasmelder warnings.
//
// Every event carries an i18n key and parameters for the browser plus a
// German fallback text.
package timeline

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Event kinds.
const (
	KindBoot     = "restart"
	KindUpdate   = "update"
	KindSnapshot = "snapshot"
	KindBackup   = "backup" // reserved for Kopia
	KindChange   = "change"
	KindLogin    = "login"
	KindWarning  = "warning"
)

// MaxEvents caps the answer (newest first).
const MaxEvents = 1000

// Input are the raw data of all sources.
type Input struct {
	Now         time.Time
	Since       time.Time
	Apt         [][]byte // history.log contents (current and rotated)
	System      model.SystemEvents
	BootAttempt model.BootAttempt
	Snapshots   model.Snapshots
	Audit       []model.AuditEntry
	Melder      model.MelderStatus
	// newly detected container image updates
	ImageDetections []model.ImageDetection
	Errors          []string
}

// Build turns the input into events, newest first.
func Build(in Input) []model.Event {
	var ev []model.Event
	for _, data := range in.Apt {
		ev = append(ev, AptEvents(data, time.Local)...)
	}
	ev = append(ev, BootEvents(in.System.Boots)...)
	ev = append(ev, DockerEvents(in.System.Docker)...)
	ev = append(ev, SnapshotEvents(in.Snapshots, time.Local)...)
	ev = append(ev, AuditEvents(in.Audit)...)
	ev = append(ev, MelderEvents(in.Melder)...)
	ev = append(ev, ImageEvents(in.ImageDetections)...)
	if b := in.BootAttempt; b.Present && b.Fallback && b.Since > 0 {
		ev = append(ev, model.Event{Time: b.Since, Kind: KindBoot, Level: "warn", Key: "ev.boot_fallback",
			Text: "Rückfallstart: Ein vorheriger Start kam nicht bis zum Ende", Source: "startversuch"})
	}
	from, to := in.Since.Unix(), in.Now.Unix()
	out := ev[:0]
	for _, e := range ev {
		if e.Time >= from && e.Time <= to {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	if len(out) > MaxEvents {
		out = out[:MaxEvents]
	}
	if out == nil {
		out = []model.Event{}
	}
	return out
}

// ---------------- apt ----------------

var aptPkgRe = regexp.MustCompile(`([^\s,()]+) \(([^)]*)\)`)

// AptRun is one block of /var/log/apt/history.log.
type AptRun struct {
	Start, End time.Time
	Command    string
	User       string
	Upgrade    []string
	Install    []string
	Remove     []string
	Error      string
	Packages   []AptPackage // every package of the run with its versions
}

// AptPackage is one package of an apt run. Action is upgrade, downgrade,
// reinstall, install, remove or purge; From is the version before, To the
// version after (empty for remove/purge).
type AptPackage struct {
	Name   string `json:"name"`
	Arch   string `json:"arch,omitempty"`
	Action string `json:"action"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Auto   bool   `json:"auto,omitempty"` // installed as a dependency
}

// aptPackages reads "name:arch (versions)" entries of one history line.
// Upgrade/Downgrade: (old, new); Install/Reinstall: (version[, automatic]);
// Remove/Purge: (version).
func aptPackages(action, list string) []AptPackage {
	var out []AptPackage
	for _, m := range aptPkgRe.FindAllStringSubmatch(list, -1) {
		name, arch, _ := strings.Cut(m[1], ":")
		p := AptPackage{Name: name, Arch: arch, Action: action}
		var v []string
		for _, f := range strings.Split(m[2], ",") {
			if f = strings.TrimSpace(f); f == "automatic" {
				p.Auto = true
			} else if f != "" {
				v = append(v, f)
			}
		}
		switch {
		case (action == "upgrade" || action == "downgrade") && len(v) >= 2:
			p.From, p.To = v[0], v[1]
		case action == "remove" || action == "purge":
			if len(v) > 0 {
				p.From = v[0]
			}
		case len(v) > 0:
			p.To = v[len(v)-1]
		}
		out = append(out, p)
	}
	return out
}

func pkgNames(list string) []string {
	var out []string
	for _, m := range aptPkgRe.FindAllStringSubmatch(list, -1) {
		name, _, _ := strings.Cut(m[1], ":")
		out = append(out, name)
	}
	return out
}

func aptTime(v string, loc *time.Location) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", strings.Join(strings.Fields(v), " "), loc)
	if err != nil {
		return time.Time{}
	}
	return t
}

// ParseApt reads history.log blocks.
func ParseApt(data []byte, loc *time.Location) []AptRun {
	var out []AptRun
	var cur *AptRun
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 4<<20) // Upgrade lines can be very long
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ": ")
		if !ok {
			continue
		}
		val = strings.TrimSpace(val)
		if key == "Start-Date" {
			out = append(out, AptRun{Start: aptTime(val, loc)})
			cur = &out[len(out)-1]
			continue
		}
		if cur == nil {
			continue
		}
		switch key {
		case "End-Date":
			cur.End = aptTime(val, loc)
		case "Commandline":
			f := strings.Fields(val)
			if len(f) > 0 {
				cur.Command = filepath.Base(f[0])
				if (cur.Command == "apt" || cur.Command == "apt-get") && len(f) > 1 {
					for _, a := range f[1:] {
						if !strings.HasPrefix(a, "-") {
							cur.Command += " " + a
							break
						}
					}
				}
			}
		case "Requested-By":
			cur.User, _, _ = strings.Cut(val, " ")
		case "Upgrade", "Downgrade", "Reinstall":
			cur.Upgrade = append(cur.Upgrade, pkgNames(val)...)
			cur.Packages = append(cur.Packages, aptPackages(strings.ToLower(key), val)...)
		case "Install":
			cur.Install = append(cur.Install, pkgNames(val)...)
			cur.Packages = append(cur.Packages, aptPackages("install", val)...)
		case "Remove", "Purge":
			cur.Remove = append(cur.Remove, pkgNames(val)...)
			cur.Packages = append(cur.Packages, aptPackages(strings.ToLower(key), val)...)
		case "Error":
			cur.Error = val
		}
	}
	return out
}

// AptEvents converts apt runs to events.
func AptEvents(data []byte, loc *time.Location) []model.Event {
	var out []model.Event
	for _, r := range ParseApt(data, loc) {
		if r.Start.IsZero() || len(r.Upgrade)+len(r.Install)+len(r.Remove) == 0 && r.Error == "" {
			continue
		}
		t := r.End
		if t.IsZero() {
			t = r.Start
		}
		all := append(append(append([]string{}, r.Upgrade...), r.Install...), r.Remove...)
		shown := all
		if len(shown) > 8 {
			shown = shown[:8]
		}
		p := map[string]any{"upgraded": len(r.Upgrade), "installed": len(r.Install), "removed": len(r.Remove),
			"packages": shown, "more": len(all) - len(shown), "command": r.Command, "details": r.Packages,
			"start": r.Start.Unix()}
		if r.User != "" {
			p["user"] = r.User
		}
		e := model.Event{Time: t.Unix(), Kind: KindUpdate, Level: "ok", Key: "ev.update", Params: p, Source: "apt",
			Text: aptText(r)}
		if r.Error != "" {
			e.Level, e.Key = "warn", "ev.update_error"
			p["error"] = r.Error
			e.Text = "Paketaktualisierung mit Fehler: " + r.Error
		}
		out = append(out, e)
	}
	return out
}

// aptText names the packages: up to three with their versions, more as
// counts plus the first names.
func aptText(r AptRun) string {
	verb := map[string]string{"upgrade": "aktualisiert", "downgrade": "zurückgestuft", "reinstall": "neu eingespielt",
		"install": "installiert", "remove": "entfernt", "purge": "entfernt"}
	who := r.Command
	if r.User != "" {
		who += ", " + r.User
	}
	if n := len(r.Packages); n > 0 && n <= 3 {
		parts := make([]string, 0, n)
		for _, p := range r.Packages {
			switch {
			case p.From != "" && p.To != "":
				parts = append(parts, fmt.Sprintf("%s %s → %s %s", p.Name, p.From, p.To, verb[p.Action]))
			case p.To != "":
				parts = append(parts, fmt.Sprintf("%s %s %s", p.Name, p.To, verb[p.Action]))
			default:
				parts = append(parts, fmt.Sprintf("%s %s %s", p.Name, p.From, verb[p.Action]))
			}
		}
		return strings.Join(parts, "; ") + " (" + who + ")"
	}
	var c []string
	for _, x := range []struct {
		n    int
		word string
	}{{len(r.Upgrade), "aktualisiert"}, {len(r.Install), "neu"}, {len(r.Remove), "entfernt"}} {
		if x.n > 0 {
			c = append(c, fmt.Sprintf("%d %s", x.n, x.word))
		}
	}
	var names []string
	for i, p := range r.Packages {
		if i == 4 {
			names = append(names, "…")
			break
		}
		names = append(names, p.Name)
	}
	return fmt.Sprintf("%d Pakete: %s – %s (%s)", len(r.Packages), strings.Join(c, ", "), strings.Join(names, ", "), who)
}

// ---------------- boots ----------------

type jsonBoot struct {
	Index int    `json:"index"`
	ID    string `json:"boot_id"`
	First int64  `json:"first_entry"` // µs
	Last  int64  `json:"last_entry"`
}

var bootDateRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}`)

// ParseBoots reads `journalctl --list-boots -o json` (or, as a fallback,
// the text table of older versions), oldest first.
func ParseBoots(data []byte, loc *time.Location) []model.BootEntry {
	var out []model.BootEntry
	var raw []jsonBoot
	if json.Unmarshal(bytes.TrimSpace(data), &raw) == nil {
		for _, b := range raw {
			out = append(out, model.BootEntry{Index: b.Index, ID: b.ID, First: b.First / 1e6, Last: b.Last / 1e6})
		}
	} else {
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			idx, err := strconv.Atoi(f[0])
			if err != nil {
				continue
			}
			d := bootDateRe.FindAllString(line, 2)
			if len(d) < 2 {
				continue
			}
			first, err1 := time.ParseInLocation("2006-01-02 15:04:05", d[0], loc)
			last, err2 := time.ParseInLocation("2006-01-02 15:04:05", d[1], loc)
			if err1 != nil || err2 != nil {
				continue
			}
			out = append(out, model.BootEntry{Index: idx, ID: f[1], First: first.Unix(), Last: last.Unix()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].First < out[j].First })
	return out
}

// BootEvents makes one event per boot; the end of the previous boot gives
// the downtime.
func BootEvents(boots []model.BootEntry) []model.Event {
	var out []model.Event
	for i, b := range boots {
		id := b.ID
		if len(id) > 8 {
			id = id[:8]
		}
		p := map[string]any{"boot_id": id, "index": b.Index}
		text := "System gestartet"
		if i > 0 && boots[i-1].Last > 0 {
			down := b.First - boots[i-1].Last
			if down < 0 {
				down = 0
			}
			p["previous_end"] = boots[i-1].Last
			p["downtime"] = down
			text = fmt.Sprintf("System gestartet (vorher %s aus)", Duration(down))
		}
		out = append(out, model.Event{Time: b.First, Kind: KindBoot, Level: "info", Key: "ev.boot", Params: p,
			Text: text, Source: "journal"})
	}
	return out
}

// Duration formats seconds as "3 min", "2 h 5 min", "4 Tage".
func Duration(s int64) string {
	switch {
	case s < 60:
		return fmt.Sprintf("%d s", s)
	case s < 3600:
		return fmt.Sprintf("%d min", s/60)
	case s < 86400:
		if m := s % 3600 / 60; m > 0 {
			return fmt.Sprintf("%d h %d min", s/3600, m)
		}
		return fmt.Sprintf("%d h", s/3600)
	}
	if s/86400 == 1 {
		return "1 Tag"
	}
	return fmt.Sprintf("%d Tage", s/86400)
}

// ---------------- docker ----------------

type dockerMsg struct {
	Type   string `json:"Type"`
	Action string `json:"Action"`
	Actor  struct {
		Attributes map[string]string `json:"Attributes"`
	} `json:"Actor"`
	Time int64 `json:"time"`
}

// ParseDockerEvents reads the JSON stream of GET /events (one object per
// line or concatenated). Only die (exit ≠ 0), oom and restart are kept.
func ParseDockerEvents(data []byte) []model.DockerEvent {
	var out []model.DockerEvent
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var m dockerMsg
		if err := dec.Decode(&m); err != nil {
			break
		}
		if m.Type != "container" {
			continue
		}
		code := m.Actor.Attributes["exitCode"]
		switch m.Action {
		case "die":
			if code == "0" || code == "" {
				continue
			}
		case "oom", "restart":
		default:
			continue
		}
		out = append(out, model.DockerEvent{Time: m.Time, Action: m.Action, Name: m.Actor.Attributes["name"], ExitCode: code})
	}
	return out
}

// DockerEvents converts container events; repeated crashes of the same
// container within 15 minutes are merged (crash loops would flood the list).
func DockerEvents(in []model.DockerEvent) []model.Event {
	sorted := append([]model.DockerEvent(nil), in...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Time < sorted[j].Time })
	var out []model.Event
	last := map[string]int{} // name+action -> index in out
	for _, d := range sorted {
		key := d.Name + "\x00" + d.Action
		if i, ok := last[key]; ok && d.Time-out[i].Time <= 900 {
			out[i].Params["count"] = out[i].Params["count"].(int) + 1
			out[i].Params["last"] = d.Time
			out[i].Time = d.Time
			continue
		}
		e := model.Event{Time: d.Time, Source: "docker", Params: map[string]any{"name": d.Name, "count": 1, "first": d.Time}}
		switch d.Action {
		case "die":
			e.Kind, e.Level, e.Key = KindWarning, "warn", "ev.container_died"
			e.Params["exit_code"] = d.ExitCode
			e.Text = fmt.Sprintf("Container %s abgestürzt (Exit-Code %s)", d.Name, d.ExitCode)
		case "oom":
			e.Kind, e.Level, e.Key = KindWarning, "warn", "ev.container_oom"
			e.Text = fmt.Sprintf("Container %s: Speicher erschöpft (OOM)", d.Name)
		case "restart":
			e.Kind, e.Level, e.Key = KindChange, "info", "ev.container_restart"
			e.Text = fmt.Sprintf("Container %s neu gestartet", d.Name)
		}
		out = append(out, e)
		last[key] = len(out) - 1
	}
	return out
}

// ---------------- snapshots ----------------

// SnapshotEvents makes one event per day (count and shares) plus one
// warning per share whose newest snapshot is too old.
func SnapshotEvents(s model.Snapshots, loc *time.Location) []model.Event {
	type day struct {
		count  int
		last   int64
		shares map[string]bool
	}
	days := map[string]*day{}
	var out []model.Event
	for _, g := range s.Groups {
		for _, sn := range g.Snapshots {
			k := time.Unix(sn.Time, 0).In(loc).Format("2006-01-02")
			d := days[k]
			if d == nil {
				d = &day{shares: map[string]bool{}}
				days[k] = d
			}
			d.count++
			d.shares[g.Name] = true
			if sn.Time > d.last {
				d.last = sn.Time
			}
		}
		if g.Stale && s.MaxAgeHours > 0 && g.Newest > 0 {
			out = append(out, model.Event{Time: g.Newest + int64(s.MaxAgeHours)*3600, Kind: KindWarning, Level: "warn",
				Key: "ev.snapshot_stale", Params: map[string]any{"share": g.Name, "newest": g.Newest, "max_age_hours": s.MaxAgeHours},
				Text: fmt.Sprintf("Kein neuer Snapshot von %s seit über %d h", g.Name, s.MaxAgeHours), Source: "snapshots"})
		}
	}
	for k, d := range days {
		out = append(out, model.Event{Time: d.last, Kind: KindSnapshot, Level: "ok", Key: "ev.snapshots",
			Params: map[string]any{"day": k, "count": d.count, "shares": len(d.shares)},
			Text:   fmt.Sprintf("%d Snapshots von %d Freigaben", d.count, len(d.shares)), Source: "snapshots"})
	}
	return out
}

// ---------------- audit log ----------------

// actionLabels are German fallback texts of audited actions.
var actionLabels = map[string]string{
	"user.create": "Benutzer angelegt", "user.password": "Passwort geändert", "user.lock": "Benutzer gesperrt/entsperrt",
	"user.groups": "Gruppen geändert", "user.ssh": "SSH-Zugang geändert", "user.delete": "Benutzer gelöscht",
	"group.create": "Gruppe angelegt", "group.delete": "Gruppe gelöscht",
	"samba.migrate": "Samba-Konfiguration umgestellt", "share.create": "Freigabe angelegt", "share.update": "Freigabe geändert",
	"share.remove": "Freigabe entfernt", "share.delete_data": "Freigabe-Daten gelöscht", "share.set_acl": "Zugriffsrechte geändert",
	"snapshot.restore": "Aus Snapshot wiederhergestellt", "snapshot.create": "Snapshot angelegt", "snapshot.btrbk": "btrbk gestartet",
	"system.upgrade": "Updates eingespielt", "system.power": "Neustart/Ausschalten", "system.reboot_time": "Neustartzeit geändert",
	"task.action": "Aufgabe gesteuert", "storage.scrub": "Scrub gesteuert", "storage.smart_test": "SMART-Test gestartet",
	"storage.fstrim": "TRIM gestartet", "stack.action": "Compose-Stack gesteuert",
	"hw.command": "Hardware-Befehl", "docker.action": "Container gesteuert", "vm.action": "VM gesteuert",
	"vm.display": "VM-Bildschirm geöffnet", "vm.serial": "Serielle VM-Konsole geöffnet",
	"melder.save": "Benachrichtigungen geändert", "melder.test": "Testnachricht gesendet",
	"energy.create": "Energie-Zeitplan angelegt", "energy.delete": "Energie-Zeitplan gelöscht",
	"net.apply": "Netzwerk geändert (wartet auf Bestätigung)", "net.confirm": "Netzwerk-Änderung bestätigt",
	"net.revert": "Netzwerk-Änderung zurückgenommen", "net.rollback": "Netzwerk-Änderung automatisch zurückgenommen",
	"catalog.install": "App installiert", "catalog.remove": "App entfernt",
	"totp.start": "Zwei-Faktor-Einrichtung begonnen", "totp.confirm": "Zwei-Faktor-Anmeldung eingeschaltet",
	"totp.disable": "Zwei-Faktor-Anmeldung ausgeschaltet", "totp.reset": "Zwei-Faktor-Anmeldung zurückgesetzt (Konsole)",
}

// Target extracts the object of an audited action from its parameters.
func Target(params map[string]any) string {
	for _, k := range []string{"name", "id", "mount", "device", "timer", "snapshot", "channel", "line", "time"} {
		if v, ok := params[k].(string); ok && v != "" {
			return v
		}
	}
	for _, k := range []string{"spec", "user"} {
		if m, ok := params[k].(map[string]any); ok {
			if v, ok := m["name"].(string); ok {
				return v
			}
		}
	}
	return ""
}

// AuditEvents converts audit entries: logins and changes.
func AuditEvents(entries []model.AuditEntry) []model.Event {
	var out []model.Event
	for _, a := range entries {
		t, err := time.Parse(time.RFC3339, a.Time)
		if err != nil {
			continue
		}
		e := model.Event{Time: t.Unix(), Source: "audit"}
		if a.Action == "login.password" {
			continue // first step of a two-factor login; the "login" entry follows
		}
		if a.Action == "login" {
			e.Kind = KindLogin
			user, _ := a.Params["user"].(string)
			if user == "" {
				user = a.User
			}
			e.Params = map[string]any{"user": user, "ip": a.IP}
			if f, ok := a.Params["factor"].(string); ok {
				e.Params["factor"] = f // totp or recovery
			}
			if a.Result == "ok" {
				e.Level, e.Key = "info", "ev.login"
				e.Text = fmt.Sprintf("Anmeldung %s (%s)", user, a.IP)
			} else {
				e.Level, e.Key = "warn", "ev.login_failed"
				e.Params["reason"] = a.Error
				e.Text = fmt.Sprintf("Anmeldung fehlgeschlagen: %s (%s)", user, a.IP)
			}
			out = append(out, e)
			continue
		}
		target := Target(a.Params)
		action := a.Params["action"]
		e.Kind, e.Level, e.Key = KindChange, "info", "ev.change"
		e.Params = map[string]any{"user": a.User, "ip": a.IP, "action": a.Action, "target": target, "result": a.Result}
		if act, ok := action.(string); ok && act != "" {
			e.Params["sub"] = act
		}
		label := actionLabels[a.Action]
		if label == "" {
			label = a.Action
		}
		e.Text = a.User + ": " + label
		if target != "" {
			e.Text += " – " + target
		}
		if a.Result != "ok" {
			e.Level = "warn"
			e.Params["error"] = a.Error
			e.Text += " (fehlgeschlagen)"
		}
		out = append(out, e)
	}
	return out
}

// ---------------- nasmelder ----------------

// MelderEvents shows current nasmelder warnings at the time they started.
func MelderEvents(m model.MelderStatus) []model.Event {
	var out []model.Event
	for _, c := range m.Checks {
		if c.Level != "warn" && c.Level != "critical" {
			continue
		}
		t, err := time.Parse(time.RFC3339, c.Since)
		if err != nil {
			continue
		}
		out = append(out, model.Event{Time: t.Unix(), Kind: KindWarning, Level: c.Level, Key: "ev.warning",
			Params: map[string]any{"check": c.Check, "key": c.Key, "title": c.Title, "text": c.Text},
			Text:   c.Title, Source: "nasmelder"})
	}
	return out
}

// ImageEvents shows newly detected container image updates.
func ImageEvents(ds []model.ImageDetection) []model.Event {
	var out []model.Event
	for _, d := range ds {
		p := map[string]any{"image": d.Image, "container": d.Container, "digest": d.Digest}
		if d.Project != "" {
			p["project"] = d.Project
		}
		out = append(out, model.Event{Time: d.Time, Kind: KindUpdate, Level: "info", Key: "ev.image_update", Params: p,
			Text: fmt.Sprintf("Neues Image verfügbar: %s (%s)", d.Image, d.Container), Source: "images"})
	}
	return out
}

// NormKind maps the old kind names (neustart, sicherung, aenderung, anmeldung,
// warnung) to the current ones.
func NormKind(k string) string {
	switch k {
	case "neustart":
		return KindBoot
	case "sicherung":
		return KindBackup
	case "aenderung":
		return KindChange
	case "anmeldung":
		return KindLogin
	case "warnung":
		return KindWarning
	}
	return k
}

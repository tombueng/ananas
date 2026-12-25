// Package gettingstarted is the setup checklist of the overview page: a few
// things to do once on a new NAS (second factor, notifications, app accounts,
// certificate, backups, snapshots). Every check is limited to 3 seconds;
// what cannot be checked is "unknown", not an error.
package gettingstarted

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// Timeout of every single check.
const Timeout = 3 * time.Second

// Def describes one point.
type Def struct {
	ID, Title, TitleEN, Text, TextEN, Link string
}

// Defs are the points in display order.
var Defs = []Def{
	{"totp", "Zwei-Faktor-Anmeldung einrichten", "Set up two-factor login",
		"Schützt die Anmeldung zusätzlich mit einem Code aus einer Authenticator-App.",
		"Protects your login with an additional code from an authenticator app.", "/account"},
	{"notifications", "Benachrichtigungen einrichten", "Set up notifications",
		"nasmelder meldet Probleme per ntfy oder Mail – mindestens ein Kanal sollte eingeschaltet sein.",
		"nasmelder reports problems via ntfy or e-mail – at least one channel should be enabled.", "/notifications"},
	{"immich", "Immich einrichten", "Set up Immich",
		"Beim ersten Aufruf das Administratorkonto in Immich anlegen.",
		"Create the administrator account in Immich on first visit.", "http://{host}:2283/"},
	{"dockge", "Dockge-Konto anlegen", "Create a Dockge account",
		"Ohne Konto könnte sich jeder im Heimnetz als Erster anmelden und Container steuern.",
		"Without an account anyone on the home network could sign up first and control containers.", "http://{host}:5002/"},
	{"arcane", "Arcane nur über das Portal", "Arcane only through the portal",
		"Arcane steuert alle Container. Anmelden soll man sich dort nur über das Portal (OIDC), ohne eigene lokale Konten.",
		"Arcane controls all containers. Signing in there should only work through the portal (OIDC), without local accounts.", "https://{host}:5002/"},
	{"certificate", "TLS-Zertifikat", "TLS certificate",
		"Ein Let's-Encrypt-Zertifikat ist vorhanden und wird automatisch erneuert (ohne Erneuerung: noch mindestens 7 Tage gültig).",
		"A Let's Encrypt certificate exists and renews automatically (without renewal: valid for at least 7 more days).", "/system"},
	{"offsite_backup", "Sicherung nach außen", "Off-site backup",
		"Diese NAS sichert sich zusätzlich an einen zweiten Standort.",
		"This NAS also backs up to a second site.", "/backup"},
	{"ha_backup", "Home-Assistant-Sicherung", "Home Assistant backup",
		"Home Assistant legt regelmäßig Sicherungen auf der NAS ab (die neueste ist jünger als 8 Tage).",
		"Home Assistant regularly stores backups on the NAS (the newest is less than 8 days old).", "/backup"},
	{"snapshots", "Snapshots aktuell", "Snapshots up to date",
		"Jede Freigabe hat einen Snapshot, der jünger als 3 Stunden ist.",
		"Every share has a snapshot that is less than 3 hours old.", "/snapshots"},
}

// Known reports whether id names a point.
func Known(id string) bool {
	for _, d := range Defs {
		if d.ID == id {
			return true
		}
	}
	return false
}

func unknown(hint, hintEN string) model.SetupCheck {
	return model.SetupCheck{Unknown: true, Hint: hint, HintEN: hintEN}
}

// WithTimeout runs a check and gives "unknown" when it takes too long.
func WithTimeout(ctx context.Context, f func(ctx context.Context) model.SetupCheck) model.SetupCheck {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	ch := make(chan model.SetupCheck, 1)
	go func() { ch <- f(ctx) }()
	select {
	case r := <-ch:
		return r
	case <-ctx.Done():
		return unknown("Prüfung dauerte zu lange", "Check took too long")
	}
}

// ---------------- checks in the root helper ----------------

// Melder: at least one nasmelder channel enabled.
func Melder(s model.MelderSettings) model.SetupCheck {
	if !s.Available {
		return unknown("nasmelder-Konfiguration nicht lesbar: "+s.Error, "nasmelder configuration not readable: "+s.Error)
	}
	var on []string
	if s.Channels.Ntfy.Enabled {
		on = append(on, "ntfy")
	}
	if s.Channels.Mail.Enabled {
		on = append(on, "Mail")
	}
	if len(on) == 0 {
		return model.SetupCheck{Hint: "Kein Kanal eingeschaltet", HintEN: "No channel enabled"}
	}
	return model.SetupCheck{Done: true, Hint: "Eingeschaltet: " + strings.Join(on, ", "), HintEN: "Enabled: " + strings.Join(on, ", ")}
}

// Dockge counts the rows of the user table with the sqlite3 command
// (read-only). Without the command the point stays unknown.
func Dockge(ctx context.Context, run sysexec.Cmd, db string) model.SetupCheck {
	if db == "" {
		return unknown("nicht eingerichtet (einrichtung.dockge_db)", "not configured (einrichtung.dockge_db)")
	}
	st, err := os.Stat(db)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// no database = Dockge is not installed, nothing to secure
			return model.SetupCheck{Absent: true, Hint: "Dockge nicht installiert", HintEN: "Dockge not installed"}
		}
		return unknown(err.Error(), err.Error())
	}
	// leftover data of a Dockge that has been removed (the container is gone): nothing to secure
	if out, err := run(ctx, "", "docker", "inspect", "--format", "{{.State.Status}}", "dockge"); err != nil &&
		(strings.Contains(out, "No such object") || strings.Contains(out, "No such container")) {
		return model.SetupCheck{Absent: true, Hint: "Dockge läuft nicht mehr (nur alte Daten in " + filepath.Dir(filepath.Dir(db)) + ")",
			HintEN: "Dockge is gone (only old data in " + filepath.Dir(filepath.Dir(db)) + ")"}
	}
	if st.Size() == 0 {
		return model.SetupCheck{Hint: "Datenbank ist leer", HintEN: "Database is empty"}
	}
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return unknown("nicht prüfbar: Befehl sqlite3 fehlt (apt install sqlite3)", "cannot check: sqlite3 command missing (apt install sqlite3)")
	}
	out, err := run(ctx, "", "sqlite3", "-readonly", db, `SELECT COUNT(*) FROM "user";`)
	if err != nil {
		return unknown("nicht prüfbar: "+strings.TrimSpace(out), "cannot check: "+strings.TrimSpace(out))
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return unknown("unerwartete Antwort von sqlite3", "unexpected answer from sqlite3")
	}
	if n == 0 {
		return model.SetupCheck{Hint: "Noch kein Benutzer angelegt", HintEN: "No user created yet"}
	}
	return model.SetupCheck{Done: true, Hint: fmt.Sprintf("%d Benutzer", n), HintEN: fmt.Sprintf("%d user(s)", n)}
}

// LetsEncryptDir is where certbot keeps its certificates.
var LetsEncryptDir = "/etc/letsencrypt"

// Certificate: first certificate of the PEM file. path "" = the first
// certificate certbot manages (/etc/letsencrypt/live/*/fullchain.pem).
// A certificate certbot renews by itself (renewal/<name>.conf plus an
// active certbot.timer or cron job) is done as long as it is valid; any
// other one needs more than days left.
func Certificate(ctx context.Context, run sysexec.Cmd, path string, days int, now time.Time) model.SetupCheck {
	if path == "" {
		m, _ := filepath.Glob(filepath.Join(LetsEncryptDir, "live", "*", "fullchain.pem"))
		if len(m) == 0 {
			return model.SetupCheck{Hint: "Kein Let's-Encrypt-Zertifikat gefunden (" + filepath.Join(LetsEncryptDir, "live") + ")",
				HintEN: "No Let's Encrypt certificate found (" + filepath.Join(LetsEncryptDir, "live") + ")"}
		}
		path = m[0]
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return model.SetupCheck{Hint: "Zertifikat fehlt (" + path + ")", HintEN: "Certificate missing (" + path + ")"}
		}
		return unknown(err.Error(), err.Error())
	}
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return unknown("keine Zertifikate in der Datei", "no certificates in the file")
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return unknown("Zertifikat nicht lesbar: "+err.Error(), "certificate unreadable: "+err.Error())
		}
		name := c.Subject.CommonName
		if len(c.DNSNames) > 0 {
			name = strings.Join(c.DNSNames, ", ")
		}
		left := int(c.NotAfter.Sub(now).Hours() / 24)
		hint := fmt.Sprintf("%s, gültig bis %s (noch %d Tage)", name, c.NotAfter.Local().Format("02.01.2006"), left)
		hintEN := fmt.Sprintf("%s, valid until %s (%d days left)", name, c.NotAfter.Format("2006-01-02"), left)
		if c.NotAfter.Before(now) {
			return model.SetupCheck{Hint: name + ", abgelaufen am " + c.NotAfter.Local().Format("02.01.2006"),
				HintEN: name + ", expired on " + c.NotAfter.Format("2006-01-02")}
		}
		if how := autoRenew(ctx, run, path); how != "" {
			return model.SetupCheck{Done: true, Hint: hint + ", wird automatisch erneuert (" + how + ")",
				HintEN: hintEN + ", renews automatically (" + how + ")"}
		}
		return model.SetupCheck{Done: c.NotAfter.Sub(now) > time.Duration(days)*24*time.Hour,
			Hint: hint + ", keine automatische Erneuerung gefunden", HintEN: hintEN + ", no automatic renewal found"}
	}
}

// autoRenew names what renews the certificate at path ("certbot.timer",
// "cron"), or "" when nothing does. Only certificates below
// LetsEncryptDir/live/<name>/ with a renewal/<name>.conf qualify.
func autoRenew(ctx context.Context, run sysexec.Cmd, path string) string {
	live := filepath.Join(LetsEncryptDir, "live") + string(filepath.Separator)
	if !strings.HasPrefix(filepath.Clean(path), live) {
		return ""
	}
	name := strings.SplitN(strings.TrimPrefix(filepath.Clean(path), live), string(filepath.Separator), 2)[0]
	if _, err := os.Stat(filepath.Join(LetsEncryptDir, "renewal", name+".conf")); err != nil {
		return ""
	}
	if run != nil {
		if out, err := run(ctx, "", "systemctl", "is-enabled", "certbot.timer"); err == nil && strings.TrimSpace(out) == "enabled" {
			return "certbot.timer"
		}
	}
	for _, f := range []string{"/etc/cron.d/certbot", "/etc/cron.daily/certbot"} {
		if _, err := os.Stat(f); err == nil {
			return "cron"
		}
	}
	return ""
}

// Arcane reads the environment of the Arcane container. Arcane takes its
// login settings from ARCANE_AUTH_LOCAL_ENABLED and ARCANE_OIDC_ENABLED;
// no secret values are returned or shown.
func Arcane(ctx context.Context, run sysexec.Cmd, container string) model.SetupCheck {
	if container == "" {
		return model.SetupCheck{Absent: true}
	}
	// no Docker on this device: nothing to secure
	if _, err := exec.LookPath("docker"); err != nil {
		return model.SetupCheck{Absent: true, Hint: "Docker nicht installiert", HintEN: "Docker not installed"}
	}
	out, err := run(ctx, "", "docker", "inspect", "--format", "{{json .Config.Env}}", container)
	if err != nil {
		if strings.Contains(out, "No such object") || strings.Contains(out, "No such container") {
			return model.SetupCheck{Absent: true, Hint: "Arcane nicht installiert", HintEN: "Arcane not installed"}
		}
		return unknown("nicht prüfbar (docker inspect)", "cannot check (docker inspect)")
	}
	var env []string
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &env) != nil {
		return unknown("unerwartete Antwort von docker inspect", "unexpected answer from docker inspect")
	}
	vars := map[string]string{}
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok && (k == "ARCANE_AUTH_LOCAL_ENABLED" || k == "ARCANE_OIDC_ENABLED") {
			vars[k] = strings.ToLower(strings.TrimSpace(v))
		}
	}
	local, set := vars["ARCANE_AUTH_LOCAL_ENABLED"]
	switch {
	case !set:
		return unknown("Anmeldung in den Arcane-Einstellungen festgelegt, von außen nicht prüfbar",
			"login is set in Arcane's own settings, cannot check from outside")
	case local != "false":
		return model.SetupCheck{Hint: "Lokale Anmeldung eingeschaltet (ARCANE_AUTH_LOCAL_ENABLED=" + local + ")",
			HintEN: "Local login enabled (ARCANE_AUTH_LOCAL_ENABLED=" + local + ")"}
	case vars["ARCANE_OIDC_ENABLED"] != "true":
		return model.SetupCheck{Hint: "Lokale Anmeldung aus, aber OIDC nicht eingeschaltet", HintEN: "Local login off, but OIDC not enabled"}
	}
	return model.SetupCheck{Done: true, Hint: "Anmeldung nur über das Portal (OIDC), lokale Konten aus",
		HintEN: "Login only through the portal (OIDC), local accounts off"}
}

// NewestFile: the newest regular file below dir (at most 3 levels, 20 000
// entries) is younger than days.
func NewestFile(ctx context.Context, dir string, days int, now time.Time) model.SetupCheck {
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// the folder only exists where Home Assistant stores its backups (not on every device)
			return model.SetupCheck{Absent: true, Hint: "Kein Sicherungsordner auf diesem Gerät (" + dir + ")", HintEN: "No backup folder on this device (" + dir + ")"}
		}
		return unknown(err.Error(), err.Error())
	}
	var newest time.Time
	name := ""
	count := 0
	base := strings.Count(filepath.Clean(dir), string(filepath.Separator))
	stop := errors.New("stop")
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil || count > 20000 {
			return stop
		}
		count++
		if d.IsDir() {
			if strings.Count(p, string(filepath.Separator))-base >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().After(newest) {
			newest, name = info.ModTime(), d.Name()
		}
		return nil
	})
	if err == stop && ctx.Err() != nil {
		return unknown("Prüfung dauerte zu lange", "Check took too long")
	}
	if newest.IsZero() {
		return model.SetupCheck{Hint: "Noch keine Sicherung gefunden", HintEN: "No backup found yet"}
	}
	age := now.Sub(newest)
	h := fmt.Sprintf("neueste: %s vom %s", name, newest.Local().Format("02.01.2006 15:04"))
	he := fmt.Sprintf("newest: %s from %s", name, newest.Format("2006-01-02 15:04"))
	return model.SetupCheck{Done: age < time.Duration(days)*24*time.Hour, Hint: h, HintEN: he}
}

// ---------------- checks in the web process ----------------

// Immich asks the server config endpoint whether onboarding is done.
func Immich(ctx context.Context, client *http.Client, url string) model.SetupCheck {
	if url == "" {
		return unknown("nicht eingerichtet (einrichtung.immich_url)", "not configured (einrichtung.immich_url)")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return unknown(err.Error(), err.Error())
	}
	resp, err := client.Do(req)
	if err != nil {
		return unknown("Immich nicht erreichbar", "Immich not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return unknown(fmt.Sprintf("Immich antwortet HTTP %d", resp.StatusCode), fmt.Sprintf("Immich answers HTTP %d", resp.StatusCode))
	}
	var c struct {
		IsOnboarded *bool `json:"isOnboarded"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&c); err != nil || c.IsOnboarded == nil {
		return unknown("unerwartete Antwort von Immich", "unexpected answer from Immich")
	}
	if !*c.IsOnboarded {
		return model.SetupCheck{Hint: "Ersteinrichtung noch offen", HintEN: "Onboarding not finished"}
	}
	return model.SetupCheck{Done: true}
}

// Snapshots: every share has a fresh snapshot.
func Snapshots(s model.Snapshots) model.SetupCheck {
	if !s.Available {
		return unknown("Snapshots nicht lesbar: "+s.Error, "snapshots not readable: "+s.Error)
	}
	if len(s.Groups) == 0 {
		return model.SetupCheck{Hint: "Keine Snapshots gefunden", HintEN: "No snapshots found"}
	}
	var stale []string
	for _, g := range s.Groups {
		if g.Stale {
			stale = append(stale, g.Name)
		}
	}
	if len(stale) > 0 {
		return model.SetupCheck{Hint: "Veraltet: " + strings.Join(stale, ", "), HintEN: "Outdated: " + strings.Join(stale, ", ")}
	}
	return model.SetupCheck{Done: true, Hint: fmt.Sprintf("%d Freigaben aktuell", len(s.Groups)),
		HintEN: fmt.Sprintf("%d shares up to date", len(s.Groups))}
}

// Send: off-site backup configured.
func Send(b model.BackupSend) model.SetupCheck {
	if b.Configured {
		return model.SetupCheck{Done: true}
	}
	return model.SetupCheck{Hint: "wartet auf den zweiten Standort", HintEN: "waiting for the second site"}
}

// ---------------- assembling ----------------

// Build turns results into items. host replaces {host} in links.
func Build(results map[string]model.SetupCheck, checked map[string]int64, hidden map[string]bool, links map[string]string,
	off []string, host string) model.Setup {
	out := model.Setup{Items: []model.SetupItem{}}
	skip := map[string]bool{}
	for _, id := range off {
		skip[id] = true
	}
	for _, d := range Defs {
		if skip[d.ID] {
			continue
		}
		r, ok := results[d.ID]
		if !ok {
			r = unknown("nicht geprüft", "not checked")
		}
		if r.Absent && !r.Done {
			continue // app not installed: nothing to do here
		}
		link := d.Link
		if l, ok := links[d.ID]; ok {
			link = l
		}
		it := model.SetupItem{ID: d.ID, Key: "setup." + d.ID, Title: d.Title, TitleEN: d.TitleEN, Text: d.Text, TextEN: d.TextEN,
			Done: r.Done, Unknown: r.Unknown && !r.Done, Hint: r.Hint, HintEN: r.HintEN, Hidden: hidden[d.ID], Checked: checked[d.ID]}
		if link != "" {
			it.External = strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://")
			it.Link = strings.ReplaceAll(link, "{host}", host)
		}
		out.Items = append(out.Items, it)
		out.Total++
		switch {
		case it.Done:
			out.Done++
		case it.Hidden:
			out.Hidden++
		case it.Unknown:
			out.Unknown++
		default:
			out.Open++
		}
	}
	return out
}

// ---------------- hidden points per user ----------------

// Hidden stores per user which points are hidden (JSON in the state dir).
type Hidden struct {
	Path string // "" = memory only
	mu   sync.Mutex
	mem  map[string][]string
}

// load needs h.mu held (parallel requests would race on the map).
func (h *Hidden) load() map[string][]string {
	if h.mem != nil {
		return h.mem
	}
	h.mem = map[string][]string{}
	if h.Path == "" {
		return h.mem
	}
	if b, err := os.ReadFile(h.Path); err == nil {
		var f struct {
			Hidden map[string][]string `json:"hidden"`
		}
		if json.Unmarshal(b, &f) == nil && f.Hidden != nil {
			h.mem = f.Hidden
		}
	}
	return h.mem
}

// For returns the hidden points of a user.
func (h *Hidden) For(user string) map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]bool{}
	for _, id := range h.load()[user] {
		out[NormID(id)] = true
	}
	return out
}

// legacyIDs are older point names (they may still be in the file of hidden points).
var legacyIDs = map[string]string{"meldungen": "notifications", "zertifikat": "certificate",
	"sicherung_aussen": "offsite_backup", "ha_sicherung": "ha_backup"}

// NormID returns the current name of a checklist point.
func NormID(id string) string {
	if n, ok := legacyIDs[id]; ok {
		return n
	}
	return id
}

// Set hides or shows a point; the file is written if possible (a failure
// keeps the setting in memory and is returned).
func (h *Hidden) Set(user, id string, hide bool) error {
	id = NormID(id)
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.load()
	var ids []string
	for _, x := range m[user] {
		if NormID(x) != id {
			ids = append(ids, x)
		}
	}
	if hide {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		delete(m, user)
	} else {
		m[user] = ids
	}
	if h.Path == "" {
		return nil
	}
	b, _ := json.Marshal(map[string]any{"hidden": m})
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o750); err != nil {
		return err
	}
	return fsx.WriteFileAtomic(h.Path, append(b, '\n'), 0o640)
}

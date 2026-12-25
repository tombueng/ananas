// Package engine runs the checks, updates the state, sends notifications and
// writes the status file for the web interface.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"time"

	"nasmelder/internal/check"
	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/notify"
	"nasmelder/internal/state"
	"nasmelder/internal/sys"
)

// Engine holds everything one cycle needs.
type Engine struct {
	Cfg      config.Config
	Sys      sys.System
	Log      *log.Logger
	Channels []notify.Channel
	State    *state.State
	Checks   []check.Check
	Version  string
	// Debug receives diagnostic messages of the checks (nil = off).
	Debug func(format string, a ...any)

	lastSent  time.Time
	lastError string
	// configured is false until the first run after a start or reload: keys
	// may have changed with the configuration, missing ones are dropped
	// without a message.
	configured bool
}

// New builds an engine from a configuration.
func New(cfg config.Config, s sys.System, lg *log.Logger, st *state.State, version string) *Engine {
	return &Engine{
		Cfg:      cfg,
		Sys:      s,
		Log:      lg,
		Channels: notify.Channels(cfg),
		State:    st,
		Checks:   check.FromConfig(cfg.Checks),
		Version:  version,
	}
}

// RunChecks runs all checks once with the per-check timeout. A check that
// panics or times out yields a warning and keeps its previous entries.
func RunChecks(ctx context.Context, checks []check.Check, env *check.Env, timeout time.Duration) ([]model.Result, map[string]bool) {
	var all []model.Result
	ran := map[string]bool{}
	for _, c := range checks {
		if ctx.Err() != nil {
			break
		}
		name := c.Name()
		cctx, cancel := context.WithTimeout(ctx, timeout)
		rs := runOne(cctx, c, env)
		timedOut := errors.Is(cctx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		cancel()
		if ctx.Err() != nil {
			break // shutting down: discard partial results
		}
		if timedOut {
			// Partial results are unreliable: keep all previous entries of
			// the check ("*" matches every key of this check).
			rs = []model.Result{
				{Check: name, Key: "*", Keep: true},
				{Check: name, Key: name + ".timeout", Level: model.Warn,
					Title: fmt.Sprintf("Prüfung „%s“ hängt", check.Labels[name]),
					Text: fmt.Sprintf("Die Prüfung „%s“ brauchte länger als %s und wurde abgebrochen. Meist hängt ein Programm, etwa smartctl an einem Laufwerk, das nicht mehr antwortet.",
						check.Labels[name], config.FormatDuration(timeout)),
					Impact: "Solange das so ist, bemerkt nasmelder neue Probleme in diesem Bereich nicht; es gelten die letzten Ergebnisse.",
					Action: "Auf der NAS „sudo nasmelder check“ ausführen und schauen, wo es hängt. Hängt ein Laufwerk, dessen SMART-Werte in der Weboberfläche ansehen."},
			}
		}
		all = append(all, rs...)
		ran[name] = true
	}
	return all, ran
}

func runOne(ctx context.Context, c check.Check, env *check.Env) (rs []model.Result) {
	defer func() {
		if p := recover(); p != nil {
			name := c.Name()
			rs = []model.Result{
				{Check: name, Key: "*", Keep: true},
				{Check: name, Key: name + ".panic", Level: model.Warn,
					Title:  fmt.Sprintf("Prüfung „%s“ abgestürzt", check.Labels[name]),
					Text:   fmt.Sprintf("Die Prüfung ist mit einem Programmfehler im nasmelder abgebrochen: %v", p),
					Impact: "Diese Prüfung läuft nicht, Probleme in diesem Bereich bleiben unbemerkt.",
					Action: "Das ist ein Fehler im nasmelder, nicht an der NAS: die Ausgabe von „sudo nasmelder check“ und „journalctl -u nasmelder“ sichern und melden."},
			}
		}
	}()
	return c.Run(ctx, env)
}

// active returns the names of all enabled checks.
func (e *Engine) active() map[string]bool {
	m := map[string]bool{}
	for _, c := range e.Checks {
		m[c.Name()] = true
	}
	return m
}

// Cycle performs one complete run.
func (e *Engine) Cycle(ctx context.Context) error {
	now := e.Sys.Now()
	env := &check.Env{Sys: e.Sys, Now: now, Memory: e.State.Memory, Debug: e.Debug, Act: true}
	results, ran := RunChecks(ctx, e.Checks, env, e.Cfg.CheckTimeout.D())
	if ctx.Err() != nil {
		return ctx.Err()
	}
	e.State.Memory = env.Memory
	e.State.Update(results, ran, e.active(), now, e.Cfg.Notify.MinLevel, !e.configured)
	e.configured = true

	host := e.Cfg.HostName()
	policy := state.PolicyFrom(e.Cfg.Notify)
	evs := e.State.Pending(now, policy)
	var loud, silent []state.Event
	for _, ev := range evs {
		if ev.Silent() {
			silent = append(silent, ev)
		} else {
			loud = append(loud, ev)
		}
	}
	e.State.MarkNotified(silent, now) // an open problem got milder: no message
	if len(loud) > 0 {
		for _, ev := range loud {
			e.Log.Printf("notification %s: %s %s - %s", ev.Kind.String(), ev.Entry.Level, ev.Entry.Key, ev.Entry.Title)
		}
		if len(e.Channels) == 0 {
			e.State.MarkNotified(loud, now) // nothing configured: the journal is the channel
		} else {
			inMsg := map[string]bool{}
			for _, ev := range loud {
				inMsg[ev.Entry.Key] = true
			}
			open := e.State.OpenKnown(policy, inMsg)
			msg := notify.Compose(loud, open)
			sent, err := notify.SendAll(ctx, e.Channels, host, msg)
			if err != nil {
				e.lastError = err.Error()
				e.Log.Printf("sending failed: %v", err)
			} else {
				e.lastError = ""
			}
			if sent > 0 {
				e.lastSent = now
				e.State.MarkNotified(loud, now)
				e.State.Touch(open, now)
			}
		}
	}
	e.dailyReport(ctx, host, now)

	var errs []error
	if err := e.WriteStatus(host, now); err != nil {
		errs = append(errs, fmt.Errorf("Statusdatei: %w", err))
	}
	if err := e.State.Save(e.Cfg.StateFile); err != nil {
		errs = append(errs, fmt.Errorf("Zustandsdatei: %w", err))
	}
	return errors.Join(errs...)
}

// dailyReport sends the daily report by mail once per day, within three
// hours after the configured time (no late report after a restart at night).
func (e *Engine) dailyReport(ctx context.Context, host string, now time.Time) {
	dr := e.Cfg.Notify.DailyReport
	if !dr.Set || !e.Cfg.Mail.Enabled {
		return
	}
	local := now.Local()
	today := local.Format("2006-01-02")
	at := time.Date(local.Year(), local.Month(), local.Day(), dr.Minute/60, dr.Minute%60, 0, 0, local.Location())
	if e.State.LastReport == today || local.Before(at) || local.Sub(at) > 3*time.Hour {
		return
	}
	msg := notify.ComposeReport(e.State.Visible(check.Order), check.Labels, now)
	if _, err := notify.SendAll(ctx, e.Channels, host, msg); err != nil {
		e.lastError = err.Error()
		e.Log.Printf("daily report not sent: %v", err)
		return
	}
	e.State.LastReport = today
	e.Log.Printf("daily report sent")
}

// StatusEntry is one item in state.json.
type StatusEntry struct {
	Key        string      `json:"key"`
	Check      string      `json:"check"`
	CheckLabel string      `json:"check_label"`
	Level      model.Level `json:"level"`
	Title      string      `json:"title"`
	Text       string      `json:"text,omitempty"`
	Impact     string      `json:"impact,omitempty"`
	Action     string      `json:"action,omitempty"`
	Log        string      `json:"log,omitempty"`
	Since      time.Time   `json:"since"`
	LastCheck  time.Time   `json:"last_check"`
	Notified   model.Level `json:"notified"`
}

// Status is the content of state.json (format version 1).
type Status struct {
	Version   int            `json:"version"`
	Host      string         `json:"host"`
	Program   string         `json:"program"`
	Generated time.Time      `json:"generated"`
	Interval  int            `json:"interval_seconds"`
	NextCheck time.Time      `json:"next_check"`
	Level     model.Level    `json:"level"`
	Counts    map[string]int `json:"counts"`
	Notify    StatusNotify   `json:"notify"`
	Checks    []StatusEntry  `json:"checks"`
}

// StatusNotify describes the notification channels.
type StatusNotify struct {
	Channels   []string  `json:"channels"`
	MinLevel   string    `json:"min_level"`
	QuietHours string    `json:"quiet_hours,omitempty"`
	LastSent   time.Time `json:"last_sent,omitzero"`
	LastError  string    `json:"last_error,omitempty"`
}

// BuildStatus assembles the status document.
func BuildStatus(cfg config.Config, st *state.State, host, version string, now time.Time, lastSent time.Time, lastErr string) Status {
	s := Status{
		Version:   1,
		Host:      host,
		Program:   "nasmelder " + version,
		Generated: now,
		Interval:  int(cfg.Interval.D().Seconds()),
		NextCheck: now.Add(cfg.Interval.D()),
		Counts:    map[string]int{"ok": 0, "info": 0, "warn": 0, "critical": 0},
		Notify: StatusNotify{
			Channels:   []string{},
			MinLevel:   cfg.Notify.MinLevel.String(),
			QuietHours: cfg.Notify.QuietHours.String(),
			LastSent:   lastSent,
			LastError:  lastErr,
		},
		Checks: []StatusEntry{},
	}
	for _, c := range notify.Channels(cfg) {
		s.Notify.Channels = append(s.Notify.Channels, c.Name())
	}
	for _, e := range st.Visible(check.Order) {
		s.Counts[e.Level.String()]++
		if e.Level > s.Level {
			s.Level = e.Level
		}
		s.Checks = append(s.Checks, StatusEntry{
			Key: e.Key, Check: e.Check, CheckLabel: check.Labels[e.Check], Level: e.Level,
			Title: e.Title, Text: e.Text, Impact: e.Impact, Action: e.Action, Log: e.Log,
			Since: e.Since, LastCheck: e.LastCheck, Notified: e.Notified,
		})
	}
	return s
}

// WriteStatus writes the status file atomically (mode 644, readable by nasportal).
func (e *Engine) WriteStatus(host string, now time.Time) error {
	s := BuildStatus(e.Cfg, e.State, host, e.Version, now, e.lastSent, e.lastError)
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(e.Cfg.StatusFile), 0o755); err != nil {
		return err
	}
	if err := state.WriteFileAtomic(e.Cfg.StatusFile, append(data, '\n'), 0o644); err != nil {
		return err
	}
	linkLegacyStatus(e.Cfg.StatusFile)
	return nil
}

// linkLegacyStatus keeps the other of the two names as a
// symlink next to the status file, so readers of either name (nasportal) find it.
func linkLegacyStatus(path string) {
	dir, base := filepath.Split(path)
	var other string
	switch base {
	case "state.json":
		other = "zustand.json"
	case "zustand.json":
		other = "state.json"
	default:
		return
	}
	link := filepath.Join(dir, other)
	if fi, err := os.Lstat(link); err == nil {
		if fi.Mode()&os.ModeSymlink == 0 {
			return // a real file of an older version: leave it
		}
		if t, err := os.Readlink(link); err == nil && t == base {
			return
		}
		_ = os.Remove(link)
	}
	_ = os.Symlink(base, link)
}

// Loop runs cycles every interval until ctx is cancelled. reload delivers a
// new configuration (SIGHUP).
func (e *Engine) Loop(ctx context.Context, reload <-chan config.Config) {
	for {
		start := time.Now()
		if err := e.Cycle(ctx); err != nil && ctx.Err() == nil {
			e.Log.Printf("check cycle failed: %v", err)
		}
		debug.FreeOSMemory() // return memory between runs (target < 15 MB)
		if ctx.Err() != nil {
			return
		}
		wait := e.Cfg.Interval.D() - time.Since(start)
		if wait < time.Second {
			wait = time.Second
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case cfg := <-reload:
			t.Stop()
			e.Cfg = cfg
			e.Channels = notify.Channels(cfg)
			e.Checks = check.FromConfig(cfg.Checks)
			e.configured = false
			e.Log.Printf("configuration reloaded")
		}
	}
}

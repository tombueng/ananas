// Package powerschedules manages scheduled reboots and power-offs as persistent
// systemd timers (/etc/systemd/system/nasportal-power-<id>.timer and
// .service). Only the two actions reboot and poweroff exist; the calendar
// expression is checked with systemd-analyze before anything is written.
package powerschedules

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/model"
	"nasportal/internal/services"
	"nasportal/internal/sysexec"
)

const (
	Prefix       = "nasportal-power-"
	OldPrefix    = "nasportal-energie-" // legacy unit prefix, still recognised
	MaxSchedules = 20
)

var (
	calendarRe = regexp.MustCompile(`^[A-Za-z0-9 *:,./~-]{1,100}$`)
	idRe       = regexp.MustCompile(`^[a-f0-9]{6}$`)
	actions    = map[string]string{"reboot": "Neustart", "poweroff": "Ausschalten", "sleep": "Schlafen"}
	wakeRe     = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	sleepModes = map[string]bool{"suspend": true, "poweroff": true}
)

// Manager writes and lists the timers. Dir is /etc/systemd/system.
type Manager struct {
	Dir  string
	Run  sysexec.Cmd
	Show func(ctx context.Context, unit string) model.TimerInfo
	// Root for /sys and /run checks ("/").
	Root string
}

func (m *Manager) show(ctx context.Context, unit string) model.TimerInfo {
	if m.Show != nil {
		return m.Show(ctx, unit)
	}
	return services.ShowTimer(ctx, unit)
}

// CheckCalendar validates an OnCalendar expression and returns the next times.
func (m *Manager) CheckCalendar(ctx context.Context, cal string) (model.EnergyCheck, error) {
	cal = strings.TrimSpace(cal)
	if !calendarRe.MatchString(cal) || strings.HasPrefix(cal, "-") {
		return model.EnergyCheck{}, model.Errorf(model.KindInvalid, "calendar: 1–100 characters A–Z a–z 0–9 space * : , . / ~ -")
	}
	out, err := m.Run(ctx, "", "systemd-analyze", "calendar", "--iterations=3", "--", cal)
	if err != nil {
		return model.EnergyCheck{}, model.Errorf(model.KindInvalid, "calendar %q is not valid: %s", cal, strings.TrimSpace(out))
	}
	return ParseAnalyze(cal, out), nil
}

// ParseAnalyze reads `systemd-analyze calendar --iterations=N` (LC_ALL=C).
func ParseAnalyze(cal, out string) model.EnergyCheck {
	c := model.EnergyCheck{Calendar: cal, Next: []int64{}}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if !ok {
			continue
		}
		switch k {
		case "Normalized form":
			c.Normalized = strings.TrimSpace(v)
		case "(in UTC)":
			if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", strings.TrimSpace(v)); err == nil {
				c.Next = append(c.Next, t.Unix())
			}
		}
	}
	return c
}

// prefixFor returns the unit prefix of a schedule: the old one if its timer
// file has the old name, else the current one.
func (m *Manager) prefixFor(id string) string {
	if _, err := os.Stat(filepath.Join(m.Dir, OldPrefix+id+".timer")); err == nil {
		return OldPrefix
	}
	return Prefix
}

func (m *Manager) paths(id string) (timer, service string) {
	p := m.prefixFor(id)
	return filepath.Join(m.Dir, p+id+".timer"), filepath.Join(m.Dir, p+id+".service")
}

// timerFiles lists the timer files of all schedules (both prefixes).
func (m *Manager) timerFiles() []string {
	a, _ := filepath.Glob(filepath.Join(m.Dir, Prefix+"*.timer"))
	b, _ := filepath.Glob(filepath.Join(m.Dir, OldPrefix+"*.timer"))
	return append(a, b...)
}

// UnitTexts returns the contents of the service and timer unit.
func UnitTexts(id, action, cal, label string) (service, timer string) {
	desc := "nasportal power: " + action
	if label != "" {
		desc += " – " + strings.ReplaceAll(label, "%", "%%")
	}
	service = fmt.Sprintf("# Created by nasportal (power schedule %s). Change it in the portal.\n"+
		"[Unit]\nDescription=%s\n\n[Service]\nType=oneshot\nExecStart=/usr/bin/systemctl %s\n", id, desc, action)
	timer = fmt.Sprintf("# Created by nasportal (power schedule %s). Change it in the portal.\n"+
		"[Unit]\nDescription=%s\n\n[Timer]\nOnCalendar=%s\nAccuracySec=1min\nPersistent=false\n\n"+
		"[Install]\nWantedBy=timers.target\n", id, desc, cal)
	return service, timer
}

// SleepExec is the program a sleep schedule starts (checks, wake-up alarm, then
// suspend or power-off): `nasportal power sleep` (docs/admin/power.md).
const SleepExec = "/usr/bin/nasportal power sleep --scheduled"

// sleepUnitTexts: like UnitTexts, for the action "sleep". The service has no
// start timeout: a suspend returns only after the device woke up again, and
// the command waits for the checks (up to [power.sleep] defer_minutes).
func sleepUnitTexts(id, mode, wake, cal, label string) (service, timer string) {
	desc := "nasportal power: sleep"
	if label != "" {
		desc += " – " + strings.ReplaceAll(label, "%", "%%")
	}
	service = fmt.Sprintf("# Created by nasportal (power schedule %s). Change it in the portal.\n"+
		"[Unit]\nDescription=%s\n\n[Service]\nType=oneshot\nTimeoutStartSec=infinity\nExecStart=%s --mode %s --wake %s\n", id, desc, SleepExec, mode, wake)
	_, timer = UnitTexts(id, "sleep", cal, label)
	return service, timer
}

// parseSleep reads mode and wake time from the ExecStart line of a sleep service.
func parseSleep(service string) (mode, wake string) {
	for _, l := range strings.Split(service, "\n") {
		v, ok := strings.CutPrefix(l, "ExecStart="+SleepExec+" ")
		if !ok {
			continue
		}
		f := strings.Fields(v)
		for i := 0; i+1 < len(f); i++ {
			switch f[i] {
			case "--mode":
				mode = f[i+1]
			case "--wake":
				wake = f[i+1]
			}
		}
	}
	return
}

// parseUnits reads action, calendar and label back from the unit files.
func parseUnits(service, timer string) (action, cal, label string) {
	for _, l := range strings.Split(service, "\n") {
		if v, ok := strings.CutPrefix(l, "ExecStart=/usr/bin/systemctl "); ok {
			action = strings.TrimSpace(v)
		}
		if strings.HasPrefix(l, "ExecStart="+SleepExec+" ") {
			action = "sleep"
		}
		v, ok := strings.CutPrefix(l, "Description=nasportal power: ")
		if !ok {
			v, ok = strings.CutPrefix(l, "Description=nasportal Energie: ")
		}
		if ok {
			if _, rest, ok := strings.Cut(v, " – "); ok {
				label = strings.ReplaceAll(rest, "%%", "%")
			}
		}
	}
	for _, l := range strings.Split(timer, "\n") {
		if v, ok := strings.CutPrefix(l, "OnCalendar="); ok {
			cal = strings.TrimSpace(v)
		}
	}
	return
}

// List returns all schedules and the next planned action.
func (m *Manager) List(ctx context.Context) (model.Energy, error) {
	e := model.Energy{Schedules: []model.EnergySchedule{}, Max: MaxSchedules, Wake: m.wake()}
	files := m.timerFiles()
	sort.Strings(files)
	for _, tf := range files {
		id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(filepath.Base(tf), Prefix), OldPrefix), ".timer")
		if !idRe.MatchString(id) {
			continue
		}
		_, sf := m.paths(id)
		tb, err1 := os.ReadFile(tf)
		sb, err2 := os.ReadFile(sf)
		if err1 != nil || err2 != nil {
			continue
		}
		action, cal, label := parseUnits(string(sb), string(tb))
		if _, ok := actions[action]; !ok {
			continue
		}
		unit := m.prefixFor(id) + id + ".timer"
		ti := m.show(ctx, unit)
		s := model.EnergySchedule{ID: id, Action: action, Calendar: cal, Label: label, Timer: unit,
			Active: ti.Active, Next: ti.Next, Last: ti.Last}
		if action == "sleep" {
			s.Mode, s.Wake = parseSleep(string(sb))
		}
		e.Schedules = append(e.Schedules, s)
		if s.Next > 0 && (e.Next == nil || s.Next < e.Next.Time) {
			e.Next = &model.EnergyNext{ID: id, Action: action, Time: s.Next, Source: "schedule", Label: label}
		}
	}
	if sd := m.scheduledShutdown(); sd != nil && (e.Next == nil || sd.Time < e.Next.Time) {
		e.Next = sd
	}
	return e, nil
}

// scheduledShutdown reads /run/systemd/shutdown/scheduled (shutdown -r 04:00).
func (m *Manager) scheduledShutdown() *model.EnergyNext {
	b, err := os.ReadFile(filepath.Join(m.root(), "run/systemd/shutdown/scheduled"))
	if err != nil {
		return nil
	}
	var usec int64
	mode := ""
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "USEC="); ok {
			fmt.Sscan(v, &usec)
		}
		if v, ok := strings.CutPrefix(l, "MODE="); ok {
			mode = v
		}
	}
	if usec == 0 {
		return nil
	}
	action := "poweroff"
	if mode == "reboot" {
		action = "reboot"
	}
	return &model.EnergyNext{Action: action, Time: usec / 1e6, Source: "shutdown"}
}

func (m *Manager) root() string {
	if m.Root == "" {
		return "/"
	}
	return m.Root
}

func (m *Manager) wake() model.EnergyWake {
	w := model.EnergyWake{Reason: "Einschalten per RTC-Wecker folgt später (der RTC-Treiber für die DS218+ fehlt noch)",
		ReasonEN: "Wake-up by RTC alarm comes later (the DS218+ RTC driver is still missing)"}
	if _, err := os.Stat(filepath.Join(m.root(), "sys/class/rtc/rtc0/wakealarm")); err == nil {
		// the RTC can wake the device: the Energy page uses it for sleep schedules (docs/admin/power.md)
		w.RTCPresent, w.Available = true, true
		w.Reason, w.ReasonEN = "", ""
	}
	return w
}

func newID() string {
	b := make([]byte, 3)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Create writes and starts a new schedule.
func (m *Manager) Create(ctx context.Context, action, cal, label string) (model.EnergySchedule, error) {
	if action != "reboot" && action != "poweroff" {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "action must be reboot or poweroff")
	}
	return m.create(ctx, action, cal, label, "", "")
}

// CreateSleep writes a schedule that puts the device to sleep (mode suspend or
// poweroff) and wakes it at wake (HH:MM) by the RTC alarm. The command that the
// unit starts does all the checks again when it runs.
func (m *Manager) CreateSleep(ctx context.Context, mode, cal, wake, label string) (model.EnergySchedule, error) {
	if !sleepModes[mode] {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "mode must be suspend or poweroff")
	}
	if !wakeRe.MatchString(wake) {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "wake must look like 06:30")
	}
	return m.create(ctx, "sleep", cal, label, mode, wake)
}

func (m *Manager) create(ctx context.Context, action, cal, label, mode, wake string) (model.EnergySchedule, error) {
	label = strings.TrimSpace(label)
	if len(label) > 60 || strings.ContainsAny(label, "\n\r\t\\") || strings.ContainsFunc(label, func(r rune) bool { return r < 0x20 }) {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "label: one line, at most 60 characters")
	}
	chk, err := m.CheckCalendar(ctx, cal)
	if err != nil {
		return model.EnergySchedule{}, err
	}
	if len(chk.Next) == 0 {
		return model.EnergySchedule{}, model.Errorf(model.KindInvalid, "calendar %q never elapses again", cal)
	}
	existing := m.timerFiles()
	if len(existing) >= MaxSchedules {
		return model.EnergySchedule{}, model.Errorf(model.KindConflict, "at most %d schedules", MaxSchedules)
	}
	id := newID()
	tf, sf := m.paths(id)
	if _, err := os.Stat(tf); err == nil {
		return model.EnergySchedule{}, model.Errorf(model.KindBusy, "try again")
	}
	var service, timer string
	if action == "sleep" {
		service, timer = sleepUnitTexts(id, mode, wake, strings.TrimSpace(cal), label)
	} else {
		service, timer = UnitTexts(id, action, strings.TrimSpace(cal), label)
	}
	cleanup := func() {
		os.Remove(tf)
		os.Remove(sf)
		m.Run(ctx, "", "systemctl", "daemon-reload")
	}
	if err := os.WriteFile(sf, []byte(service), 0o644); err != nil {
		return model.EnergySchedule{}, err
	}
	if err := os.WriteFile(tf, []byte(timer), 0o644); err != nil {
		cleanup()
		return model.EnergySchedule{}, err
	}
	unit := Prefix + id + ".timer" // new schedules always get the current prefix
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", unit}} {
		if out, err := m.Run(ctx, "", "systemctl", args...); err != nil {
			cleanup()
			return model.EnergySchedule{}, fmt.Errorf("systemctl %s: %s", args[0], out)
		}
	}
	ti := m.show(ctx, unit)
	return model.EnergySchedule{ID: id, Action: action, Calendar: strings.TrimSpace(cal), Label: label, Timer: unit,
		Active: ti.Active, Next: ti.Next, Last: ti.Last, Mode: mode, Wake: wake}, nil
}

// Delete stops and removes a schedule.
func (m *Manager) Delete(ctx context.Context, id string) error {
	if !idRe.MatchString(id) {
		return model.Errorf(model.KindInvalid, "invalid schedule id")
	}
	tf, sf := m.paths(id)
	if _, err := os.Stat(tf); errors.Is(err, os.ErrNotExist) {
		return model.Errorf(model.KindNotFound, "schedule %s not found", id)
	}
	unit := m.prefixFor(id) + id + ".timer"
	m.Run(ctx, "", "systemctl", "disable", "--now", unit) // may fail if already stopped
	if err := os.Remove(tf); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(sf); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err := m.Run(ctx, "", "systemctl", "daemon-reload")
	return err
}

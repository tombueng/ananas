// Package model holds the types shared by checks, state, notifications and
// the status file.
package model

import (
	"fmt"
	"strings"
)

// Level is the severity of a check result.
type Level int

const (
	OK Level = iota
	Info
	Warn
	Critical
)

var levelNames = [...]string{"ok", "info", "warn", "critical"}

// String returns the machine name (ok, info, warn, critical).
func (l Level) String() string {
	if l < OK || l > Critical {
		return fmt.Sprintf("level(%d)", int(l))
	}
	return levelNames[l]
}

// German returns the label used in messages.
func (l Level) German() string {
	switch l {
	case OK:
		return "OK"
	case Info:
		return "Info"
	case Warn:
		return "Warnung"
	case Critical:
		return "KRITISCH"
	}
	return l.String()
}

// ParseLevel accepts ok, info, warn/warning, critical/crit (case-insensitive).
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "ok":
		return OK, nil
	case "info":
		return Info, nil
	case "warn", "warning", "warnung":
		return Warn, nil
	case "critical", "crit", "kritisch":
		return Critical, nil
	}
	return OK, fmt.Errorf("unknown level %q (allowed: ok, info, warn, critical)", s)
}

func (l Level) MarshalText() ([]byte, error) { return []byte(l.String()), nil }

func (l *Level) UnmarshalText(b []byte) error {
	v, err := ParseLevel(string(b))
	if err != nil {
		return err
	}
	*l = v
	return nil
}

// Result is the outcome of one check item, e.g. one drive or one mount point.
type Result struct {
	// Key identifies the item across runs, e.g. "smart.sda" or
	// "filesystem./volume1". State changes are tracked per key.
	Key string `json:"key"`
	// Check is the name of the check that produced the result ("smart").
	Check string `json:"check"`
	Level Level  `json:"level"`
	// Title is a one-line summary ("SSD sda: 2 defekte Sektoren").
	Title string `json:"title"`
	// Text explains what is going on, in plain words.
	Text string `json:"text,omitempty"`
	// Impact says why it matters: what can happen if nothing is done
	// (empty for OK).
	Impact string `json:"impact,omitempty"`
	// Action says what the user has to do (empty for OK). Warnings and
	// critical problems always need an action; anything that sorts itself
	// out is Info, not Warn.
	Action string `json:"action,omitempty"`
	// Log is an excerpt of the relevant log (newest lines last) that the
	// check fetched itself, so nobody has to look it up by hand.
	Log string `json:"log,omitempty"`
	// Keep marks a result without a fresh measurement (e.g. a sleeping
	// disk that must not be woken up): the previous state is kept.
	Keep bool `json:"-"`
}

// Worst returns the highest level of the results (OK for none).
func Worst(rs []Result) Level {
	w := OK
	for _, r := range rs {
		if r.Level > w {
			w = r.Level
		}
	}
	return w
}

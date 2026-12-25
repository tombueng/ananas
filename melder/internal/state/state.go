// Package state remembers the level of every check item between runs and
// decides which changes have to be reported: new, worse, resolved, plus
// reminders for open problems. A problem is only reported once it has lasted
// a while (warn_delay, critical_delay), so short hiccups never cause a mail.
// Quiet hours hold back everything but new critical problems.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Version of the state file format.
const Version = 1

// Entry is the remembered state of one key.
type Entry struct {
	Key    string      `json:"key"`
	Check  string      `json:"check"`
	Level  model.Level `json:"level"`
	Title  string      `json:"title"`
	Text   string      `json:"text,omitempty"`
	Impact string      `json:"impact,omitempty"`
	Action string      `json:"action,omitempty"`
	Log    string      `json:"log,omitempty"`
	// Since is when the current level began.
	Since time.Time `json:"since"`
	// ProblemSince is when the item last became a problem (level at or above
	// the notification threshold without interruption); zero while it is fine.
	ProblemSince time.Time `json:"problem_since,omitzero"`
	LastCheck    time.Time `json:"last_check"`
	// Notified is the level the user last heard about (OK = nothing open).
	Notified      model.Level `json:"notified"`
	NotifiedAt    time.Time   `json:"notified_at,omitzero"`
	NotifiedTitle string      `json:"notified_title,omitempty"`
	// Gone marks a problem the user heard about whose item is no longer
	// reported (e.g. a container that runs again: the check only reports
	// problems). It stays until its "resolved" message has been sent.
	Gone bool `json:"gone,omitempty"`
}

// State is the content of state.json.
type State struct {
	Version int               `json:"version"`
	Entries map[string]*Entry `json:"entries"`
	// Memory holds small per-check caches (e.g. the apt result).
	Memory map[string]json.RawMessage `json:"memory,omitempty"`
	// LastReport is the date (YYYY-MM-DD) of the last daily report.
	LastReport string    `json:"last_report,omitempty"`
	LastCycle  time.Time `json:"last_cycle,omitzero"`
}

// New returns an empty state.
func New() *State {
	return &State{Version: Version, Entries: map[string]*Entry{}, Memory: map[string]json.RawMessage{}}
}

// Load reads the state file. A missing file yields an empty state.
func Load(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	s := New()
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", path, err)
	}
	if s.Version != Version {
		return nil, fmt.Errorf("%s hat Version %d, erwartet %d", path, s.Version, Version)
	}
	if s.Entries == nil {
		s.Entries = map[string]*Entry{}
	}
	if s.Memory == nil {
		s.Memory = map[string]json.RawMessage{}
	}
	for k, e := range s.Entries {
		if e == nil {
			delete(s.Entries, k)
		}
	}
	return s, nil
}

// WriteFileAtomic writes data to a temporary file in the same directory and
// renames it, so readers never see a half-written file.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Save writes the state file atomically (mode 600).
func (s *State) Save(path string) error {
	s.Version = Version
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(data, '\n'), 0o600)
}

// Update merges the results of one cycle.
//   - ran: checks that ran in this cycle; their keys missing from results
//     are marked gone (reported as resolved if the user heard about them).
//   - active: enabled checks; entries of other checks are dropped silently.
//   - minLevel: notification threshold; it starts the ProblemSince clock.
//   - dropMissing: drop missing keys without a message. Set for the first
//     run after a start or reload, when keys may have changed with the
//     configuration (a renamed mount point is no news for the user).
func (s *State) Update(results []model.Result, ran, active map[string]bool, now time.Time, minLevel model.Level, dropMissing bool) {
	seen := map[string]bool{}
	for _, r := range results {
		if r.Keep {
			if prefix, ok := strings.CutSuffix(r.Key, "*"); ok {
				for k, e := range s.Entries {
					if e.Check == r.Check && strings.HasPrefix(k, prefix) {
						seen[k] = true
					}
				}
				continue
			}
			if e := s.Entries[r.Key]; e != nil && !e.Gone {
				seen[r.Key] = true
				continue
			}
			// No previous state: store the result as it is.
		}
		seen[r.Key] = true
		e := s.Entries[r.Key]
		if e == nil {
			e = &Entry{Key: r.Key, Since: now, Level: r.Level, Notified: model.OK}
			s.Entries[r.Key] = e
		} else if e.Gone {
			e.Gone = false
			e.Since = now
		}
		if e.Level != r.Level {
			e.Since = now
		}
		switch {
		case r.Level < minLevel:
			e.ProblemSince = time.Time{}
		case e.ProblemSince.IsZero() && e.Level >= minLevel && !e.Since.IsZero() && e.Since.Before(now):
			e.ProblemSince = e.Since // state file of an older version
		case e.ProblemSince.IsZero():
			e.ProblemSince = now
		}
		e.Check, e.Level, e.Title, e.Text, e.Impact, e.Action, e.Log = r.Check, r.Level, r.Title, r.Text, r.Impact, r.Action, r.Log
		e.LastCheck = now
	}
	for k, e := range s.Entries {
		switch {
		case !active[e.Check]:
			delete(s.Entries, k)
		case !ran[e.Check] || seen[k]:
		case dropMissing || e.Notified < minLevel:
			delete(s.Entries, k)
		case !e.Gone:
			e.Gone = true
			e.Level = model.OK
			e.Since = now
			e.LastCheck = now
			e.ProblemSince = time.Time{}
		}
	}
	s.LastCycle = now
}

// Kind is the type of a notification event.
type Kind int

const (
	KindNew Kind = iota
	KindWorse
	KindBetter // recorded, but not sent: an open problem that got milder is no news
	KindResolved
	KindReminder
)

// String is the English name (log lines).
func (k Kind) String() string {
	return [...]string{"new", "worse", "better", "resolved", "reminder"}[k]
}

// German returns the label used in messages (user-visible text).
func (k Kind) German() string {
	return [...]string{"Neu", "Verschlimmert", "Gebessert", "Behoben", "Erinnerung"}[k]
}

// Event is a change the user should hear about.
type Event struct {
	Kind  Kind
	Entry Entry       // copy at the time of the event
	From  model.Level // level the user knew before
}

// Silent reports whether the event is only recorded, not sent.
func (ev Event) Silent() bool { return ev.Kind == KindBetter }

// Policy controls notifications.
type Policy struct {
	MinLevel     model.Level
	Remind       time.Duration
	ResolveDelay time.Duration
	// WarnDelay: a problem is reported once it has lasted this long.
	WarnDelay time.Duration
	// CriticalDelay: a critical problem is reported once it has been
	// critical this long (usually confirmed by the next check).
	CriticalDelay time.Duration
	Quiet         config.ClockRange
}

// PolicyFrom builds the policy from the configuration.
func PolicyFrom(n config.Notify) Policy {
	return Policy{MinLevel: n.MinLevel, Remind: n.Remind.D(), ResolveDelay: n.ResolveDelay.D(),
		WarnDelay: n.WarnDelay.D(), CriticalDelay: n.CriticalDelay.D(), Quiet: n.QuietHours}
}

// confirmed reports whether an open problem has lasted long enough to be
// reported.
func (p Policy) confirmed(e *Entry, now time.Time) bool {
	if e.Level == model.Critical && now.Sub(e.Since) >= p.CriticalDelay {
		return true
	}
	return !e.ProblemSince.IsZero() && now.Sub(e.ProblemSince) >= p.WarnDelay
}

// Pending returns the events that are due now, most severe first. During
// quiet hours only new or worse critical problems pass; everything else
// waits (and is sent when the quiet hours end, if still relevant).
func (s *State) Pending(now time.Time, p Policy) []Event {
	quiet := p.Quiet.Contains(now.Local())
	var evs []Event
	for _, e := range s.Entries {
		cur := e.Level
		open := cur >= p.MinLevel
		known := e.Notified >= p.MinLevel
		stable := now.Sub(e.Since) >= p.ResolveDelay
		var k Kind
		switch {
		case open && !known:
			if !p.confirmed(e, now) {
				continue
			}
			k = KindNew
		case open && cur > e.Notified:
			if !p.confirmed(e, now) {
				continue
			}
			k = KindWorse
		case open && cur < e.Notified && stable:
			k = KindBetter
		case !open && known && stable:
			k = KindResolved
		case open && cur == e.Notified && p.Remind > 0 && now.Sub(e.NotifiedAt) >= p.Remind:
			k = KindReminder
		default:
			continue
		}
		if quiet && !(cur == model.Critical && (k == KindNew || k == KindWorse)) {
			continue
		}
		evs = append(evs, Event{Kind: k, Entry: *e, From: e.Notified})
	}
	sort.Slice(evs, func(i, j int) bool {
		a, b := evs[i], evs[j]
		if a.Entry.Level != b.Entry.Level {
			return a.Entry.Level > b.Entry.Level
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Entry.Key < b.Entry.Key
	})
	return evs
}

// MarkNotified records that the events have been delivered (or, for silent
// events, taken note of).
func (s *State) MarkNotified(evs []Event, now time.Time) {
	for _, ev := range evs {
		e := s.Entries[ev.Entry.Key]
		if e == nil {
			continue
		}
		if e.Gone {
			delete(s.Entries, e.Key)
			continue
		}
		e.Notified = e.Level
		e.NotifiedAt = now
		e.NotifiedTitle = e.Title
		if ev.Kind == KindResolved {
			e.Notified = model.OK
			e.NotifiedTitle = ""
		}
	}
}

// OpenKnown returns the open problems the user already heard about, except
// the given keys, most severe first. They are listed as "still open" in
// every message, so one mail shows the complete picture.
func (s *State) OpenKnown(p Policy, except map[string]bool) []Entry {
	var out []Entry
	for _, e := range s.Entries {
		if !except[e.Key] && !e.Gone && e.Level >= p.MinLevel && e.Notified >= p.MinLevel {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level > out[j].Level
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// Touch resets the reminder clock of entries listed as "still open" in a
// message that was sent.
func (s *State) Touch(entries []Entry, now time.Time) {
	for _, x := range entries {
		if e := s.Entries[x.Key]; e != nil {
			e.NotifiedAt = now
		}
	}
}

// Visible returns the entries for display (without gone ones), sorted by
// check order and key.
func (s *State) Visible(order []string) []Entry {
	rank := map[string]int{}
	for i, c := range order {
		rank[c] = i + 1
	}
	var out []Entry
	for _, e := range s.Entries {
		if !e.Gone {
			out = append(out, *e)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rank[out[i].Check], rank[out[j].Check]
		if ri == 0 {
			ri = len(order) + 1
		}
		if rj == 0 {
			rj = len(order) + 1
		}
		if ri != rj {
			return ri < rj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

package webpush

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"sync"
	"time"
	"unicode/utf8"
)

// Notification is what a device shows: a title and a level, nothing else. The
// body of a Pulse message (it can name shares, hosts, paths) never leaves the
// NAS through a push service.
type Notification struct {
	Title string
	Level string // ok, info, warn, critical
	Check string // name of the Pulse check, may be empty
	Test  bool
}

// MaxTitle is the longest title in characters.
const MaxTitle = 140

type wire struct {
	V     int    `json:"v"`
	Title string `json:"t"`
	Level string `json:"l"`
	Check string `json:"c,omitempty"`
	Test  bool   `json:"x,omitempty"`
	Time  int64  `json:"n"`
}

// Payload is the JSON the service worker receives.
func (n Notification) Payload(now time.Time) []byte {
	t := n.Title
	if utf8.RuneCountInString(t) > MaxTitle {
		t = string([]rune(t)[:MaxTitle-1]) + "…"
	}
	b, _ := json.Marshal(wire{V: 1, Title: t, Level: n.Level, Check: n.Check, Test: n.Test, Time: now.Unix()})
	return b
}

var rank = map[string]int{"info": 1, "ok": 2, "warn": 2, "critical": 3}

// Wants reports whether a device with the minimum level min takes a message of
// level sev. "ok" (all clear after a warning) counts like "warn".
func Wants(min, sev string) bool {
	m, ok := rank[min]
	if !ok {
		m = rank["warn"]
	}
	s, ok := rank[sev]
	if !ok {
		s = rank["info"]
	}
	return s >= m
}

// ValidLevel: input check for min_severity.
func ValidLevel(l string) bool { return l == "info" || l == "warn" || l == "critical" }

// Result of a delivery to one device.
type Result struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Removed bool   `json:"removed,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Service sends notifications to the stored devices.
type Service struct {
	Store   *Store
	Key     func(ctx context.Context) (*ecdsa.PrivateKey, error)
	Sender  func(key *ecdsa.PrivateKey) *Sender // nil = default sender
	Subject string
	TTL     time.Duration
	Now     func() time.Time
	// Parallel is the number of simultaneous deliveries (default 4).
	Parallel int
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Notify sends n to every device for which pick returns true (nil = all) and
// which wants the level. Devices the push service reports as gone are deleted.
func (s *Service) Notify(ctx context.Context, n Notification, pick func(Device) bool) ([]Result, error) {
	key, err := s.Key(ctx)
	if err != nil {
		return nil, err
	}
	var targets []Device
	for _, d := range s.Store.List("") {
		if pick != nil && !pick(d) {
			continue
		}
		if !n.Test && !Wants(d.MinSeverity, n.Level) {
			continue
		}
		targets = append(targets, d)
	}
	snd := &Sender{Key: key, Subject: s.Subject, TTL: s.TTL, Now: s.Now}
	if s.Sender != nil {
		snd = s.Sender(key)
	}
	payload := n.Payload(s.now())
	urgency := UrgencyNormal
	switch {
	case n.Test:
		urgency = UrgencyHigh
	case n.Level == "critical":
		urgency = UrgencyHigh
	case n.Level == "info" || n.Level == "ok":
		urgency = UrgencyLow
	}
	par := s.Parallel
	if par <= 0 {
		par = 4
	}
	out := make([]Result, len(targets))
	sem := make(chan struct{}, par)
	var wg sync.WaitGroup
	for i, d := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			out[i] = s.one(ctx, snd, d, payload, urgency)
		}()
	}
	wg.Wait()
	return out, nil
}

func (s *Service) one(ctx context.Context, snd *Sender, d Device, payload []byte, urgency string) Result {
	r := Result{ID: d.ID}
	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	err := snd.Send(cctx, d.Sub(), payload, urgency)
	if err != nil && !errors.Is(err, ErrGone) && cctx.Err() == nil && isRetryable(err) {
		select {
		case <-time.After(1500 * time.Millisecond):
			err = snd.Send(cctx, d.Sub(), payload, urgency)
		case <-ctx.Done():
		}
	}
	switch {
	case err == nil:
		r.OK = true
		s.Store.Record(d.ID, "")
	case errors.Is(err, ErrGone):
		r.Removed = true
		r.Error = "gone"
		_, _ = s.Store.Delete("", d.ID)
	default:
		r.Error = err.Error()
		s.Store.Record(d.ID, r.Error)
	}
	return r
}

// isRetryable: network errors and 5xx/429 of the push service.
func isRetryable(err error) bool {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == 429 || se.Code >= 500
	}
	var ne *NetError
	return errors.As(err, &ne)
}

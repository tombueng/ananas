package logs

import (
	"context"
	"sort"
	"strconv"
	"time"

	"nasportal/internal/journal"
	"nasportal/internal/model"
)

const (
	overviewTTL   = 60 * time.Second
	overviewLines = 20000
	overviewItems = 40
	overviewMsg   = 300
)

// Last is the newest message of a service in the overview.
type Last struct {
	T   int64  `json:"t"`
	P   int    `json:"p"`
	Msg string `json:"msg"`
}

// OverviewItem counts the errors and warnings of one service.
type OverviewItem struct {
	Name     string `json:"name"`
	Src      string `json:"src,omitempty"` // source to open when the name is clicked
	Errors   int    `json:"errors"`
	Warnings int    `json:"warnings"`
	Last     Last   `json:"last"`
}

// Overview is "errors and warnings of the last 24 hours per service".
type Overview struct {
	Since    int64          `json:"since"`
	At       int64          `json:"at"`
	Errors   int            `json:"errors"`
	Warnings int            `json:"warnings"`
	Items    []OverviewItem `json:"items"`
	// Capped: the journal has more lines than were counted (the oldest are missing).
	Capped bool `json:"capped"`
}

// BuildOverview counts records (priority <= 4) per service: the unit, "kernel" for kernel
// messages, else the program name. allowed tells whether a unit is a readable source.
func BuildOverview(recs []journal.Record, allowed func(unit string) bool, since, now int64, capped bool) Overview {
	type acc struct {
		item OverviewItem
	}
	by := map[string]*acc{}
	ov := Overview{Since: since, At: now, Capped: capped, Items: []OverviewItem{}}
	for _, r := range recs {
		if r.Priority > 4 || r.T < since {
			continue
		}
		name, src := r.Unit, ""
		switch {
		case r.Transport == "kernel":
			name, src = "kernel", KindKernel
		case name == "":
			name = r.Identity
			if name == "" {
				name = "other"
			}
		case allowed != nil && allowed(name):
			src = KindUnit + ":" + name
		}
		a := by[name]
		if a == nil {
			a = &acc{item: OverviewItem{Name: name, Src: src}}
			by[name] = a
		}
		if r.Priority <= 3 {
			a.item.Errors++
			ov.Errors++
		} else {
			a.item.Warnings++
			ov.Warnings++
		}
		if r.T >= a.item.Last.T {
			msg := Mask(r.Msg)
			if len(msg) > overviewMsg {
				msg = msg[:overviewMsg] + " …"
			}
			a.item.Last = Last{T: r.T, P: r.Priority, Msg: msg}
		}
	}
	for _, a := range by {
		ov.Items = append(ov.Items, a.item)
	}
	sort.Slice(ov.Items, func(i, j int) bool {
		a, b := ov.Items[i], ov.Items[j]
		if a.Errors != b.Errors {
			return a.Errors > b.Errors
		}
		if a.Warnings != b.Warnings {
			return a.Warnings > b.Warnings
		}
		return a.Name < b.Name
	})
	if len(ov.Items) > overviewItems {
		ov.Items = ov.Items[:overviewItems]
	}
	return ov
}

// Overview counts the warnings and errors of the last 24 hours per service. The answer is
// kept for 60 seconds. Administrators only.
func (s *Service) Overview(ctx context.Context, actor model.Actor) (Overview, error) {
	sc, err := s.scope(ctx, actor)
	if err != nil {
		return Overview{}, err
	}
	if !sc.admin {
		return Overview{}, denied("the overview is for administrators")
	}
	s.ovMu.Lock()
	defer s.ovMu.Unlock()
	now := s.now()
	if s.ov != nil && now.Sub(s.ovAt) < overviewTTL && !now.Before(s.ovAt) {
		return *s.ov, nil
	}
	since := now.Add(-24 * time.Hour)
	args := []string{"--no-pager", "-q", "-o", "json", "--output-fields=" + journal.RecordFields,
		"-p", "warning", "--since=@" + strconv.FormatInt(since.Unix(), 10), "-n", strconv.Itoa(overviewLines)}
	out, err := s.journal(ctx, args)
	if err != nil {
		return Overview{}, err
	}
	recs := journal.ParseRecords(out, maxMsg)
	ov := BuildOverview(recs, s.allowedUnit, since.UnixMilli(), now.UnixMilli(), len(recs) >= overviewLines)
	s.ov, s.ovAt = &ov, now
	return ov, nil
}

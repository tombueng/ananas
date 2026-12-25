// Package notify composes messages and delivers them via ntfy and e-mail.
package notify

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"nasmelder/internal/model"
	"nasmelder/internal/state"
)

// Message is one notification (several events may be bundled).
type Message struct {
	Title string      // without host name
	Body  string      // plain text
	Level model.Level // drives ntfy priority and the mail subject (OK = good news)
	Tags  []string    // ntfy tags (emoji short codes)
	// Check is the name of the check all events come from ("" if several).
	Check string
	// Report marks the daily report (mail only).
	Report bool
	// Doc is the content for the HTML part of a mail (nil = text only).
	Doc *Doc
}

// Channel delivers messages.
type Channel interface {
	Name() string
	Send(ctx context.Context, host string, m Message) error
}

// SendAll delivers m on every channel (reports only by mail). It returns the
// number of successful deliveries and the joined errors.
func SendAll(ctx context.Context, chans []Channel, host string, m Message) (int, error) {
	ok := 0
	var errs []error
	for _, c := range chans {
		if m.Report && c.Name() != "mail" {
			continue
		}
		if err := c.Send(ctx, host, m); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name(), err))
			continue
		}
		ok++
	}
	return ok, errors.Join(errs...)
}

func stamp(t time.Time) string { return t.Local().Format("02.01.2006 15:04") }

func levelTag(l model.Level) string {
	switch l {
	case model.Critical:
		return "rotating_light"
	case model.Warn:
		return "warning"
	case model.Info:
		return "information_source"
	}
	return "white_check_mark"
}

// msgLevel is the level a message is sent with: the highest current level of
// its problems and reminders; resolved events count as OK.
func msgLevel(evs []state.Event) model.Level {
	l := model.OK
	for _, ev := range evs {
		if ev.Kind == state.KindResolved || ev.Silent() {
			continue
		}
		if ev.Entry.Level > l {
			l = ev.Entry.Level
		}
	}
	return l
}

// headline is the title of a problem with its severity ("KRITISCH: …").
// Warnings carry no prefix: the title itself names the problem.
func headline(e state.Entry) string {
	if e.Level == model.Critical {
		return "KRITISCH: " + e.Title
	}
	return e.Title
}

// more appends "(+2 weitere)" for bundled messages.
func more(title string, n int) string {
	if n <= 0 {
		return title
	}
	return fmt.Sprintf("%s (+%d weitere)", title, n)
}

// since is when the problem began (the first sign, not the last level change).
func since(e state.Entry) time.Time {
	if !e.ProblemSince.IsZero() {
		return e.ProblemSince
	}
	return e.Since
}

// block writes one problem: what is going on, why it matters, what to do.
func block(b *strings.Builder, ev state.Event) {
	e := ev.Entry
	fmt.Fprintf(b, "%s: %s\n", e.Level.German(), e.Title)
	if ev.Kind == state.KindWorse && ev.From >= model.Info {
		fmt.Fprintf(b, "(Bisher %s, jetzt %s.)\n", ev.From.German(), e.Level.German())
	}
	if e.Text != "" {
		b.WriteString("Was ist los? " + e.Text + "\n")
	}
	if e.Impact != "" {
		b.WriteString("Ist es schlimm? " + e.Impact + "\n")
	}
	if e.Action != "" {
		b.WriteString("Musst du etwas tun? " + urgency(e.Level) + " " + e.Action + "\n")
	}
	if e.Log != "" {
		b.WriteString("Aus dem Protokoll:\n")
		for _, l := range strings.Split(e.Log, "\n") {
			b.WriteString("  " + l + "\n")
		}
	}
	fmt.Fprintf(b, "Besteht seit %s.\n", stamp(since(e)))
}

// Compose bundles the events of one run into a message: first the problems
// (new or worse), then reminders, then what has been resolved, and finally
// the other open problems the user already knows about. Silent events (an
// open problem got milder) are left out.
func Compose(evs []state.Event, open []state.Entry) Message {
	var problems, reminders, resolved []state.Event
	for _, ev := range evs {
		switch {
		case ev.Silent():
		case ev.Kind == state.KindResolved:
			resolved = append(resolved, ev)
		case ev.Kind == state.KindReminder:
			reminders = append(reminders, ev)
		default:
			problems = append(problems, ev)
		}
	}
	m := Message{Level: msgLevel(evs), Check: commonCheck(evs)}
	switch {
	case len(problems) > 0:
		m.Title = more(headline(problems[0].Entry), len(problems)+len(reminders)-1)
		m.Tags = []string{levelTag(m.Level)}
	case len(reminders) > 0:
		m.Title = more("Noch offen: "+reminders[0].Entry.Title, len(reminders)-1)
		m.Tags = []string{levelTag(m.Level), "bell"}
	case len(resolved) > 0:
		m.Title = more("Erledigt: "+resolvedTitle(resolved[0]), len(resolved)-1)
		m.Tags = []string{levelTag(model.OK)}
	}

	var b strings.Builder
	sep := func() {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
	}
	if n := len(problems) + len(reminders); n > 1 {
		fmt.Fprintf(&b, "%d Punkte zu erledigen:\n", n)
		for _, ev := range append(append([]state.Event(nil), problems...), reminders...) {
			fmt.Fprintf(&b, "• %s\n", headline(ev.Entry))
		}
	}
	for _, ev := range problems {
		sep()
		block(&b, ev)
	}
	if len(reminders) > 0 {
		sep()
		if len(problems) > 0 {
			b.WriteString("Außerdem noch nicht erledigt:\n\n")
		} else {
			b.WriteString("Erinnerung, noch nicht erledigt:\n\n")
		}
		for i, ev := range reminders {
			if i > 0 {
				b.WriteString("\n")
			}
			block(&b, ev)
		}
	}
	if len(resolved) > 0 {
		sep()
		if len(problems)+len(reminders) == 0 {
			b.WriteString("Hat sich erledigt, du musst nichts mehr tun:\n")
		} else {
			b.WriteString("Erledigt:\n")
		}
		for _, ev := range resolved {
			if ev.Entry.Gone || ev.Entry.Title == resolvedTitle(ev) {
				fmt.Fprintf(&b, "✔ %s: erledigt\n", resolvedTitle(ev))
			} else {
				fmt.Fprintf(&b, "✔ %s: erledigt (jetzt: %s)\n", resolvedTitle(ev), ev.Entry.Title)
			}
		}
	}
	if len(open) > 0 {
		sep()
		b.WriteString("Weiterhin offen (schon gemeldet):\n")
		for _, e := range open {
			fmt.Fprintf(&b, "• %s (seit %s)\n", headline(e), stamp(since(e)))
		}
	}
	m.Body = strings.TrimRight(b.String(), "\n")

	// The same content for the HTML part.
	d := &Doc{Level: m.Level, Resolved: resolved, Open: open}
	var levels []model.Level
	for _, ev := range problems {
		d.Problems = append(d.Problems, Item{Entry: ev.Entry, From: ev.From, Worse: ev.Kind == state.KindWorse})
		levels = append(levels, ev.Entry.Level)
	}
	for _, ev := range reminders {
		d.Reminders = append(d.Reminders, Item{Entry: ev.Entry})
		levels = append(levels, ev.Entry.Level)
	}
	for _, e := range open {
		levels = append(levels, e.Level)
		if e.Level > d.Level {
			d.Level = e.Level
		}
	}
	d.Status = openStatus(levels)
	// The head says how much there is to do; the cards say what.
	switch n := len(problems) + len(reminders); {
	case len(problems) == 0 && n == 1:
		d.Headline = "Erinnerung: ein Punkt noch nicht erledigt"
	case len(problems) == 0 && n > 1:
		d.Headline = fmt.Sprintf("Erinnerung: %d Punkte noch nicht erledigt", n)
	case n == 1:
		d.Headline = "Ein Punkt zu erledigen"
	case n > 1:
		d.Headline = fmt.Sprintf("%d Punkte zu erledigen", n)
	case len(resolved) == 1:
		d.Headline = "Ein Punkt hat sich erledigt"
	default:
		d.Headline = fmt.Sprintf("%d Punkte haben sich erledigt", len(resolved))
	}
	if n := len(problems) + len(reminders); n > 1 {
		for _, it := range append(append([]Item(nil), d.Problems...), d.Reminders...) {
			d.Index = append(d.Index, it.Entry)
		}
	}
	if n := len(problems) + len(reminders); n == 0 && len(open) == 0 {
		d.Badge = "Erledigt"
	}
	m.Doc = d
	return m
}

// resolvedTitle is the title the user was told about.
func resolvedTitle(ev state.Event) string {
	if ev.Entry.NotifiedTitle != "" {
		return ev.Entry.NotifiedTitle
	}
	return ev.Entry.Title
}

// ComposeReport builds the daily report from all visible entries.
func ComposeReport(entries []state.Entry, labels map[string]string, now time.Time) Message {
	var crit, warn, info int
	var problems, okChecks []string
	worst := map[string]model.Level{}
	var checks []string
	for _, e := range entries {
		if _, ok := worst[e.Check]; !ok {
			checks = append(checks, e.Check)
		}
		if e.Level > worst[e.Check] {
			worst[e.Check] = e.Level
		}
	}
	for _, c := range checks {
		if worst[c] == model.OK {
			l := labels[c]
			if l == "" {
				l = c
			}
			okChecks = append(okChecks, l)
		}
	}
	var b strings.Builder
	var items []Item
	for _, e := range entries {
		switch e.Level {
		case model.Critical:
			crit++
		case model.Warn:
			warn++
		case model.Info:
			info++
		}
		if e.Level > model.OK {
			p := fmt.Sprintf("● %s – %s (seit %s)\n", e.Level.German(), e.Title, stamp(e.Since))
			if e.Text != "" {
				p += "  Was ist los? " + e.Text + "\n"
			}
			if e.Impact != "" {
				p += "  Ist es schlimm? " + e.Impact + "\n"
			}
			if e.Action != "" {
				p += "  Musst du etwas tun? " + urgency(e.Level) + " " + e.Action + "\n"
			}
			problems = append(problems, p)
			if e.Level >= model.Warn {
				items = append(items, Item{Entry: e})
			}
		}
	}
	m := Message{Report: true, Level: model.OK, Tags: []string{"clipboard"}}
	switch {
	case crit+warn+info == 0:
		m.Title = "Tagesbericht: alles in Ordnung"
	default:
		var parts []string
		if crit > 0 {
			parts = append(parts, fmt.Sprintf("%d kritisch", crit))
			m.Level = model.Critical
		}
		if warn > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", warn, map[bool]string{true: "Warnung", false: "Warnungen"}[warn == 1]))
			if m.Level < model.Warn {
				m.Level = model.Warn
			}
		}
		if info > 0 {
			parts = append(parts, fmt.Sprintf("%d Info", info))
			if m.Level < model.Info {
				m.Level = model.Info
			}
		}
		m.Title = "Tagesbericht: " + strings.Join(parts, ", ")
	}
	fmt.Fprintf(&b, "Stand %s\n\n", stamp(now))
	if len(problems) > 0 {
		fmt.Fprintf(&b, "Offene Punkte (%d):\n\n", len(problems))
		b.WriteString(strings.Join(problems, "\n"))
		b.WriteString("\n")
	} else {
		b.WriteString("Keine offenen Punkte.\n\n")
	}
	fmt.Fprintf(&b, "Alle Prüfungen (%d Einträge):\n", len(entries))
	for _, e := range entries {
		fmt.Fprintf(&b, "  %-8s %s\n", e.Level.German(), e.Title)
	}
	if len(okChecks) > 0 {
		fmt.Fprintf(&b, "\nOhne Befund: %s\n", strings.Join(okChecks, ", "))
	}
	m.Body = strings.TrimRight(b.String(), "\n")

	d := &Doc{Level: m.Level, Problems: items, Headline: m.Title}
	var levels []model.Level
	for _, it := range items {
		levels = append(levels, it.Entry.Level)
	}
	d.Status = "Stand " + stamp(now) + ". " + openStatus(levels)
	if len(okChecks) > 0 {
		d.Note = "Ohne Befund: " + strings.Join(okChecks, ", ") + "."
	}
	m.Doc = d
	return m
}

// TestMessage is sent by `nasmelder test-ntfy` / `test-mail`.
func TestMessage(now time.Time) Message {
	return Message{
		Title: "Testnachricht",
		Body:  "Diese Nachricht hat nasmelder am " + stamp(now) + " zum Test geschickt. Der Kanal funktioniert.",
		Level: model.Info,
		Tags:  []string{"test_tube"},
		Doc: &Doc{Headline: "Testnachricht", Level: model.Info, Badge: "Test",
			Note: "Diese Nachricht hat nasmelder am " + stamp(now) + " zum Test geschickt. Der Kanal funktioniert, du musst nichts tun."},
	}
}

// commonCheck returns the check name shared by all events, or "".
func commonCheck(evs []state.Event) string {
	name := ""
	for _, ev := range evs {
		if ev.Silent() {
			continue
		}
		if name != "" && ev.Entry.Check != name {
			return ""
		}
		name = ev.Entry.Check
	}
	return name
}

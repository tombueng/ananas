package notify

import (
	"fmt"
	"html"
	"strings"

	"nasmelder/internal/model"
	"nasmelder/internal/state"
)

// Doc is the structured content of a message for the HTML part of the mail.
// The plain text part (Message.Body) says the same in text form.
type Doc struct {
	Headline  string      // big line in the head ("7 Punkte zu erledigen")
	Status    string      // overall state ("Offen: 1 kritisch, 6 Warnungen")
	Level     model.Level // overall level (badge in the head)
	Badge     string      // badge text; empty = word of Level
	Index     []state.Entry
	Problems  []Item // new or worse
	Reminders []Item // still open, reminder due
	Resolved  []state.Event
	Open      []state.Entry // open problems already reported
	OpenTitle string        // heading of Open
	Note      string        // free text (test message, report)
}

// Item is one problem shown as a card.
type Item struct {
	Entry state.Entry
	From  model.Level // level the user knew before (for "worse")
	Worse bool
}

// Colours. Every container has an explicit background and every text an
// explicit colour, so mail apps that darken messages (Gmail, Outlook) invert
// consistently, and those that do not (Thunderbird, Betterbird) show the
// light version. The level is always named in words, never colour alone.
const (
	cPage  = "#eef1f5"
	cCard  = "#ffffff"
	cText  = "#1b2430"
	cMuted = "#5b6675"
	cLine  = "#dde2e8"
	fonts  = "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,'Helvetica Neue',Arial,sans-serif"
)

type tone struct {
	word   string // level in words
	ink    string // level word on white
	bar    string // stripe at the left of a card
	tint   string // background of the "what to do" box
	badge  string // badge background
	onBadg string // badge text
}

func toneOf(l model.Level) tone {
	switch l {
	case model.Critical:
		return tone{"Kritisch", "#b42318", "#d92d20", "#fdeceb", "#b42318", "#ffffff"}
	case model.Warn:
		return tone{"Warnung", "#8a4a00", "#f2a000", "#fff5dc", "#f5b82e", "#3a2400"}
	case model.Info:
		return tone{"Info", "#35506e", "#7f95ad", "#edf2f7", "#4a6282", "#ffffff"}
	}
	return tone{"In Ordnung", "#0b6b3a", "#22a05b", "#e6f6ec", "#16794a", "#ffffff"}
}

// urgency answers "Musst du etwas tun?" from the level.
func urgency(l model.Level) string {
	switch l {
	case model.Critical:
		return "Ja, heute."
	case model.Warn:
		return "Ja, in den nächsten Tagen."
	}
	return "Nein."
}

var esc = html.EscapeString

// RenderHTML renders the complete HTML document of a mail. link (may be
// empty) points to the web interface.
func RenderHTML(host, link string, m Message) string {
	d := m.Doc
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	t := toneOf(d.Level)
	badge := d.Badge
	if badge == "" {
		badge = t.word
	}
	preview := d.Status
	if preview == "" {
		preview = d.Headline
	}

	w(`<!DOCTYPE html><html lang="de"><head><meta charset="utf-8">`)
	w(`<meta name="viewport" content="width=device-width, initial-scale=1">`)
	w(`<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark">`)
	w(`<title>%s</title></head>`, esc(m.Title))
	w(`<body style="margin:0;padding:0;background-color:%s;">`, cPage)
	// Preview line in the inbox (hidden in the message itself).
	w(`<div style="display:none;max-height:0;overflow:hidden;mso-hide:all;font-size:1px;line-height:1px;color:%s;">%s</div>`, cPage, esc(preview))
	w(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background-color:%s;">`, cPage)
	w(`<tr><td align="center" style="padding:16px 10px 28px 10px;">`)
	w(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="max-width:600px;font-family:%s;">`, fonts)

	// Head: device, headline, overall state.
	w(`<tr><td style="background-color:%s;border:1px solid %s;border-top:4px solid %s;border-radius:10px;padding:18px 20px 18px 20px;">`, cCard, cLine, t.bar)
	w(`<div style="font-size:13px;line-height:18px;color:%s;">%s</div>`, cMuted, esc(host))
	w(`<div style="font-size:21px;line-height:28px;font-weight:700;color:%s;padding:4px 0 12px 0;">%s</div>`, cText, esc(d.Headline))
	w(`<table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>`)
	w(`<td style="background-color:%s;color:%s;border-radius:12px;padding:3px 10px;font-size:13px;line-height:18px;font-weight:700;white-space:nowrap;">%s</td>`, t.badge, t.onBadg, esc(badge))
	if d.Status != "" {
		w(`<td style="padding-left:10px;font-size:14px;line-height:20px;color:%s;">%s</td>`, cMuted, esc(d.Status))
	}
	w(`</tr></table>`)
	if len(d.Index) > 1 {
		w(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin-top:14px;border-top:1px solid %s;">`, cLine)
		for _, e := range d.Index {
			et := toneOf(e.Level)
			w(`<tr><td valign="top" style="padding:8px 10px 0 0;font-size:13px;line-height:20px;font-weight:700;color:%s;white-space:nowrap;">%s</td>`, et.ink, esc(et.word))
			w(`<td valign="top" style="padding:8px 0 0 0;font-size:14px;line-height:20px;color:%s;">%s</td></tr>`, cText, esc(e.Title))
		}
		w(`</table>`)
	}
	if d.Note != "" {
		w(`<div style="font-size:15px;line-height:22px;color:%s;padding-top:12px;">%s</div>`, cText, esc(d.Note))
	}
	w(`</td></tr>`)

	cards := func(heading string, items []Item) {
		if len(items) == 0 {
			return
		}
		if heading != "" {
			w(`<tr><td style="padding:22px 4px 0 4px;font-size:15px;line-height:20px;font-weight:700;color:%s;">%s</td></tr>`, cText, esc(heading))
		}
		for _, it := range items {
			w(`<tr><td style="padding-top:12px;">`)
			card(&b, it)
			w(`</td></tr>`)
		}
	}
	cards("", d.Problems)
	remHead := ""
	if len(d.Problems) > 0 {
		remHead = "Außerdem noch nicht erledigt"
	}
	cards(remHead, d.Reminders)

	if len(d.Resolved) > 0 {
		ok := toneOf(model.OK)
		head := "Erledigt"
		if len(d.Problems)+len(d.Reminders) == 0 {
			head = "Erledigt, du musst nichts mehr tun"
		}
		w(`<tr><td style="padding:22px 4px 0 4px;font-size:15px;line-height:20px;font-weight:700;color:%s;">%s</td></tr>`, cText, esc(head))
		w(`<tr><td style="padding-top:8px;"><table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background-color:%s;border:1px solid %s;border-radius:10px;">`, cCard, cLine)
		for i, ev := range d.Resolved {
			top := ""
			if i > 0 {
				top = "border-top:1px solid " + cLine + ";"
			}
			w(`<tr><td valign="top" style="%spadding:10px 0 10px 16px;font-size:14px;line-height:20px;font-weight:700;color:%s;width:16px;">&#10003;</td>`, top, ok.ink)
			w(`<td style="%spadding:10px 16px 10px 8px;font-size:14px;line-height:20px;color:%s;">%s`, top, cText, esc(resolvedTitle(ev)))
			if !ev.Entry.Gone && ev.Entry.Title != resolvedTitle(ev) {
				w(`<div style="font-size:13px;line-height:18px;color:%s;">Jetzt: %s</div>`, cMuted, esc(ev.Entry.Title))
			}
			w(`</td></tr>`)
		}
		w(`</table></td></tr>`)
	}

	if len(d.Open) > 0 {
		head := d.OpenTitle
		if head == "" {
			head = "Weiterhin offen (schon gemeldet)"
		}
		w(`<tr><td style="padding:22px 4px 0 4px;font-size:15px;line-height:20px;font-weight:700;color:%s;">%s</td></tr>`, cText, esc(head))
		w(`<tr><td style="padding-top:8px;"><table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background-color:%s;border:1px solid %s;border-radius:10px;">`, cCard, cLine)
		for i, e := range d.Open {
			et := toneOf(e.Level)
			top := ""
			if i > 0 {
				top = "border-top:1px solid " + cLine + ";"
			}
			w(`<tr><td valign="top" style="%spadding:10px 0 10px 16px;font-size:13px;line-height:20px;font-weight:700;color:%s;white-space:nowrap;">%s</td>`, top, et.ink, esc(et.word))
			w(`<td style="%spadding:10px 16px 10px 10px;font-size:14px;line-height:20px;color:%s;">%s`, top, cText, esc(e.Title))
			w(`<div style="font-size:13px;line-height:18px;color:%s;">seit %s</div></td></tr>`, cMuted, esc(stamp(since(e))))
		}
		w(`</table></td></tr>`)
	}

	// Foot.
	w(`<tr><td style="padding:22px 4px 0 4px;font-size:12px;line-height:18px;color:%s;">`, cMuted)
	if link != "" {
		w(`<a href="%s" style="color:%s;font-weight:700;text-decoration:underline;">Weboberfläche öffnen</a><br>`, esc(link), cText)
	}
	w(`Gesendet von nasmelder auf %s. Den aktuellen Zustand aller Prüfungen zeigt die Weboberfläche oder „nasmelder check“.`, esc(host))
	w(`</td></tr>`)
	w(`</table></td></tr></table></body></html>`)
	return b.String()
}

// card renders one problem: level, title, what is going on, why it matters,
// whether and what to do.
func card(b *strings.Builder, it Item) {
	w := func(format string, a ...any) { fmt.Fprintf(b, format, a...) }
	e := it.Entry
	t := toneOf(e.Level)
	w(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background-color:%s;border:1px solid %s;border-radius:10px;">`, cCard, cLine)
	w(`<tr><td width="6" style="width:6px;background-color:%s;border-radius:10px 0 0 10px;font-size:1px;line-height:1px;">&nbsp;</td>`, t.bar)
	w(`<td style="padding:16px 18px 16px 16px;">`)
	level := t.word
	if it.Worse && it.From >= model.Info {
		level += " (bisher " + toneOf(it.From).word + ")"
	}
	w(`<div style="font-size:13px;line-height:18px;font-weight:700;color:%s;">%s</div>`, t.ink, esc(level))
	w(`<div style="font-size:17px;line-height:24px;font-weight:700;color:%s;padding:2px 0 10px 0;">%s</div>`, cText, esc(e.Title))
	row := func(label, text string) {
		if text == "" {
			return
		}
		w(`<div style="font-size:12px;line-height:18px;font-weight:700;color:%s;padding-top:10px;">%s</div>`, cMuted, esc(label))
		w(`<div style="font-size:15px;line-height:22px;color:%s;">%s</div>`, cText, esc(text))
	}
	row("Was ist los?", e.Text)
	row("Ist es schlimm?", e.Impact)
	if e.Action != "" {
		w(`<div style="font-size:12px;line-height:18px;font-weight:700;color:%s;padding-top:12px;">Musst du etwas tun?</div>`, cMuted)
		w(`<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="margin-top:4px;"><tr>`)
		w(`<td style="background-color:%s;border-radius:6px;padding:10px 12px;font-size:15px;line-height:22px;color:%s;">`, t.tint, cText)
		w(`<span style="font-weight:700;color:%s;">%s</span> %s</td></tr></table>`, t.ink, esc(urgency(e.Level)), esc(e.Action))
	}
	if e.Log != "" {
		w(`<div style="font-size:12px;line-height:18px;font-weight:700;color:%s;padding-top:12px;">Aus dem Protokoll</div>`, cMuted)
		w(`<pre style="margin:4px 0 0 0;padding:8px 10px;background-color:#f4f4f4;border-radius:6px;font-size:12px;line-height:17px;color:%s;white-space:pre-wrap;word-break:break-all;font-family:Menlo,Consolas,monospace;">%s</pre>`, cText, esc(e.Log))
	}
	w(`<div style="font-size:12px;line-height:18px;color:%s;padding-top:10px;">Besteht seit %s</div>`, cMuted, esc(stamp(since(e))))
	w(`</td></tr></table>`)
}

// openStatus is the overall state line: what is open after this message.
func openStatus(levels []model.Level) string {
	var crit, warn int
	for _, l := range levels {
		switch l {
		case model.Critical:
			crit++
		case model.Warn:
			warn++
		}
	}
	var parts []string
	if crit > 0 {
		parts = append(parts, fmt.Sprintf("%d kritisch", crit))
	}
	if warn > 0 {
		parts = append(parts, fmt.Sprintf("%d %s", warn, map[bool]string{true: "Warnung", false: "Warnungen"}[warn == 1]))
	}
	if len(parts) == 0 {
		return "Alles in Ordnung, nichts offen."
	}
	return "Offen: " + strings.Join(parts, ", ")
}

package gateway

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

// Page states: what the error pages show about the service behind them. The
// state is written next to the pages (state.json, see state.go) and read by
// the page itself, so nginx never needs the portal.
const (
	StateRunning    = "running"     // the target answers
	StateStarting   = "starting"    // started, but not answering yet (or timing out)
	StateStopped    = "stopped"     // container / VM is not running
	StatePortClosed = "port_closed" // nothing listens on the target port
	StateUnknown    = "unknown"
)

// PortalPath is where the "start" hint of a service points inside the portal.
func PortalPath(kind string) string {
	switch kind {
	case "app":
		return "/apps"
	case "vm":
		return "/vms"
	case "site":
		return "/hosting"
	}
	return "/gateway"
}

type stateText struct {
	TD   string `json:"td"`
	XD   string `json:"xd"`
	TE   string `json:"te"`
	XE   string `json:"xe"`
	HD   string `json:"hd,omitempty"`
	HE   string `json:"he,omitempty"`
	Hint bool   `json:"hint,omitempty"`
}

func stateTexts(name, kind string) map[string]stateText {
	what := map[string][2]string{"vm": {"Die VM", "The VM"}, "app": {"Die App", "The app"}}[kind]
	if what[0] == "" {
		what = [2]string{"Der Dienst", "The service"}
	}
	hintDE, hintEN := "Zum Starten das Portal öffnen.", "Open the portal to start it."
	return map[string]stateText{
		StateStopped: {name + " ist gestoppt", what[0] + " läuft nicht. Sie muss gestartet werden; danach lädt diese Seite von selbst neu.",
			name + " is stopped", what[1] + " is not running. It has to be started; this page then reloads by itself.", hintDE, hintEN, true},
		StateStarting: {name + " startet gerade", what[0] + " ist gestartet, antwortet aber noch nicht. Das dauert einen Moment; diese Seite lädt sich neu.",
			name + " is starting", what[1] + " has been started but does not answer yet. This takes a moment; this page reloads.", "", "", false},
		StatePortClosed: {name + ": Port ist zu", "Der Rechner läuft, aber auf dem Port des Dienstes lauscht nichts. Die Anwendung ist beendet oder noch nicht bereit.",
			name + ": port is closed", "The machine is up, but nothing listens on the service port. The application has quit or is not ready yet.", hintDE, hintEN, true},
		StateUnknown: {name + " ist gerade nicht erreichbar", what[0] + " antwortet nicht. Diese Seite lädt sich alle paar Sekunden neu.",
			name + " is not reachable right now", what[1] + " does not answer. This page reloads every few seconds.", "", "", false},
	}
}

// ErrorPages renders the error pages of a service (502, 503, 504, 403, 429),
// German and English in one page. The 5xx pages show the live state of the
// service (state.json) so nginx never needs the portal.
func ErrorPages(d Service) (map[string]string, error) {
	if !ValidID(d.ID) {
		return nil, fmt.Errorf("invalid id %q", d.ID)
	}
	raw := d.Name
	if raw == "" {
		raw = d.ID
	}
	name := html.EscapeString(raw)
	extra := html.EscapeString(d.ErrorText)
	states, _ := json.Marshal(stateTexts(raw, d.Kind)) // shown with textContent: raw name; json.Marshal escapes < > &
	mk := func(code, titleDE, titleEN, textDE, textEN string, retry bool) string {
		r := strings.NewReplacer("{{NAME}}", name, "{{CODE}}", code, "{{TDE}}", titleDE, "{{TEN}}", titleEN, "{{XDE}}", textDE,
			"{{XEN}}", textEN, "{{EXTRA}}", extra, "{{RETRY}}", map[bool]string{true: "true", false: "false"}[retry],
			"{{PORTAL}}", fmt.Sprintf("%d", orInt(d.PortalPort, 5001)), "{{PORTALPATH}}", PortalPath(d.Kind), "{{STATES}}", string(states))
		return r.Replace(errorTemplate)
	}
	st := stateTexts(name, d.Kind)
	fromState := func(code, state string) string {
		t := st[state]
		return mk(code, t.TD, t.TE, t.XD, t.XE, true)
	}
	return map[string]string{
		"502.html": fromState("502", StatePortClosed),
		"503.html": fromState("503", StateUnknown),
		"504.html": fromState("504", StateStarting),
		"403.html": mk("403", "Kein Zugriff von diesem Netz", "No access from this network",
			"Dieser Dienst ist nur aus dem Heimnetz (oder den vom Administrator freigegebenen Netzen) erreichbar.",
			"This service can only be reached from the home network (or the networks the administrator allowed).", false),
		"429.html": mk("429", "Zu viele Anfragen", "Too many requests",
			"Von deiner Adresse kommen gerade zu viele Anfragen. Bitte kurz warten.", "Too many requests from your address. Please wait a moment.", true),
	}, nil
}

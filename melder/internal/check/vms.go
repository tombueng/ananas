package check

import (
	"context"
	"fmt"
	"strings"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// VMs checks that the expected libvirt domains are running.
type VMs struct{ Cfg config.VMs }

func (*VMs) Name() string { return "vms" }

// ParseVirshList parses `virsh list --all --name` (one name per line).
func ParseVirshList(out []byte) []string {
	var names []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	return names
}

// ParseDomState returns state and reason of `virsh domstate --reason`,
// e.g. "shut off (destroyed)" → "shut off", "destroyed".
func ParseDomState(out []byte) (string, string) {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0])
	if i := strings.Index(line, " ("); i > 0 && strings.HasSuffix(line, ")") {
		return line[:i], line[i+2 : len(line)-1]
	}
	return line, ""
}

var domStateDE = map[string]string{
	"running":     "läuft",
	"shut off":    "ausgeschaltet",
	"paused":      "angehalten",
	"crashed":     "abgestürzt",
	"pmsuspended": "im Energiesparmodus",
	"in shutdown": "fährt herunter",
	"blocked":     "blockiert",
	"idle":        "untätig",
}

func (c *VMs) Run(ctx context.Context, env *Env) []model.Result {
	uri := c.Cfg.URI
	o, err := env.Sys.Run(ctx, "virsh", "-c", uri, "list", "--all", "--name")
	if err == nil && o.ExitCode != 0 {
		err = fmt.Errorf("virsh endete mit Code %d: %s", o.ExitCode, oneLine(o.Stderr))
	}
	if err != nil {
		r := toolError("vms", "vms", "VMs", err, "libvirt-clients")
		if r.Title == "VMs: Prüfung fehlgeschlagen" {
			r.Title = "VMs: libvirt antwortet nicht"
			r.Impact = "Ob die VMs laufen, ist unbekannt."
			r.Action = "Prüfen, ob libvirt läuft („systemctl status libvirtd“), und „sudo virsh -c " + uri + " list --all“ von Hand ausführen."
		}
		return append(keepAll("vms", "vms."), r)
	}
	names := ParseVirshList(o.Stdout)
	if len(c.Cfg.Expected) == 0 {
		return []model.Result{okResult("vms", "vms", fmt.Sprintf("%d VMs", len(names)), "Keine VM als „muss laufen“ eingetragen.")}
	}
	var out []model.Result
	for _, vm := range c.Cfg.Expected {
		key := "vms." + vm
		if !contains(names, vm) {
			out = append(out, problem("vms", key, model.Warn, "VM "+vm+" nicht gefunden",
				fmt.Sprintf("Die VM „%s“ soll laufen, ist in libvirt (%s) aber nicht eingerichtet. Vorhanden: %s.", vm, uri, orNone(names)),
				"Was in dieser VM läuft, ist aus.",
				"In der Weboberfläche unter VMs nachsehen. Heißt die VM inzwischen anders, den Namen in /etc/nasmelder/config.toml unter [checks.vms] expected anpassen."))
			continue
		}
		o, err := env.Sys.Run(ctx, "virsh", "-c", uri, "domstate", "--reason", vm)
		if err != nil || o.ExitCode != 0 {
			out = append(out, problem("vms", key, model.Warn, "VM "+vm+": Zustand unbekannt",
				fmt.Sprintf("„virsh domstate %s“ schlug fehl: %v %s", vm, err, oneLine(o.Stderr)),
				"Ob die VM läuft, ist unbekannt.", "Auf der NAS „sudo virsh -c "+uri+" domstate "+vm+"“ ausführen und die Meldung ansehen."))
			continue
		}
		state, reason := ParseDomState(o.Stdout)
		out = append(out, EvaluateDomState(vm, state, reason))
	}
	return out
}

// EvaluateDomState: anything but running is critical for an expected VM.
func EvaluateDomState(vm, state, reason string) model.Result {
	key := "vms." + vm
	de := domStateDE[state]
	if de == "" {
		de = state
	}
	if state == "running" {
		return okResult("vms", key, "VM "+vm+" läuft", "Die VM „"+vm+"“ läuft.")
	}
	if reason != "" {
		de += " (" + reason + ")"
	}
	action := "In der Weboberfläche unter VMs starten oder „sudo virsh start " + vm + "“. Startet sie nicht, steht der Grund in /var/log/libvirt/qemu/" + vm + ".log."
	switch state {
	case "paused":
		action = "Fortsetzen: „sudo virsh resume " + vm + "“. Angehalten wird eine VM meist, weil der Speicherplatz voll ist: Füllstand prüfen."
	case "crashed":
		action = "Grund in /var/log/libvirt/qemu/" + vm + ".log ansehen, dann neu starten: „sudo virsh destroy " + vm + "“ und „sudo virsh start " + vm + "“."
	}
	return problem("vms", key, model.Critical, "VM "+vm+" läuft nicht",
		"Die VM „"+vm+"“ soll laufen, ist aber "+de+".", "Was in dieser VM läuft, ist aus.", action)
}

func orNone(list []string) string {
	if len(list) == 0 {
		return "keine"
	}
	return strings.Join(list, ", ")
}

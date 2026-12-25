package catalog

import (
	"regexp"
	"sort"
	"strings"

	"nasportal/internal/model"
)

// Apps for tenants: a template may carry tenant_ok = true in meta.toml, meaning
// "safe to run for a tenant": a single web port, data only below the app folder
// (relative bind mounts or named volumes), no privileges, no access to the Docker
// socket, the host network, devices or host paths. Validate refuses tenant_ok on a
// template that breaks these rules. The allow-list is deliberately short and every
// entry is decided by hand (see TestTenantAppAllowList).

var (
	// forbiddenKeys are compose keys that give an app more than a plain container needs.
	forbiddenKeys = regexp.MustCompile(`(?i)^\s*(privileged|network_mode|cap_add|devices|device_cgroup_rules|pid|ipc|security_opt|userns_mode|sysctls|extra_hosts|group_add|volumes_from|runtime|cgroup_parent|build|ulimits|cgroup|uts|oom_kill_disable|oom_score_adj|init)\s*:`)
	// forbiddenText: places that must never appear in a template for tenants.
	forbiddenText = []string{"docker.sock", "/var/run", "/proc", "/sys/", "/dev/", "type: bind", "host.docker.internal"}
	userRoot      = regexp.MustCompile(`(?i)^\s*user\s*:\s*["']?(0|root)(:|["']?\s*$)`)
	volumesKey    = regexp.MustCompile(`^(\s*)volumes\s*:\s*$`)
	listItem      = regexp.MustCompile(`^\s*-\s*["']?([^"'\s]+)`)
	namedVolume   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	publishedPort = regexp.MustCompile(`^\s*-\s*["']?\$\{WEB_BIND\}\$\{WEB_PORT\}:[0-9]{1,5}(/tcp)?["']?\s*$`)
)

func indentOf(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }

// TenantProblems returns why a compose file is not fit for a tenant (empty = fit).
func TenantProblems(compose []byte) []string {
	var out []string
	add := func(s string) {
		for _, x := range out {
			if x == s {
				return
			}
		}
		out = append(out, s)
	}
	inVolumes, volIndent := false, 0
	inPorts, portIndent := false, 0
	for _, raw := range strings.Split(string(compose), "\n") {
		l := raw
		if i := strings.Index(l, " #"); i >= 0 {
			l = l[:i]
		}
		if t := strings.TrimSpace(l); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if forbiddenKeys.MatchString(l) {
			add("uses " + strings.TrimSuffix(strings.TrimSpace(strings.SplitN(l, ":", 2)[0]), ":"))
		}
		for _, f := range forbiddenText {
			if strings.Contains(l, f) {
				add("mentions " + f)
			}
		}
		if userRoot.MatchString(l) {
			add("runs as root")
		}
		ind := indentOf(l)
		if inVolumes && ind <= volIndent {
			inVolumes = false
		}
		if inPorts && ind <= portIndent {
			inPorts = false
		}
		if m := volumesKey.FindStringSubmatch(l); m != nil {
			inVolumes, volIndent = true, len(m[1])
			continue
		}
		if strings.TrimSpace(l) == "ports:" {
			inPorts, portIndent = true, ind
			continue
		}
		if inVolumes {
			if m := listItem.FindStringSubmatch(l); m != nil {
				src, _, _ := strings.Cut(m[1], ":")
				if !(strings.HasPrefix(src, "./") && !strings.Contains(src, "..")) && !namedVolume.MatchString(src) {
					add("mounts " + src + " (only ./folders and named volumes)")
				}
			}
		}
		if inPorts && !publishedPort.MatchString(l) {
			add("publishes a port other than the web port")
		}
	}
	return out
}

// tenantErrors are the problems of a template with tenant_ok = true.
func (t Template) tenantErrors() []string {
	if !t.Meta.TenantOK {
		return nil
	}
	var errs []string
	m := t.Meta
	if m.Service != nil {
		errs = append(errs, "tenant_ok: an app with [service] (game server) is never for tenants")
	}
	if len(m.Ports) != 1 {
		errs = append(errs, "tenant_ok: exactly one port (the web port) is allowed")
	}
	for _, e := range m.Env {
		if strings.HasSuffix(e.Name, "_DIR") || strings.HasSuffix(e.Name, "_PATH") {
			errs = append(errs, "tenant_ok: variable "+e.Name+" names a host folder")
		}
	}
	for _, p := range TenantProblems(t.Compose) {
		errs = append(errs, "tenant_ok: compose.yaml "+p)
	}
	return errs
}

// TenantApp is what a tenant administrator sees of an allowed app. Nothing of the device (installed
// state, folders, ports in use) is part of it.
type TenantApp struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	DescriptionEN string `json:"description_en"`
	Category      string `json:"category"`
	MemoryMB      int    `json:"memory_mb"`
	License       string `json:"license,omitempty"`
	Homepage      string `json:"homepage,omitempty"`
	RunsHere      bool   `json:"runs_here"`
	// Status: "available" (allowed for tenants; the install is not built yet, see Installable).
	Status      string `json:"status"`
	Installable bool   `json:"installable"`
}

// TenantAppsOf lists the allowed apps (tenant_ok) of a catalogue state, by name. Only the fields of
// TenantApp are copied: nothing of the device state (installed, folder, ports in use) leaves here.
func TenantAppsOf(apps []model.CatalogApp) []TenantApp {
	out := []TenantApp{}
	for _, a := range apps {
		if !a.TenantOK {
			continue
		}
		out = append(out, TenantApp{ID: a.ID, Name: a.Name, Description: a.Description, DescriptionEN: a.DescriptionEN,
			Category: a.Category, MemoryMB: a.MemoryMB, License: a.License, Homepage: a.Homepage, RunsHere: a.RunsHere,
			Status: "available", Installable: false})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

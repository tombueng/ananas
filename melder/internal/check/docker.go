package check

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

// Docker checks containers via the Docker Engine API on the Unix socket.
type Docker struct{ Cfg config.Docker }

func (*Docker) Name() string { return "docker" }

// Container is one entry of GET /containers/json.
type Container struct {
	ID      string   `json:"Id"`
	Names   []string `json:"Names"`
	Image   string   `json:"Image"`
	State   string   `json:"State"`
	Status  string   `json:"Status"`
	Created int64    `json:"Created"`
	Health  *struct {
		Status string `json:"Status"`
	} `json:"Health"`
}

// Name returns the container name without the leading slash.
func (c Container) Name() string {
	if len(c.Names) == 0 {
		if len(c.ID) > 12 {
			return c.ID[:12]
		}
		return c.ID
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

// HealthStatus returns healthy/unhealthy/starting or "" (no health check).
// Newer API versions have a Health field, older ones only the Status text.
func (c Container) HealthStatus() string {
	if c.Health != nil && c.Health.Status != "" && c.Health.Status != "none" {
		return c.Health.Status
	}
	switch {
	case strings.Contains(c.Status, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(c.Status, "(healthy)"):
		return "healthy"
	case strings.Contains(c.Status, "(health: starting)"):
		return "starting"
	}
	return ""
}

var exitedRe = regexp.MustCompile(`^Exited \((-?\d+)\)`)

// ExitCode parses "Exited (137) 2 hours ago" (-1 if not exited).
func (c Container) ExitCode() int {
	m := exitedRe.FindStringSubmatch(c.Status)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// Inspect is the part of GET /containers/{id}/json nasmelder needs.
type Inspect struct {
	State struct {
		ExitCode   int    `json:"ExitCode"`
		OOMKilled  bool   `json:"OOMKilled"`
		Error      string `json:"Error"`
		FinishedAt string `json:"FinishedAt"`
	} `json:"State"`
	RestartCount int `json:"RestartCount"`
	HostConfig   struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
	} `json:"HostConfig"`
}

// GaveUp reports whether a stopped container should be running according
// to its restart policy: Docker restarts "always"/"unless-stopped"
// containers (and "on-failure" ones until the retry limit) by itself, so a
// container that stays exited was either stopped by hand (docker stop – not
// a problem) or Docker gave up: the start failed with an error, or the
// "on-failure:N" retries are used up.
func (in *Inspect) GaveUp() bool {
	if in.State.ExitCode == 0 {
		return false
	}
	switch in.HostConfig.RestartPolicy.Name {
	case "always", "unless-stopped":
		return in.State.Error != ""
	case "on-failure":
		max := in.HostConfig.RestartPolicy.MaximumRetryCount
		return in.State.Error != "" || (max > 0 && in.RestartCount >= max)
	}
	return false
}

// ParseContainers decodes GET /containers/json.
func ParseContainers(b []byte) ([]Container, error) {
	var cs []Container
	if err := json.Unmarshal(b, &cs); err != nil {
		return nil, fmt.Errorf("Docker API response not readable: %w", err)
	}
	return cs, nil
}

func (c *Docker) Run(ctx context.Context, env *Env) []model.Result {
	body, err := env.Sys.DockerGet(ctx, c.Cfg.Socket, "/containers/json?all=1")
	var cs []Container
	if err == nil {
		cs, err = ParseContainers(body)
	}
	if err != nil {
		return append(keepAll("docker", "docker."), problem("docker", "docker", model.Warn, "Docker antwortet nicht",
			fmt.Sprintf("Die Docker-Schnittstelle (%s) antwortet nicht: %v.", c.Cfg.Socket, err),
			"Ob die Container laufen, ist unbekannt; läuft Docker nicht, sind alle Dienste in Containern aus.",
			"Prüfen, ob Docker läuft („systemctl status docker“), sonst „sudo systemctl restart docker“. Wird Docker nicht genutzt, in /etc/nasmelder/config.toml [checks.docker] abschalten."))
	}
	inspect := func(id string) (*Inspect, error) {
		b, err := env.Sys.DockerGet(ctx, c.Cfg.Socket, "/containers/"+url.PathEscape(id)+"/json")
		if err != nil {
			return nil, err
		}
		var in Inspect
		if err := json.Unmarshal(b, &in); err != nil {
			return nil, err
		}
		return &in, nil
	}
	out := c.Evaluate(cs, inspect, env.Now)
	out = c.heal(ctx, env, cs, out)
	for i := range out {
		name, ok := strings.CutPrefix(out[i].Key, "docker.")
		if !ok || out[i].Level < model.Warn || out[i].Keep {
			continue
		}
		if b, err := env.Sys.DockerGet(ctx, c.Cfg.Socket, "/containers/"+url.PathEscape(name)+"/logs?stdout=1&stderr=1&tail=12&timestamps=1"); err == nil {
			out[i].Log = DockerLogText(b)
		}
	}
	return out
}

// DockerLogText turns the answer of /containers/{id}/logs into plain lines.
// Without a TTY, Docker multiplexes stdout and stderr in frames with an
// 8-byte header (stream, 0, 0, 0, length as big-endian uint32).
func DockerLogText(b []byte) string {
	var text []byte
	rest := b
	for len(rest) >= 8 && rest[0] <= 2 && rest[1] == 0 && rest[2] == 0 && rest[3] == 0 {
		n := int(rest[4])<<24 | int(rest[5])<<16 | int(rest[6])<<8 | int(rest[7])
		if 8+n > len(rest) {
			break
		}
		text = append(text, rest[8:8+n]...)
		rest = rest[8+n:]
	}
	if len(text) == 0 {
		text = b // TTY container: raw output
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(text), "\n"), "\n") {
		l = strings.TrimRight(l, " \r")
		if l == "" {
			continue
		}
		// "2026-11-30T21:04:05.123456789Z msg" -> "2026-11-30 21:04:05 msg" (UTC as Docker writes it)
		if len(l) > 20 && l[10] == 'T' {
			if i := strings.IndexByte(l, ' '); i > 19 {
				l = l[:10] + " " + l[11:19] + " " + l[i+1:]
			}
		}
		lines = append(lines, short(l, 240))
	}
	return strings.Join(lines, "\n")
}

// Evaluate judges the container list. inspect is called for stopped
// containers to read their restart policy.
func (c *Docker) Evaluate(cs []Container, inspect func(id string) (*Inspect, error), now time.Time) []model.Result {
	var out []model.Result
	byName := map[string]Container{}
	running := 0
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name() < cs[j].Name() })
	for _, ct := range cs {
		byName[ct.Name()] = ct
		if ct.State == "running" {
			running++
		}
	}
	logs := func(n string) string {
		return "Den Grund nennt meist der Protokollauszug des Containers (Uhrzeiten in UTC; mehr unter Container in der Weboberfläche)."
	}
	down := "Der Dienst in diesem Container ist nicht erreichbar."
	for _, ct := range cs {
		name := ct.Name()
		if contains(c.Cfg.Ignore, name) {
			continue
		}
		key := "docker." + name
		expected := contains(c.Cfg.Expected, name)
		switch ct.State {
		case "running":
			if ct.HealthStatus() == "unhealthy" {
				out = append(out, problem("docker", key, model.Warn, "Container "+name+" läuft, funktioniert aber nicht",
					fmt.Sprintf("Der Container %s (%s) läuft, aber seine eingebaute Selbstprüfung schlägt fehl (%s).", name, ct.Image, ct.Status),
					"Der Dienst in diesem Container antwortet vermutlich nicht oder nur teilweise.",
					logs(name)+" Oft hilft ein Neustart des Containers („docker restart "+name+"“)."))
			}
		case "restarting":
			out = append(out, problem("docker", key, model.Warn, "Container "+name+" stürzt immer wieder ab",
				fmt.Sprintf("Der Container %s (%s) stürzt ab und wird immer wieder neu gestartet (%s).", name, ct.Image, ct.Status),
				down, logs(name)))
		case "exited", "dead":
			code := ct.ExitCode()
			extra, gaveUp, policy := "", false, ""
			if in, err := inspect(ct.ID); err == nil {
				code = in.State.ExitCode
				gaveUp = in.GaveUp()
				policy = in.HostConfig.RestartPolicy.Name
				if n := in.HostConfig.RestartPolicy.MaximumRetryCount; policy == "on-failure" && n > 0 {
					policy = fmt.Sprintf("on-failure:%d, %d Versuche", n, in.RestartCount)
				}
				if in.State.OOMKilled {
					extra = " Er wurde wegen Speichermangels beendet (OOM)."
				} else if in.State.Error != "" {
					extra = " Fehler: " + oneLine(in.State.Error) + "."
				}
			}
			switch {
			case expected:
				out = append(out, problem("docker", key, model.Warn, "Container "+name+" läuft nicht",
					fmt.Sprintf("Der Container %s (%s) soll laufen, ist aber beendet (%s).%s", name, ct.Image, ct.Status, extra),
					down, logs(name)+" Danach starten: Weboberfläche unter Container, „docker start "+name+"“ oder „docker compose up -d“ im Projektordner."))
			case gaveUp:
				out = append(out, problem("docker", key, model.Warn, fmt.Sprintf("Container %s abgestürzt (Code %d)", name, code),
					fmt.Sprintf("Der Container %s (%s) sollte nach seiner Neustart-Regel („%s“) laufen, Docker hat aber nach mehreren Versuchen aufgegeben: beendet mit Code %d (%s).%s", name, ct.Image, policy, code, ct.Status, extra),
					down, logs(name)+" Danach „docker start "+name+"“. Wird der Container nicht mehr gebraucht, ihn entfernen („docker rm "+name+"“) oder in /etc/nasmelder/config.toml unter [checks.docker] ignore eintragen."))
			}
		default: // created, paused, removing
			// "created" for more than a few minutes is a failed start: nobody leaves a container like that on purpose
			stuck := false
			if ct.State == "created" && ct.Created > 0 && now.Sub(time.Unix(ct.Created, 0)) > settle {
				if in, err := inspect(ct.ID); err == nil {
					p := in.HostConfig.RestartPolicy.Name
					stuck = p != "" && p != "no"
				}
			}
			if ct.State == "created" && (expected || stuck) {
				why := "Er wurde angelegt, aber nie gestartet – typisch, wenn beim Anlegen (App-Update, „docker compose up“) ein Dienst, von dem er abhängt, nicht bereit war. Ein Containerprotokoll gibt es deshalb nicht."
				if in, err := inspect(ct.ID); err == nil && in.State.Error != "" {
					why = "Der Start ist gescheitert: " + oneLine(in.State.Error) + "."
				}
				out = append(out, problem("docker", key, model.Warn, "Container "+name+" wurde nicht gestartet",
					fmt.Sprintf("Der Container %s (%s) soll laufen, ist aber nur angelegt („created“). %s", name, ct.Image, why),
					down, "Starten: Weboberfläche unter Container oder „docker start "+name+"“."))
			} else if expected {
				out = append(out, problem("docker", key, model.Warn, "Container "+name+" läuft nicht",
					fmt.Sprintf("Der Container %s (%s) soll laufen, ist aber im Zustand „%s“ (%s).", name, ct.Image, ct.State, ct.Status),
					down, "Starten: Weboberfläche unter Container oder „docker start "+name+"“ (pausiert: „docker unpause "+name+"“)."))
			}
		}
	}
	for _, name := range c.Cfg.Expected {
		if _, ok := byName[name]; !ok && !contains(c.Cfg.Ignore, name) {
			out = append(out, problem("docker", "docker."+name, model.Warn, "Container "+name+" fehlt",
				fmt.Sprintf("Der Container %s soll laufen, existiert aber nicht (gelöscht oder umbenannt).", name),
				"Der Dienst in diesem Container ist aus.",
				"Im Projektordner des Containers „docker compose up -d“ ausführen. Heißt er inzwischen anders, den Namen in /etc/nasmelder/config.toml unter [checks.docker] expected anpassen."))
		}
	}
	if len(out) == 0 {
		out = append(out, okResult("docker", "docker", fmt.Sprintf("%d Container in Ordnung", len(cs)),
			fmt.Sprintf("%d Container, davon %d laufend; keine Auffälligkeiten.", len(cs), running)))
	}
	return out
}

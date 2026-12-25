package check

// Self-repair of stuck containers: instead of only reporting, start them (a few
// times) and say in the report what was tried and with what outcome.

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"nasmelder/internal/model"
)

const (
	settle    = 5 * time.Minute  // a container being set up is not stuck yet
	healPause = 30 * time.Minute // between two attempts
	healMax   = 3                // attempts per healWindow
	healWin   = 24 * time.Hour
	healKey   = "docker_heal"
)

type healState struct {
	Tries []int64 `json:"tries"` // unix times of the attempts
	Error string  `json:"error,omitempty"`
	Was   string  `json:"was,omitempty"` // state before the last attempt
}

func clock(t int64) string { return time.Unix(t, 0).Format("02.01. 15:04") }

// heal starts containers that are reported as stuck and rewrites their results.
func (c *Docker) heal(ctx context.Context, env *Env, cs []Container, out []model.Result) []model.Result {
	mem := map[string]*healState{}
	env.Load(healKey, &mem)
	for name, h := range mem {
		h.Tries = slices.DeleteFunc(h.Tries, func(t int64) bool { return env.Now.Sub(time.Unix(t, 0)) > healWin })
		if len(h.Tries) == 0 {
			delete(mem, name)
		}
	}
	reported := map[string]bool{}
	for i := range out {
		name, ok := strings.CutPrefix(out[i].Key, "docker.")
		if !ok || out[i].Level < model.Warn || out[i].Keep {
			continue
		}
		reported[name] = true
		j := slices.IndexFunc(cs, func(ct Container) bool { return ct.Name() == name })
		if j < 0 {
			continue
		}
		ct := cs[j]
		// stopped on purpose (exit code 0) or paused: leave it alone
		if !(ct.State == "created" || ct.State == "dead" || (ct.State == "exited" && ct.ExitCode() != 0)) {
			continue
		}
		h := mem[name]
		if h == nil {
			h = &healState{}
		}
		last := int64(0)
		if len(h.Tries) > 0 {
			last = h.Tries[len(h.Tries)-1]
		}
		if env.Act && c.Cfg.RestartStuck && len(h.Tries) < healMax && env.Now.Sub(time.Unix(last, 0)) >= healPause {
			err := env.Sys.DockerPost(ctx, c.Cfg.Socket, "/containers/"+url.PathEscape(ct.ID)+"/start")
			h.Tries, h.Was, h.Error = append(h.Tries, env.Now.Unix()), ct.State, ""
			mem[name] = h
			if err == nil {
				out[i] = healed(name, h)
				continue
			}
			h.Error = oneLine(err.Error())
		}
		switch n := len(h.Tries); {
		case n == 0 && !c.Cfg.RestartStuck:
			out[i].Text += " Automatisch gestartet wird er nicht (restart_stuck ist aus)."
		case n == 0:
			out[i].Text += " Der Dienst nasmelder versucht beim nächsten Durchlauf, ihn zu starten."
		case h.Error != "":
			out[i].Text += fmt.Sprintf(" Automatischer Startversuch %d von %d am %s ohne Erfolg: %s.", n, healMax, clock(h.Tries[n-1]), h.Error)
		default:
			out[i].Text += fmt.Sprintf(" Er wurde am %s automatisch gestartet (Versuch %d von %d), läuft aber wieder nicht.", clock(h.Tries[n-1]), n, healMax)
		}
		if len(h.Tries) >= healMax {
			out[i].Action = "Es wird heute nicht weiter versucht, jemand muss nachsehen. " + out[i].Action
		} else if len(h.Tries) > 0 {
			out[i].Action = fmt.Sprintf("Noch nichts: weitere Versuche folgen automatisch (frühestens %s). Von Hand: %s", clock(h.Tries[len(h.Tries)-1]+int64(healPause/time.Second)), out[i].Action)
		}
	}
	// say for a day that a container had to be started
	var names []string
	for name := range mem {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		running := slices.ContainsFunc(cs, func(ct Container) bool { return ct.Name() == name && ct.State == "running" })
		if running && !reported[name] && mem[name].Error == "" {
			out = append(slices.DeleteFunc(out, func(r model.Result) bool { return r.Key == "docker" && r.Level == model.OK }), healed(name, mem[name]))
		}
	}
	env.Store(healKey, mem)
	return out
}

func healed(name string, h *healState) model.Result {
	was := "nicht gestartet („created“)"
	if h.Was != "created" {
		was = "abgestürzt"
	}
	return info("docker", "docker."+name, "Container "+name+" wurde automatisch gestartet",
		fmt.Sprintf("Der Container %s war %s. nasmelder hat ihn am %s gestartet; es ist nichts zu tun.", name, was, clock(h.Tries[len(h.Tries)-1])))
}

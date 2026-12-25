package jobs

import (
	"regexp"
	"strconv"
	"strings"

	"nasportal/internal/model"
)

// Progress of a job, read from its own output:
//
//   - "$ docker compose … -p <project> … pull|up|down|restart|stop|start …" starts a step
//     (phases download, install, stop, restart, run).
//   - "… (N s)" heartbeat lines (WithProgress) give the seconds of the running step.
//   - A runner may announce its steps: "##step i/n: Name"; that wins over the guess.
//
// The guess: after a pull an up always follows, so "pull" expects two steps, anything else one.
var (
	stepMarker  = regexp.MustCompile(`^##(?:step|schritt) (\d+)/(\d+):\s*(.*)$`)
	heartbeat   = regexp.MustCompile(`\((\d+) s\)\s*$`)
	projectFlag = regexp.MustCompile(`(?:^| )-p ([A-Za-z0-9][A-Za-z0-9_.-]*)(?: |$)`)
)

var phases = map[string]string{"pull": "download", "up": "install", "down": "stop", "stop": "stop", "restart": "restart", "start": "install", "create": "install", "build": "download"}

func progress(in *model.JobInfo, line string) {
	switch {
	case strings.HasPrefix(line, "##progress "):
		// a runner that measures its own progress (btrfs balance): percent 0..100
		if v, err := strconv.ParseFloat(strings.TrimSpace(line[len("##progress "):]), 64); err == nil && v >= 0 && v <= 100 {
			in.Progress = float64(int(v*10)) / 10
			in.Fixed = true
		}
		return
	case strings.HasPrefix(line, "##step "), strings.HasPrefix(line, "##schritt "):
		if m := stepMarker.FindStringSubmatch(line); m != nil {
			in.Step, _ = strconv.Atoi(m[1])
			in.Steps, _ = strconv.Atoi(m[2])
			in.StepName = m[3]
			in.Seconds = 0
			if in.Phase == "" {
				in.Phase = "run"
			}
		}
	case strings.HasPrefix(line, "$ "):
		cmd := line[2:]
		if m := projectFlag.FindStringSubmatch(cmd); m != nil {
			in.Project = m[1]
		}
		verb := ""
		f := strings.Fields(cmd)
		for i, w := range f {
			if _, ok := phases[w]; ok && i > 0 && !strings.HasPrefix(w, "-") {
				verb = w
				break
			}
		}
		if verb == "" {
			verb = "run"
		}
		ph := phases[verb]
		if ph == "" {
			ph = "run"
		}
		in.Phase = ph
		in.Seconds = 0
		if in.Steps == 0 || in.StepName == "" { // not announced by the runner: count commands
			in.Step++
			if verb == "pull" && in.Steps < 2 {
				in.Steps = 2
			} else if in.Steps < in.Step {
				in.Steps = in.Step
			}
		}
	default:
		if m := heartbeat.FindStringSubmatch(line); m != nil {
			in.Seconds, _ = strconv.Atoi(m[1])
		}
	}
	if in.Steps > 0 && !in.Fixed {
		done := float64(in.Step-1) + 0.5
		if done < 0 {
			done = 0
		}
		p := done / float64(in.Steps) * 100
		if p > 95 {
			p = 95
		}
		in.Progress = float64(int(p*10)) / 10
	}
}

// ended: the job is over, progress is complete (ok) or stays where it stopped.
func ended(in *model.JobInfo) {
	if in.State == "ok" && in.Fixed {
		in.Progress, in.Seconds = 100, 0
	}
	if in.State == "ok" && in.Steps > 0 {
		in.Step, in.Progress, in.Seconds = in.Steps, 100, 0
	}
}

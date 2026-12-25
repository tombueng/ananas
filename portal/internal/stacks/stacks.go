// Package stacks finds Docker Compose stacks (folders with a compose file)
// and runs compose commands on them as background jobs.
package stacks

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"nasportal/internal/jobs"
	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Discover lists stacks below the roots (first level only). A stack folder
// that is a symlink must still resolve inside its root.
func Discover(roots []string) []model.Stack {
	seen := map[string]bool{}
	var out []model.Stack
	for _, root := range roots {
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			name := e.Name()
			if !nameRe.MatchString(name) || seen[name] {
				continue
			}
			dir := filepath.Join(root, name)
			real, err := filepath.EvalSymlinks(dir)
			if err != nil || !strings.HasPrefix(real, realRoot+string(os.PathSeparator)) {
				continue
			}
			fi, err := os.Stat(real)
			if err != nil || !fi.IsDir() {
				continue
			}
			for _, f := range composeFiles {
				if st, err := os.Stat(filepath.Join(real, f)); err == nil && st.Mode().IsRegular() {
					out = append(out, model.Stack{Name: name, Dir: real, File: f, Containers: []model.Container{}})
					seen[name] = true
					break
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Find returns the stack with that name (re-discovered, never trusted from the caller).
func Find(roots []string, name string) (model.Stack, error) {
	if !nameRe.MatchString(name) {
		return model.Stack{}, model.Errorf(model.KindInvalid, "invalid stack name")
	}
	for _, s := range Discover(roots) {
		if s.Name == name {
			return s, nil
		}
	}
	return model.Stack{}, model.Errorf(model.KindNotFound, "stack %q not found", name)
}

// composeCmd prefers the docker compose plugin and falls back to docker-compose.
func composeCmd() []string {
	if exec.Command("docker", "compose", "version").Run() == nil {
		return []string{"docker", "compose"}
	}
	if p, err := exec.LookPath("docker-compose"); err == nil {
		return []string{p}
	}
	return []string{"docker", "compose"}
}

// Actions on stacks.
var Actions = map[string]bool{"up": true, "down": true, "restart": true, "update": true}

// Commands returns the argument lists for an action (for tests and the job).
func Commands(base []string, s model.Stack, action string) [][]string {
	c := func(args ...string) []string {
		return append(append(append([]string{}, base...), "-f", filepath.Join(s.Dir, s.File), "--project-directory", s.Dir), args...)
	}
	switch action {
	case "up":
		return [][]string{c("up", "-d")}
	case "down":
		return [][]string{c("down")}
	case "restart":
		return [][]string{c("restart")}
	case "update":
		return [][]string{c("pull", "--quiet"), c("up", "-d")}
	}
	return nil
}

// Runner builds the background job for an action.
func Runner(s model.Stack, action string) (jobs.Runner, error) {
	if !Actions[action] {
		return nil, model.Errorf(model.KindInvalid, "unknown stack action %q", action)
	}
	var rs []jobs.Runner
	for _, argv := range Commands(composeCmd(), s, action) {
		r := jobs.Exec(s.Dir, sysexec.Env, argv...)
		if argv[len(argv)-2] == "pull" { // quiet pull: one progress line every 10 s instead of per-layer output
			r = jobs.WithProgress(r, 10*time.Second, "Images werden geladen / pulling images")
		}
		rs = append(rs, r)
	}
	return jobs.Sequence(rs...), nil
}

// Attach groups containers into stacks by their compose working directory
// (falling back to the project name).
func Attach(st []model.Stack, cts []model.Container) ([]model.Stack, []model.Container) {
	var loose []model.Container
	for _, c := range cts {
		placed := false
		// Compose records the folder as it was called (/volume1/docker/x), Discover resolves
		// symbolic links (/srv/dev-disk-by-uuid-…/docker/x): compare the resolved path as well
		wd := c.WorkDir
		if wd != "" {
			if real, err := filepath.EvalSymlinks(wd); err == nil {
				wd = real
			}
		}
		for i := range st {
			if (c.WorkDir != "" && (c.WorkDir == st[i].Dir || wd == st[i].Dir)) || (c.WorkDir == "" && c.Project != "" && strings.EqualFold(c.Project, st[i].Name)) {
				st[i].Containers = append(st[i].Containers, c)
				if c.State == "running" {
					st[i].Running++
				}
				placed = true
				break
			}
		}
		if !placed {
			loose = append(loose, c)
		}
	}
	return st, loose
}

// ComposeCmd returns the compose command ("docker compose" or docker-compose).
func ComposeCmd() []string { return composeCmd() }

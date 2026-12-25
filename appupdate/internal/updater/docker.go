package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
)

// Exec runs a command and returns its standard output (replaceable in tests).
type Exec func(ctx context.Context, argv ...string) ([]byte, error)

// RealExec runs the command; the error carries the end of standard error.
func RealExec(ctx context.Context, argv ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		lines := strings.Split(strings.TrimSpace(errb.String()), "\n")
		if len(lines) > 5 {
			lines = lines[len(lines)-5:]
		}
		return out.Bytes(), fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, strings.Join(lines, " | "))
	}
	return out.Bytes(), nil
}

// Mount of a container.
type Mount struct {
	Type, Name, Source, Destination string
	RW                              bool
}

// Container is the part of "docker inspect" that is needed.
type Container struct {
	ID           string `json:"Id"`
	Name         string
	Image        string // image ID
	RestartCount int
	Config       struct {
		Image  string
		Labels map[string]string
	}
	State struct {
		Status     string
		ExitCode   int
		Restarting bool
		Health     *struct{ Status string }
	}
	HostConfig struct {
		RestartPolicy struct{ Name string }
	}
	Mounts []Mount
}

func (c Container) label(k string) string { return c.Config.Labels["com.docker.compose."+k] }

// Service is the compose service of the container.
func (c Container) Service() string { return c.label("service") }

// Project is the compose project of the container.
func (c Container) Project() string { return c.label("project") }

func (c Container) health() string {
	if c.State.Health == nil {
		return ""
	}
	return c.State.Health.Status
}

// Image is the part of "docker image inspect" that is needed.
type Image struct {
	ID          string `json:"Id"`
	RepoDigests []string
	Created     string
	Config      struct{ Env []string }
}

func (d *Updater) docker(ctx context.Context, args ...string) ([]byte, error) {
	return d.Exec(ctx, append([]string{"docker"}, args...)...)
}

// containers lists all containers, or those of one compose project.
func (d *Updater) containers(ctx context.Context, project string) ([]Container, error) {
	args := []string{"ps", "-aq", "--no-trunc"}
	if project != "" {
		args = append(args, "--filter", "label=com.docker.compose.project="+project)
	}
	out, err := d.docker(ctx, args...)
	if err != nil {
		return nil, err
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return nil, nil
	}
	out, err = d.docker(ctx, append([]string{"inspect", "--type", "container"}, ids...)...)
	if err != nil {
		return nil, err
	}
	var all, cs []Container
	if err := json.Unmarshal(out, &all); err != nil {
		return nil, fmt.Errorf("docker inspect: %w", err)
	}
	for _, c := range all {
		if c.label("oneoff") != "True" {
			cs = append(cs, c)
		}
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	return cs, nil
}

func (d *Updater) image(ctx context.Context, ref string) (Image, error) {
	out, err := d.docker(ctx, "image", "inspect", ref)
	if err != nil {
		return Image{}, err
	}
	var l []Image
	if err := json.Unmarshal(out, &l); err != nil || len(l) != 1 {
		return Image{}, errors.New("docker image inspect: unexpected answer")
	}
	return l[0], nil
}

// ComposeSpec is the compose command of one project.
type ComposeSpec struct {
	Name    string   `json:"name"`
	Folder  string   `json:"folder"`
	Files   []string `json:"files"`
	EnvFile string   `json:"env_file,omitempty"`
}

func (s ComposeSpec) args(args ...string) []string {
	a := []string{"compose", "-p", s.Name, "--project-directory", s.Folder}
	for _, f := range s.Files {
		a = append(a, "-f", f)
	}
	if s.EnvFile != "" {
		a = append(a, "--env-file", s.EnvFile)
	}
	return append(a, args...)
}

func (d *Updater) compose(ctx context.Context, s ComposeSpec, args ...string) ([]byte, error) {
	return d.docker(ctx, s.args(args...)...)
}

type serviceDef struct {
	Image string
	Build any
}

// services reads the resolved compose configuration. The output contains
// secrets and is never logged.
func (d *Updater) services(ctx context.Context, s ComposeSpec) (map[string]serviceDef, error) {
	out, err := d.compose(ctx, s, "config", "--format", "json")
	if err != nil {
		return nil, err
	}
	var c struct{ Services map[string]serviceDef }
	if err := json.Unmarshal(out, &c); err != nil {
		return nil, fmt.Errorf("compose config: %w", err)
	}
	return c.Services, nil
}

// Package updates counts pending apt upgrades (simulation only, never
// installs anything) and summarises the last unattended-upgrades run.
package updates

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"nasportal/internal/model"
)

// Status collects everything for /api/updates.
func Status(ctx context.Context, unattendedLog string) model.Updates {
	u := model.Updates{CheckedAt: time.Now().Unix(), Packages: []model.Package{}}
	out, err := simulate(ctx)
	if err != nil {
		u.Error = err.Error()
	} else {
		u.Available = true
		u.Packages = ParseSimulate(out)
		u.Count = len(u.Packages)
		for _, p := range u.Packages {
			if p.Security {
				u.Security++
			}
		}
	}
	if b, err := os.ReadFile(unattendedLog); err == nil {
		un := ParseUnattendedLog(b)
		u.Unattended = &un
	}
	if _, err := os.Stat("/run/reboot-required"); err == nil {
		u.RebootRequired = true
		if b, err := os.ReadFile("/run/reboot-required.pkgs"); err == nil {
			u.RebootPackages = strings.Fields(string(b))
		}
	}
	return u
}

func simulate(ctx context.Context) ([]byte, error) {
	if _, err := exec.LookPath("apt-get"); err != nil {
		return nil, model.Errorf(model.KindUnavailable, "apt-get not found")
	}
	ctx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	// -s: simulate only. Empty pkgcache settings keep apt from writing its
	// binary caches, so this also works with a read-only /var/cache.
	cmd := exec.CommandContext(ctx, "apt-get", "-s", "-q", "-o", "Debug::NoLocking=1",
		"-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "dist-upgrade")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"}
	out, err := cmd.Output()
	if err != nil {
		return nil, model.Errorf(model.KindInternal, "apt-get -s failed: %v", err)
	}
	return out, nil
}

// Inst libssl3t64 [3.5.1-1] (3.5.1-1+deb13u1 Debian-Security:13/stable-security [amd64])
var instRe = regexp.MustCompile(`^Inst (\S+)(?: \[([^\]]+)\])? \((\S+) ([^\[]*?)\s*(?:\[[^\]]*\])?\)`)

// ParseSimulate reads `apt-get -s dist-upgrade` output.
func ParseSimulate(out []byte) []model.Package {
	pkgs := []model.Package{}
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		m := instRe.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		p := model.Package{Name: m[1], From: m[2], To: m[3], Suite: strings.TrimSpace(m[4])}
		p.Security = strings.Contains(strings.ToLower(p.Suite), "security")
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// 2026-11-27 06:25:01,123 INFO Starting unattended upgrades script
var logLineRe = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}),\d+ (\w+) (.*)$`)

// ParseUnattendedLog returns the start time, a one-word result and the
// lines of the most recent run.
func ParseUnattendedLog(data []byte) model.Unattended {
	var u model.Unattended
	var run []string
	var start time.Time
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	for sc.Scan() {
		line := sc.Text()
		m := logLineRe.FindStringSubmatch(line)
		if m == nil {
			if len(run) > 0 && len(run) < 200 {
				run = append(run, line)
			}
			continue
		}
		if strings.HasPrefix(m[3], "Starting unattended upgrades script") {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local); err == nil {
				start = t
			}
			run = run[:0]
		}
		if len(run) < 200 {
			run = append(run, line)
		}
	}
	if start.IsZero() {
		return u
	}
	u.LastRun = start.Unix()
	u.Lines = append([]string(nil), run...)
	u.Result = "unknown"
	joined := strings.Join(run, "\n")
	switch {
	case strings.Contains(joined, " ERROR ") || strings.Contains(joined, "dpkg returned an error"):
		u.Result = "error"
	case strings.Contains(joined, "All upgrades installed"):
		u.Result = "installed"
	case strings.Contains(joined, "No packages found that can be upgraded unattended"):
		u.Result = "nothing"
	case strings.Contains(joined, "Packages that will be upgraded"):
		u.Result = "running"
	}
	return u
}

// Package system: automatic reboot time, timers ("Aufgaben"), power actions
// and the detached apt upgrade.
package system

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nasportal/internal/fsx"
	"nasportal/internal/model"
	"nasportal/internal/services"
	"nasportal/internal/sysexec"
)

var (
	timeRe       = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	rebootTimeRe = regexp.MustCompile(`(?m)^(\s*Unattended-Upgrade::Automatic-Reboot-Time\s+)"([^"]*)"\s*;`)
	rebootRe     = regexp.MustCompile(`(?m)^\s*Unattended-Upgrade::Automatic-Reboot\s+"([^"]*)"\s*;`)
)

// ReadReboot reads the unattended-upgrades reboot settings.
func ReadReboot(file string) model.RebootSettings {
	r := model.RebootSettings{File: file}
	b, err := os.ReadFile(file)
	if err != nil {
		r.Error = err.Error()
		return r
	}
	if m := rebootRe.FindSubmatch(b); m != nil {
		r.AutoRebootSet = true
		r.AutoReboot = strings.EqualFold(string(m[1]), "true")
	}
	if m := rebootTimeRe.FindSubmatch(b); m != nil {
		r.Time = string(m[2])
	}
	return r
}

// SetRebootTimeText changes (or adds) Automatic-Reboot-Time in the file text.
func SetRebootTimeText(text, hhmm string) string {
	if rebootTimeRe.MatchString(text) {
		return rebootTimeRe.ReplaceAllString(text, `${1}"`+hhmm+`";`)
	}
	return strings.TrimRight(text, "\n") + "\nUnattended-Upgrade::Automatic-Reboot-Time \"" + hhmm + "\";\n"
}

// SetRebootTime validates, backs up, writes and checks with apt-config.
func SetRebootTime(ctx context.Context, run sysexec.Cmd, file, backupDir, hhmm string) error {
	if !timeRe.MatchString(hhmm) {
		return model.Errorf(model.KindInvalid, "time must be HH:MM (00:00–23:59)")
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return model.Errorf(model.KindUnavailable, "cannot read %s: %v", file, err)
	}
	bs, err := fsx.NewBackupSet(backupDir, time.Now())
	if err != nil {
		return err
	}
	if _, err := bs.Save(file); err != nil {
		return err
	}
	if err := fsx.WriteFileAtomic(file, []byte(SetRebootTimeText(string(b), hhmm)), 0o644); err != nil {
		return err
	}
	out, err := run(ctx, "", "apt-config", "dump")
	if err != nil || !strings.Contains(out, `Unattended-Upgrade::Automatic-Reboot-Time "`+hhmm+`";`) {
		bs.Restore(file)
		if err == nil {
			err = fmt.Errorf("apt-config does not show the new value")
		}
		return model.Errorf(model.KindInvalid, "change rejected, file restored: %v", err)
	}
	return nil
}

// ---------------- tasks (systemd timers) ----------------

// Tasks reads the configured timers and their services (no root needed).
func Tasks(ctx context.Context, timers []string) ([]model.Task, error) {
	out := []model.Task{}
	if len(timers) == 0 {
		return out, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	show := func(props string, units []string) []map[string]string {
		args := append([]string{"show", "--no-pager", "--timestamp=unix", "-p", props, "--"}, units...)
		c := exec.CommandContext(ctx, "systemctl", args...)
		c.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin"}
		b, _ := c.Output()
		var res []map[string]string
		for _, block := range strings.Split(strings.TrimSpace(string(b)), "\n\n") {
			m := map[string]string{}
			for _, l := range strings.Split(block, "\n") {
				if k, v, ok := strings.Cut(l, "="); ok {
					m[k] = v
				}
			}
			res = append(res, m)
		}
		return res
	}
	tb := show("Id,Description,LoadState,ActiveState,UnitFileState,LastTriggerUSec,NextElapseUSecRealtime,Unit", timers)
	if len(tb) != len(timers) {
		return nil, model.Errorf(model.KindUnavailable, "systemctl did not answer")
	}
	var svcs []string
	for i, t := range timers {
		m := tb[i]
		task := model.Task{Timer: t, Unit: m["Unit"], Description: m["Description"], Found: m["LoadState"] == "loaded",
			Enabled: m["UnitFileState"], Active: m["ActiveState"]}
		task.Last = services.ParseTimer(t, "LastTriggerUSec="+m["LastTriggerUSec"]).Last
		task.Next = services.ParseTimer(t, "NextElapseUSecRealtime="+m["NextElapseUSecRealtime"]).Next
		out = append(out, task)
		if task.Unit != "" {
			svcs = append(svcs, task.Unit)
		}
	}
	if len(svcs) > 0 {
		sb := show("Id,Description,ActiveState,Result,ExecMainStatus", svcs)
		byID := map[string]map[string]string{}
		for _, m := range sb {
			byID[m["Id"]] = m
		}
		for i := range out {
			if m, ok := byID[out[i].Unit]; ok {
				out[i].Result = m["Result"]
				out[i].ExitStatus, _ = strconv.Atoi(m["ExecMainStatus"])
				out[i].Running = m["ActiveState"] == "activating" || m["ActiveState"] == "active"
				if out[i].Description == "" {
					out[i].Description = m["Description"]
				}
			}
		}
	}
	return out, nil
}

// TaskAction runs, enables or disables one of the configured timers.
func TaskAction(ctx context.Context, run sysexec.Cmd, timers []string, timer, action string) error {
	ok := false
	for _, t := range timers {
		if t == timer {
			ok = true
		}
	}
	if !ok || !strings.HasSuffix(timer, ".timer") {
		return model.Errorf(model.KindInvalid, "%q is not in [tasks].timers", timer)
	}
	switch action {
	case "run":
		unit, err := run(ctx, "", "systemctl", "show", "-p", "Unit", "--value", "--", timer)
		unit = strings.TrimSpace(unit)
		if err != nil || unit == "" || strings.ContainsAny(unit, " /\n") {
			return model.Errorf(model.KindUnavailable, "cannot find the service of %s", timer)
		}
		_, err = run(ctx, "", "systemctl", "start", "--no-block", "--", unit)
		return err
	case "enable":
		_, err := run(ctx, "", "systemctl", "enable", "--now", "--", timer)
		return err
	case "disable":
		_, err := run(ctx, "", "systemctl", "disable", "--now", "--", timer)
		return err
	}
	return model.Errorf(model.KindInvalid, "unknown action %q", action)
}

// ---------------- power ----------------

// Power schedules reboot or poweroff a few seconds later, so the answer
// still reaches the browser.
func Power(action string, run sysexec.Cmd) error {
	if action != "reboot" && action != "poweroff" {
		return model.Errorf(model.KindInvalid, "unknown action %q", action)
	}
	time.AfterFunc(3*time.Second, func() {
		run(context.Background(), "", "systemctl", action)
	})
	return nil
}

// ---------------- apt upgrade ----------------

// UpgradeArgs are the apt steps run by `nasportal run-upgrade`.
var UpgradeArgs = [][]string{
	{"apt-get", "-q", "-o", "DPkg::Lock::Timeout=300", "update"},
	{"apt-get", "-q", "-y", "-o", "DPkg::Lock::Timeout=300", "-o", "Dpkg::Options::=--force-confdef",
		"-o", "Dpkg::Options::=--force-confold", "dist-upgrade"},
}

// RunUpgrade is executed inside the transient systemd unit (outside the
// helper's sandbox, so that maintainer scripts work) and writes its exit code.
func RunUpgrade(exitFile string) int {
	code := 0
	for _, a := range UpgradeArgs {
		fmt.Printf("$ %s\n", strings.Join(a, " "))
		c := exec.Command(a[0], a[1:]...)
		c.Env = []string{"LC_ALL=C.UTF-8", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "DEBIAN_FRONTEND=noninteractive",
			"APT_LISTCHANGES_FRONTEND=none"}
		c.Stdout, c.Stderr = os.Stdout, os.Stdout
		if err := c.Run(); err != nil {
			fmt.Printf("!! %v\n", err)
			code = 1
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			}
			break
		}
	}
	if exitFile != "" {
		os.WriteFile(exitFile, []byte(strconv.Itoa(code)+"\n"), 0o644)
	}
	return code
}

// UpgradeRunner starts `nasportal run-upgrade` as a transient systemd unit
// and follows its log file. apt keeps running even if the portal restarts.
func UpgradeRunner(self, logDir, id string) func(ctx context.Context, emit func(string)) error {
	return func(ctx context.Context, emit func(string)) error {
		if err := os.MkdirAll(logDir, 0o750); err != nil {
			return err
		}
		logf := filepath.Join(logDir, id+".apt.log")
		exitf := filepath.Join(logDir, id+".exit")
		unit := "nasportal-upgrade-" + strings.ReplaceAll(id, "_", "-")
		args := []string{"--unit=" + unit, "--description=nasportal: apt upgrade", "--collect",
			"--property=StandardOutput=append:" + logf, "--property=StandardError=append:" + logf,
			"--", self, "run-upgrade", "--exit-file", exitf}
		emit("$ systemd-run " + strings.Join(args, " "))
		if out, err := sysexec.Run(ctx, "", "systemd-run", args...); err != nil {
			return fmt.Errorf("systemd-run: %s", out)
		}
		var off int64
		for {
			f, err := os.Open(logf)
			if err == nil {
				f.Seek(off, 0)
				buf := make([]byte, 64*1024)
				n, _ := f.Read(buf)
				f.Close()
				if n > 0 {
					chunk := string(buf[:n])
					last := strings.LastIndexByte(chunk, '\n')
					if last >= 0 {
						for _, l := range strings.Split(chunk[:last], "\n") {
							emit(l)
						}
						off += int64(last + 1)
					}
				}
			}
			if b, err := os.ReadFile(exitf); err == nil {
				// drain the rest
				if f, err := os.Open(logf); err == nil {
					f.Seek(off, 0)
					rest := make([]byte, 1<<20)
					n, _ := f.Read(rest)
					f.Close()
					for _, l := range strings.Split(strings.TrimRight(string(rest[:n]), "\n"), "\n") {
						if l != "" {
							emit(l)
						}
					}
				}
				if code := strings.TrimSpace(string(b)); code != "0" {
					return fmt.Errorf("apt-get exited with %s", code)
				}
				return nil
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
}

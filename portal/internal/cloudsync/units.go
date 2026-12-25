package cloudsync

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Why systemd units and not a scheduler inside the helper: a timer survives restarts and reboots, spreads the
// start, and the run gets unit resource limits for free. The unit holds no command line: it starts
// `nasportal cloudsync run <job>`, which builds the rclone call from the stored job and re-checks first.

func unitName(job string) string    { return UnitPrefix + "@" + job + ".service" }
func timerName(job string) string   { return UnitPrefix + "@" + job + ".timer" }
func dryUnitName(job string) string { return UnitPrefix + "-dry-" + job + ".service" }
func (s *Service) unitDir() string  { return "etc/systemd/system" }
func (s *Service) templatePath() string {
	return s.p(filepath.Join(s.unitDir(), UnitPrefix+"@.service"))
}
func (s *Service) timerPath(job string) string {
	return s.p(filepath.Join(s.unitDir(), timerName(job)))
}
func (s *Service) dropinPath(job string) string {
	return s.p(filepath.Join(s.unitDir(), unitName(job)+".d", "10-job.conf"))
}

// escPath writes a path for a unit file or a -p property (spaces as \x20).
func escPath(p string) string {
	return strings.NewReplacer(" ", `\x20`, "%", "%%").Replace(p)
}

func (s *Service) configArg() string {
	if s.ConfigPath != "" {
		return s.ConfigPath
	}
	return "/etc/nasportal/config.toml"
}

// commonProps are the limits and the sandbox of every run (template and transient unit alike).
func (s *Service) commonProps() []string {
	return []string{
		"Nice=10",
		"IOSchedulingClass=idle",
		"CPUQuota=60%",
		"MemoryMax=1G",
		"NoNewPrivileges=yes",
		"PrivateTmp=yes",
		"ProtectSystem=strict",
		"ProtectHome=yes",
		"ProtectKernelTunables=yes",
		"ProtectKernelModules=yes",
		"ProtectKernelLogs=yes",
		"ProtectControlGroups=yes",
		"ProtectClock=yes",
		"ProtectHostname=yes",
		"RestrictRealtime=yes",
		"LockPersonality=yes",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"SystemCallArchitectures=native",
		// state (records, logs, locks), the status file and rclone.conf (rclone renews OAuth tokens in it)
		"ReadWritePaths=" + escPath(s.dir()) + " /run/ananas /etc/ananas",
		"Environment=HOME=" + escPath(s.homeDir()),
	}
}

// jobProps are the paths of one job: the source is only read, the target of a download is the only other
// place that may be written.
func (s *Service) jobProps(j Job) []string {
	if j.Direction == DirDownload {
		return []string{"ReadWritePaths=" + escPath(j.Local)}
	}
	return []string{"ReadOnlyPaths=" + escPath(j.Local)}
}

func (s *Service) templateText() string {
	var b strings.Builder
	b.WriteString("# written by nasportal (cloud sync); do not edit, it is rewritten\n")
	b.WriteString("[Unit]\nDescription=Cloud sync job %i (nasportal)\nAfter=network-online.target local-fs.target\nWants=network-online.target\n")
	b.WriteString("ConditionPathExists=" + RcloneBin + "\n\n[Service]\nType=oneshot\n")
	fmt.Fprintf(&b, "ExecStart=%s cloudsync run %%i --config %s\n", SelfBin, s.configArg())
	b.WriteString("TimeoutStopSec=60\nKillMode=control-group\nUMask=0077\n")
	for _, p := range s.commonProps() {
		b.WriteString(p + "\n")
	}
	return b.String()
}

func (s *Service) dropinText(j Job) string {
	return "# written by nasportal (cloud sync); do not edit\n[Service]\n" + strings.Join(s.jobProps(j), "\n") + "\n"
}

func (s *Service) timerText(j Job) string {
	return fmt.Sprintf("# written by nasportal (cloud sync); do not edit\n[Unit]\nDescription=Cloud sync job %s\n\n[Timer]\nOnCalendar=%s\nRandomizedDelaySec=10min\nPersistent=true\n\n[Install]\nWantedBy=timers.target\n",
		j.Name, j.Schedule.OnCalendar())
}

// timerWanted: the timer exists and runs while the job has a schedule and may run (a mirror job only when armed).
func timerWanted(j Job) bool {
	return j.Schedule.OnCalendar() != "" && (j.Direction != DirMirror || j.Armed)
}

// syncUnits writes the template, the drop-in and the timer of a job and enables or disables the timer.
func (s *Service) syncUnits(ctx context.Context, j Job, emit func(string)) error {
	if err := writeAtomic(s.templatePath(), []byte(s.templateText()), 0o644); err != nil {
		return err
	}
	if err := writeAtomic(s.dropinPath(j.Name), []byte(s.dropinText(j)), 0o644); err != nil {
		return err
	}
	want := timerWanted(j)
	if want {
		if err := writeAtomic(s.timerPath(j.Name), []byte(s.timerText(j)), 0o644); err != nil {
			return err
		}
	}
	if s.Run == nil {
		return nil
	}
	if _, err := s.Run(ctx, "", "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed")
	}
	if want {
		if _, err := s.Run(ctx, "", "systemctl", "enable", "--now", timerName(j.Name)); err != nil {
			return fmt.Errorf("the timer could not be enabled")
		}
		emit("timer " + timerName(j.Name) + " enabled: " + j.Schedule.OnCalendar())
		return nil
	}
	if _, err := os.Stat(s.timerPath(j.Name)); err == nil {
		_, _ = s.Run(ctx, "", "systemctl", "disable", "--now", timerName(j.Name))
		_ = os.Remove(s.timerPath(j.Name))
		_, _ = s.Run(ctx, "", "systemctl", "daemon-reload")
		emit("timer " + timerName(j.Name) + " removed")
	}
	return nil
}

// removeUnits takes everything of a job away.
func (s *Service) removeUnits(ctx context.Context, name string, emit func(string)) {
	if s.Run != nil {
		_, _ = s.Run(ctx, "", "systemctl", "disable", "--now", timerName(name))
		_, _ = s.Run(ctx, "", "systemctl", "stop", unitName(name), dryUnitName(name))
		// an aborted run leaves the unit "failed"; with the job gone nobody would clear it
		_, _ = s.Run(ctx, "", "systemctl", "reset-failed", unitName(name), dryUnitName(name))
	}
	_ = os.Remove(s.timerPath(name))
	_ = os.RemoveAll(filepath.Dir(s.dropinPath(name)))
	if s.Run != nil {
		_, _ = s.Run(ctx, "", "systemctl", "daemon-reload")
	}
	emit("units of " + name + " removed")
}

// DryRunArgs is the systemd-run call that runs a dry run in a transient unit with the same limits.
func (s *Service) dryRunArgs(j Job) []string {
	a := []string{"--quiet", "--collect", "--unit=" + strings.TrimSuffix(dryUnitName(j.Name), ".service"),
		"--description=nasportal cloud sync dry run " + j.Name}
	for _, p := range append(s.commonProps(), s.jobProps(j)...) {
		a = append(a, "-p", p)
	}
	return append(a, "--", SelfBin, "cloudsync", "dry", j.Name, "--config", s.configArg())
}

package storage

import (
	"context"
	"strings"

	"nasportal/internal/model"
	"nasportal/internal/sysexec"
)

// ParseScrubStatus reads `btrfs scrub status <mount>`.
func ParseScrubStatus(mount, out string) model.ScrubStatus {
	s := model.ScrubStatus{Mount: mount}
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			if strings.Contains(l, "no stats available") {
				s.Status = "none"
			}
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "Status":
			s.Status = v
			s.Running = v == "running"
		case "Scrub started":
			s.Started = v
		case "Duration":
			s.Duration = v
		case "Bytes scrubbed":
			s.Progress = v
		case "Total to scrub":
			if s.Progress == "" {
				s.Progress = v
			}
		case "Error summary":
			s.Errors = v
		}
	}
	if strings.Contains(out, "no stats available") {
		s.Status = "none"
	}
	return s
}

// ScrubStatus queries the scrub state of a btrfs mount (needs root).
func ScrubStatus(ctx context.Context, run sysexec.Cmd, mount string) model.ScrubStatus {
	out, err := run(ctx, "", "btrfs", "scrub", "status", "--", mount)
	st := ParseScrubStatus(mount, out)
	if err != nil && st.Status == "" {
		st.Error = err.Error()
	}
	return st
}

// ScrubAction starts (in the kernel, background) or cancels a scrub.
func ScrubAction(ctx context.Context, run sysexec.Cmd, mount, action string) error {
	switch action {
	case "start":
		_, err := run(ctx, "", "btrfs", "scrub", "start", "--", mount)
		return err
	case "cancel":
		_, err := run(ctx, "", "btrfs", "scrub", "cancel", "--", mount)
		return err
	}
	return model.Errorf(model.KindInvalid, "unknown scrub action %q", action)
}

// SmartTest starts a short or long self test (the drive runs it by itself).
func SmartTest(ctx context.Context, run sysexec.Cmd, dev, kind string) error {
	if !ValidDevice(dev) {
		return model.Errorf(model.KindInvalid, "invalid device %q", dev)
	}
	if kind != "short" && kind != "long" {
		return model.Errorf(model.KindInvalid, "test must be short or long")
	}
	_, err := run(ctx, "", "smartctl", "-t", kind, dev)
	return err
}

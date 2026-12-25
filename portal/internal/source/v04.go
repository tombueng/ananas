package source

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"nasportal/internal/melder"
	"nasportal/internal/model"
	"nasportal/internal/sysinfo"
	"nasportal/internal/timeline"
)

// V04 groups further Source methods.
type V04 interface {
	// EventInput gathers the raw data of the event timeline.
	EventInput(ctx context.Context, since time.Time) timeline.Input
	// Melder reads the nasmelder status file.
	Melder(ctx context.Context) model.MelderStatus
	// SystemDetails returns static system data, DMI and the boot-attempt counter.
	SystemDetails(ctx context.Context, version string) model.SystemDetails
	// VNCDial opens a TCP connection to the loopback VNC server of a running
	// VM (the helper resolves and audits it).
	VNCDial(ctx context.Context, name string) (net.Conn, error)
}

// readAptHistory reads history.log and, if recent enough, history.log.1.gz.
func readAptHistory(path string, since time.Time) ([][]byte, []string) {
	if path == "" {
		return nil, nil
	}
	var out [][]byte
	var errs []string
	if b, err := os.ReadFile(path); err == nil {
		out = append(out, b)
	} else if !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, "apt: "+err.Error())
	}
	old := path + ".1.gz"
	if st, err := os.Stat(old); err == nil && st.ModTime().After(since) {
		if f, err := os.Open(old); err == nil {
			if zr, err := gzip.NewReader(f); err == nil {
				if b, err := io.ReadAll(io.LimitReader(zr, 32<<20)); err == nil {
					out = append(out, b)
				}
			}
			f.Close()
		}
	}
	return out, errs
}

func (l *Live) EventInput(ctx context.Context, since time.Time) timeline.Input {
	in := timeline.Input{Now: time.Now(), Since: since}
	in.Apt, in.Errors = readAptHistory(l.cfg.Events.AptHistory, since)
	sys, err := l.priv.SystemEvents(ctx, since.Unix())
	if err != nil {
		in.Errors = append(in.Errors, "system: "+err.Error())
	}
	in.System = sys
	in.Errors = append(in.Errors, sys.Errors...)
	in.BootAttempt = sysinfo.ReadBootAttempt(l.cfg.Events.BootAttempt)
	in.Snapshots = l.Snapshots(ctx)
	if a, err := l.priv.AuditTail(ctx, 5000); err == nil {
		in.Audit = a
	} else {
		in.Errors = append(in.Errors, "audit: "+err.Error())
	}
	in.Melder = l.Melder(ctx)
	in.ImageDetections = l.imageDetections()
	return in
}

func (l *Live) Melder(context.Context) model.MelderStatus {
	return melder.ReadStatus(l.cfg.Melder.Status, time.Now())
}

func (l *Live) SystemDetails(ctx context.Context, version string) model.SystemDetails {
	l.mu.Lock()
	dmi := l.dmi
	l.mu.Unlock()
	if dmi == nil {
		d, err := l.priv.SystemDMI(ctx)
		if err != nil {
			d = sysinfo.ReadDMI("/") // without the root-only serial number
		} else {
			l.mu.Lock()
			l.dmi = &d // DMI data never change while running
			l.mu.Unlock()
		}
		dmi = &d
	}
	return l.sys.Details(*dmi, sysinfo.ReadBootAttempt(l.cfg.Events.BootAttempt), l.cfg.Hardware.Model, version)
}

func (l *Live) VNCDial(ctx context.Context, name string) (net.Conn, error) {
	t, err := l.priv.VMDisplay(ctx, name)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(t.Host)
	if ip == nil || !ip.IsLoopback() {
		return nil, model.Errorf(model.KindDenied, "VNC address %s is not a loopback address", t.Host)
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(t.Port)))
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "VNC not reachable: %v", err)
	}
	return c, nil
}

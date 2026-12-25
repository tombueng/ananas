// Command nasmelder watches the health of a self-built NAS (SMART, fill
// level, Btrfs, systemd, snapshots, hardware, updates, containers, VMs,
// logins, certificates, backups), reports problems via ntfy and e-mail and
// writes the current state as JSON for the web interface (nasportal).
//
//	nasmelder run             service: check every interval, notify on changes
//	nasmelder check           check once, print the result, send nothing
//	nasmelder test-ntfy       send a test message via ntfy
//	nasmelder test-mail       send a test mail
//	nasmelder test-channel C  test one channel: ntfy, mail, webhook, syslog
//	nasmelder example-config  print the commented example configuration
//	nasmelder version
//
// Copyright (C) 2026 nasmelder contributors. License: GPL-3.0-or-later.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"nasmelder/internal/check"
	"nasmelder/internal/config"
	"nasmelder/internal/engine"
	"nasmelder/internal/model"
	"nasmelder/internal/notify"
	"nasmelder/internal/state"
	"nasmelder/internal/sys"
)

var version = "0.3.16"

// Exit codes of `nasmelder check` (compatible with Nagios plugins).
const (
	exitOK       = 0
	exitWarn     = 1
	exitCritical = 2
	exitError    = 3
)

const usageText = `nasmelder - status monitoring and notifications for the NAS

Usage: nasmelder [--config FILE] COMMAND [options]

Commands:
  run              service: checks every <interval>, reports changes via ntfy/mail,
                   writes the state to status_file
      --once       a single pass only
  check            check once, print the result, send and store nothing
      --json       result as JSON
      -v           show the details even for OK
  test-ntfy        send a test message via ntfy
  test-mail        send a test mail
  test-channel NAME  send a test message via one channel (ntfy, mail, webhook, syslog)
  example-config   print the commented example configuration
  version          print the version

Options for all commands:
  --config FILE    configuration (default /etc/nasmelder/config.toml)
  --testdata DIR   (run, check) recorded test data instead of the real system
  --debug          (run, check) print diagnostic messages (e.g. skipped devices)

Exit code of check: 0 = OK/info, 1 = warning, 2 = critical, 3 = error.
`

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

type options struct {
	config   string
	explicit bool // --config was given
	testdata string
	json     bool
	verbose  bool
	once     bool
	debug    bool
}

func newFlagSet(name string, o *options, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }
	fs.Func("config", "Konfigurationsdatei", func(s string) error { o.config, o.explicit = s, true; return nil })
	fs.Func("c", "Konfigurationsdatei", func(s string) error { o.config, o.explicit = s, true; return nil })
	fs.StringVar(&o.testdata, "testdata", "", "Testdaten-Verzeichnis")
	fs.BoolVar(&o.json, "json", false, "JSON-Ausgabe")
	fs.BoolVar(&o.verbose, "v", false, "verbose")
	fs.BoolVar(&o.once, "once", false, "nur ein Durchlauf")
	fs.BoolVar(&o.debug, "debug", false, "print diagnostic messages of the checks")
	return fs
}

func realMain(args []string, stdout, stderr io.Writer) int {
	o := &options{config: config.DefaultPath}
	global := newFlagSet("nasmelder", o, stderr)
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitError
	}
	rest := global.Args()
	if len(rest) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitError
	}
	cmd := rest[0]
	sub := newFlagSet(cmd, o, stderr)
	if err := sub.Parse(rest[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitError
	}
	if cmd == "test-channel" {
		if sub.NArg() != 1 {
			fmt.Fprintf(stderr, "nasmelder: test-channel needs one channel name (ntfy, mail, webhook, syslog)\n")
			return exitError
		}
	} else if sub.NArg() > 0 {
		fmt.Fprintf(stderr, "nasmelder: unexpected argument %q\n", sub.Arg(0))
		return exitError
	}

	switch cmd {
	case "run":
		return cmdRun(o, stderr)
	case "check":
		return cmdCheck(o, stdout, stderr)
	case "test-ntfy":
		return cmdTest(o, "ntfy", stdout, stderr)
	case "test-mail":
		return cmdTest(o, "mail", stdout, stderr)
	case "test-channel":
		return cmdTest(o, sub.Arg(0), stdout, stderr)
	case "example-config":
		fmt.Fprint(stdout, config.Example)
		return exitOK
	case "version", "--version":
		fmt.Fprintf(stdout, "nasmelder %s (%s, %s/%s), Lizenz GPL-3.0-or-later\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return exitOK
	case "help":
		fmt.Fprint(stdout, usageText)
		return exitOK
	}
	fmt.Fprintf(stderr, "nasmelder: unknown command %q\n\n%s", cmd, usageText)
	return exitError
}

// loadConfig reads the configuration. Without --config a missing default
// file means built-in defaults (handy for a first `nasmelder check`).
func loadConfig(o *options, stderr io.Writer) (config.Config, error) {
	cfg, err := config.Load(o.config)
	if err != nil && !o.explicit && errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "Note: %s is missing, defaults apply (see \"nasmelder example-config\").\n", o.config)
		return config.Defaults(), nil
	}
	return cfg, err
}

// system returns the real machine or the recorded test data.
func system(o *options, cfg *config.Config) (sys.System, error) {
	if o.testdata != "" {
		return sys.LoadFake(o.testdata)
	}
	// "systemd-run --scope" needs root and a running systemd.
	r := sys.Real{}
	if len(cfg.Isolate) > 0 && os.Geteuid() == 0 {
		if _, err := exec.LookPath("systemd-run"); err == nil {
			if st, err := os.Stat("/run/systemd/system"); err == nil && st.IsDir() {
				r.Isolate = map[string]bool{}
				for _, p := range cfg.Isolate {
					r.Isolate[p] = true
				}
			}
		}
	}
	return r, nil
}

func newLogger(stderr io.Writer) *log.Logger {
	if os.Getenv("JOURNAL_STREAM") != "" { // journald adds timestamps itself
		return log.New(stderr, "", 0)
	}
	return log.New(stderr, "", log.LstdFlags)
}

func cmdRun(o *options, stderr io.Writer) int {
	lg := newLogger(stderr)
	// Keep the heap small: the service should stay well below 15 MB.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(12 << 20)

	cfg, err := loadConfig(o, stderr)
	if err != nil {
		lg.Printf("configuration: %v", err)
		return exitError
	}
	s, err := system(o, &cfg)
	if err != nil {
		lg.Printf("%v", err)
		return exitError
	}
	if err := os.MkdirAll(filepath.Dir(cfg.StateFile), 0o700); err != nil {
		lg.Printf("state directory: %v", err)
		return exitError
	}
	st, err := state.Load(cfg.StateFile)
	if err != nil {
		bad := cfg.StateFile + ".defekt"
		lg.Printf("%v - starting with empty state, old file: %s", err, bad)
		_ = os.Rename(cfg.StateFile, bad)
		st = state.New()
	}
	eng := engine.New(cfg, s, lg, st, version)
	if o.debug {
		eng.Debug = func(format string, a ...any) { lg.Printf("debug: "+format, a...) }
	}
	var names []string
	for _, c := range eng.Checks {
		names = append(names, c.Name())
	}
	var chans []string
	for _, c := range eng.Channels {
		chans = append(chans, c.Name())
	}
	if len(chans) == 0 {
		chans = []string{"none (log only)"}
	}
	lg.Printf("nasmelder %s: %d checks (%s), every %s, channels: %s", version, len(names), strings.Join(names, ", "),
		config.FormatDuration(cfg.Interval.D()), strings.Join(chans, ", "))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if o.once {
		if err := eng.Cycle(ctx); err != nil {
			lg.Printf("check cycle failed: %v", err)
			return exitError
		}
		return exitOK
	}
	reload := make(chan config.Config, 1)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	go func() {
		for range hup {
			nc, err := loadConfig(o, stderr)
			if err != nil {
				lg.Printf("reload rejected, old configuration stays: %v", err)
				continue
			}
			if _, err := system(o, &nc); err != nil {
				lg.Printf("reload rejected: %v", err)
				continue
			}
			select {
			case reload <- nc:
			default:
			}
		}
	}()
	eng.Loop(ctx, reload)
	lg.Printf("stopped")
	return exitOK
}

// checkOutput is the JSON form of `nasmelder check --json`.
type checkOutput struct {
	Host    string         `json:"host"`
	Time    time.Time      `json:"time"`
	Level   model.Level    `json:"level"`
	Results []model.Result `json:"results"`
}

func cmdCheck(o *options, stdout, stderr io.Writer) int {
	cfg, err := loadConfig(o, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "configuration: %v\n", err)
		return exitError
	}
	s, err := system(o, &cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitError
	}
	memory := map[string]json.RawMessage{}
	if o.testdata == "" {
		if st, err := state.Load(cfg.StateFile); err == nil {
			memory = st.Memory // e.g. the cached apt result
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if o.testdata == "" && os.Geteuid() != 0 && !o.json {
		fmt.Fprintln(stderr, "Note: without root, SMART, Btrfs and journal data are missing - better use \"sudo nasmelder check\".")
	}
	env := &check.Env{Sys: s, Now: s.Now(), Memory: memory}
	if o.debug {
		env.Debug = func(format string, a ...any) { fmt.Fprintf(stderr, "debug: "+format+"\n", a...) }
	}
	raw, _ := engine.RunChecks(ctx, check.FromConfig(cfg.Checks), env, cfg.CheckTimeout.D())
	var results []model.Result
	for _, r := range raw {
		if r.Keep && strings.HasSuffix(r.Key, "*") {
			continue
		}
		results = append(results, r)
	}
	worst := model.Worst(results)
	host := cfg.HostName()
	if o.json {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if results == nil {
			results = []model.Result{}
		}
		_ = enc.Encode(checkOutput{Host: host, Time: env.Now, Level: worst, Results: results})
	} else {
		printResults(stdout, host, env.Now, results, o.verbose, isTerminal(stdout))
	}
	switch worst {
	case model.Critical:
		return exitCritical
	case model.Warn:
		return exitWarn
	}
	return exitOK
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func printResults(w io.Writer, host string, now time.Time, results []model.Result, verbose, color bool) {
	paint := func(l model.Level, s string) string {
		if !color {
			return s
		}
		code := map[model.Level]string{model.OK: "32", model.Info: "36", model.Warn: "33", model.Critical: "1;31"}[l]
		return "\033[" + code + "m" + s + "\033[0m"
	}
	fmt.Fprintf(w, "nasmelder %s – %s, %s\n", version, host, now.Local().Format("02.01.2006 15:04:05"))
	counts := map[model.Level]int{}
	last := ""
	for _, r := range results {
		counts[r.Level]++
		if r.Check != last {
			last = r.Check
			label := check.Labels[r.Check]
			if label == "" {
				label = r.Check
			}
			fmt.Fprintf(w, "\n%s\n", label)
		}
		fmt.Fprintf(w, "  %s %s\n", paint(r.Level, fmt.Sprintf("%-9s", r.Level.German())), r.Title)
		if r.Level > model.OK || verbose {
			if r.Text != "" {
				fmt.Fprintf(w, "            %s\n", r.Text)
			}
			if r.Impact != "" {
				fmt.Fprintf(w, "            Warum wichtig: %s\n", r.Impact)
			}
			if r.Action != "" {
				fmt.Fprintf(w, "            Was tun: %s\n", r.Action)
			}
			if verbose {
				fmt.Fprintf(w, "            Schlüssel: %s\n", r.Key)
			}
		}
	}
	fmt.Fprintf(w, "\n%d Einträge: %d OK, %d Info, %d %s, %d kritisch\n", len(results),
		counts[model.OK], counts[model.Info], counts[model.Warn],
		map[bool]string{true: "Warnung", false: "Warnungen"}[counts[model.Warn] == 1], counts[model.Critical])
}

func cmdTest(o *options, channel string, stdout, stderr io.Writer) int {
	cfg, err := loadConfig(o, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "configuration: %v\n", err)
		return exitError
	}
	// Allow testing before the channel is switched on.
	var ch notify.Channel
	var on *bool
	switch channel {
	case "ntfy":
		on, ch = &cfg.Ntfy.Enabled, &notify.Ntfy{Cfg: cfg.Ntfy}
	case "mail":
		on, ch = &cfg.Mail.Enabled, &notify.Mail{Cfg: cfg.Mail}
	case "webhook":
		on, ch = &cfg.Webhook.Enabled, &notify.Webhook{Cfg: cfg.Webhook}
	case "syslog":
		on, ch = &cfg.Syslog.Enabled, &notify.Syslog{Cfg: cfg.Syslog}
	default:
		fmt.Fprintf(stderr, "nasmelder: unknown channel %q (ntfy, mail, webhook, syslog)\n", channel)
		return exitError
	}
	if !*on {
		fmt.Fprintf(stderr, "Note: [%s] enabled = false - the test runs anyway.\n", channel)
		*on = true
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "configuration incomplete:\n%v\n", err)
		return exitError
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	// The channel copies were taken before enabling; they do not depend on Enabled.
	if err := ch.Send(ctx, cfg.HostName(), notify.TestMessage(time.Now())); err != nil {
		fmt.Fprintf(stderr, "%s: sending failed: %v\n", channel, err)
		return exitError
	}
	switch channel {
	case "ntfy":
		fmt.Fprintf(stdout, "Test message sent to %s/%s.\n", strings.TrimRight(cfg.Ntfy.URL, "/"), cfg.Ntfy.Topic)
	case "mail":
		fmt.Fprintf(stdout, "Test mail sent to %s via %s:%d.\n", strings.Join(cfg.Mail.To, ", "), cfg.Mail.Host, cfg.Mail.Port)
	case "webhook":
		u, _ := url.Parse(cfg.Webhook.URL)
		fmt.Fprintf(stdout, "Test message posted to %s://%s/… .\n", u.Scheme, u.Host)
	case "syslog":
		fmt.Fprintln(stdout, "Test message written to the system log (journalctl -t "+cfg.Syslog.Tag+").")
	}
	return exitOK
}

package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/config"
	"nasportal/internal/power"
	"nasportal/internal/priv"
)

const powerUsage = `usage: nasportal power status [--json] [--config FILE]
       nasportal power apply <profile> [--trial]        (root)
       nasportal power revert|confirm|reset|restore     (root)
       nasportal power wol --set g|d                    (root)
       nasportal power wake <peer name | MAC> [broadcast]
       nasportal power sleep [--scheduled] [--mode suspend|poweroff] [--wake HH:MM | --wake-in MIN]
                             [--force] [--dry-run] [--settle SECONDS]   (root)
       nasportal power inhibit <name> <reason> -- <command> [args…]       (root)

  status    what the Energy page shows (reads only, never wakes a disk)
  apply     switch to a profile; with --trial it is taken back after [power] trial_minutes unless confirmed
  revert    take the last profile back; confirm keeps a trial; reset goes back to the values before any profile
  restore   run at boot (nasportal-power.service): applies the confirmed or default profile again
  wol       switch Wake-on-LAN of this device; wake sends a magic packet to a [[power.peers]] entry or a MAC
  sleep     check, program the RTC wake-up alarm, suspend or power off (started by the sleep timers)
  inhibit   runs a command and keeps the device awake while it runs

All changes need [power] enabled = true. Details: docs/admin/power.md`

// runPower is the command line of the energy control centre. The changes run
// here, as root outside the helper's sandbox; the helper starts them through
// systemd-run.
func runPower(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, powerUsage)
		return 2
	}
	sub, rest := args[0], args[1:]
	fl := flag.NewFlagSet("nasportal power "+sub, flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	asJSON := fl.Bool("json", false, "status as JSON")
	trial := fl.Bool("trial", false, "apply: take back unless confirmed")
	auto := fl.Bool("auto", false, "revert: started by the trial timer")
	set := fl.String("set", "", "wol: g or d")
	scheduled := fl.Bool("scheduled", false, "sleep: started by a timer (waits for blockers for defer_minutes)")
	mode := fl.String("mode", "", "sleep: suspend or poweroff")
	wake := fl.String("wake", "", "sleep: wake-up time HH:MM")
	wakeIn := fl.Int("wake-in", 0, "sleep: wake up in N minutes")
	force := fl.Bool("force", false, "sleep: ignore soft blockers")
	dry := fl.Bool("dry-run", false, "sleep: only check")
	settle := fl.Int("settle", 0, "sleep: seconds to wait before the command")
	var pos []string
	for len(rest) > 0 {
		if sub == "inhibit" && rest[0] == "--" {
			pos = append(pos, rest...)
			break
		}
		if err := fl.Parse(rest); err != nil {
			return 2
		}
		rest = fl.Args()
		if len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	_ = *auto
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	switch sub {
	case "status", "revert", "confirm", "reset", "restore", "sleep":
		if len(pos) != 0 {
			fmt.Fprintln(os.Stderr, powerUsage)
			return 2
		}
	case "apply":
		if len(pos) != 1 {
			fmt.Fprintln(os.Stderr, powerUsage)
			return 2
		}
	case "wol":
		if *set == "" && len(pos) == 0 {
			fmt.Fprintln(os.Stderr, powerUsage)
			return 2
		}
	case "wake":
		if len(pos) < 1 || len(pos) > 2 {
			fmt.Fprintln(os.Stderr, powerUsage)
			return 2
		}
	case "inhibit":
		if len(pos) < 4 || pos[2] != "--" {
			fmt.Fprintln(os.Stderr, powerUsage)
			return 2
		}
	default:
		fmt.Fprintln(os.Stderr, powerUsage)
		return 2
	}
	if sub != "status" && sub != "wake" && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "needs root (sudo nasportal power …)")
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	d := priv.NewDirect(cfg)
	d.ConfigPath = *cfgPath
	e := d.LocalPowerEngine()
	e.NetPrime = 2 * time.Second

	switch sub {
	case "status":
		e.ReadOnly = true
		// two samples: the first only starts the counters
		e.Status(ctx)
		time.Sleep(2 * time.Second)
		e.Invalidate()
		st := e.Status(ctx)
		if *asJSON {
			b, _ := json.MarshalIndent(st, "", "  ")
			fmt.Println(string(b))
			return 0
		}
		printPowerStatus(st)
		return 0
	case "apply":
		if err := e.ApplyLocal(ctx, pos[0], *trial); err != nil {
			return fail(err)
		}
		fmt.Println("applied profile", pos[0])
	case "revert":
		if err := e.RevertLocal(ctx); err != nil {
			return fail(err)
		}
		fmt.Println("taken back")
	case "confirm":
		if err := e.ConfirmLocal(); err != nil {
			return fail(err)
		}
		fmt.Println("confirmed")
	case "reset":
		if err := e.ResetLocal(ctx); err != nil {
			return fail(err)
		}
		fmt.Println("all settings set back to the values before the first profile")
	case "restore":
		msg, err := e.RestoreLocal(ctx)
		if err != nil {
			return fail(err)
		}
		fmt.Println(msg)
	case "wol":
		if *set != "" {
			if err := e.SetWOLLocal(ctx, *set); err != nil {
				return fail(err)
			}
			fmt.Println("wake-on-lan set to", *set)
		}
	case "wake":
		var err error
		if strings.Contains(pos[0], ":") || strings.Contains(pos[0], "-") && len(pos[0]) == 17 {
			bc := ""
			if len(pos) == 2 {
				bc = pos[1]
			}
			err = e.WakeMAC(ctx, pos[0], bc)
		} else {
			err = e.WakePeer(ctx, pos[0])
		}
		if err != nil {
			return fail(err)
		}
		fmt.Println("magic packet sent")
	case "sleep":
		res := e.RunSleep(ctx, power.SleepOpts{Mode: *mode, Wake: *wake, WakeIn: *wakeIn, Force: *force, DryRun: *dry,
			Scheduled: *scheduled, Settle: time.Duration(*settle) * time.Second})
		for _, b := range res.Blockers {
			fmt.Printf("prevented by %s %s %s\n", b.Kind, b.Name, b.Reason)
		}
		fmt.Println("sleep:", res.Result, res.Detail)
		if res.Result == "error" || res.Result == "prevented" || (*dry && len(res.Blockers) > 0) {
			return 3
		}
	case "inhibit":
		return runInhibit(ctx, cfg, pos)
	}
	return 0
}

func printPowerStatus(st power.Status) {
	fmt.Printf("device %s, power control %v, sleep %v\n", st.Device, st.Enabled, st.SleepEnabled)
	fmt.Printf("measurement: %s, valid %v, window %.0f s, CPU %.0f %%\n", st.Measurement.Source, st.Measurement.Valid, st.Measurement.WindowSeconds, st.Measurement.CPUPercent)
	if st.Measurement.Source == "rapl" {
		fmt.Printf("  package %.2f W  core %.2f W  uncore %.2f W  dram %.2f W\n", st.Measurement.PackageWatts, st.Measurement.CoreWatts, st.Measurement.UncoreWatts, st.Measurement.DRAMWatts)
	}
	fmt.Printf("estimate whole device: %.1f W (%s, %s)\n", st.Estimate.TotalWatts, st.Estimate.Basis, st.Estimate.Accuracy)
	for _, p := range st.Estimate.Parts {
		fmt.Printf("  %-12s %6.2f W  %s\n", p.ID, p.Watts, p.Source)
	}
	fmt.Printf("cost: %.2f %s/day, %.2f %s/year at %.2f per kWh\n", st.Cost.PerDay, st.Cost.Currency, st.Cost.PerYear, st.Cost.Currency, st.Cost.PriceKWh)
	for _, d := range st.Disks {
		fmt.Printf("disk %s: %s %s (%s)\n", d.Name, d.State, d.Reason, d.Transport)
	}
	for _, c := range st.Consumers {
		fmt.Printf("consumer %-28s %5.1f %% CPU  %5.2f W\n", c.ID, c.CPUPercent, c.Watts)
	}
	for _, c := range st.Capabilities {
		fmt.Printf("knob %-16s supported=%v %s %s\n", c.Knob, c.Supported, c.Current, c.Reason)
	}
	fmt.Printf("sleep: can suspend %v, rtc wake %v, would sleep now %v\n", st.Sleep.CanSuspend, st.Sleep.RTCWake, st.Sleep.WouldSleep)
	for _, b := range st.Sleep.Blockers {
		fmt.Printf("  prevented by %s %s %s\n", b.Kind, b.Name, b.Reason)
	}
	fmt.Printf("wake-on-lan: %s supported %q now %q mac %s\n", st.WOL.Interface, st.WOL.Supported, st.WOL.Current, st.WOL.MAC)
}

// runInhibit keeps the device awake while a command runs: a file in the
// keep-awake directory names this process; the sleep checks honour it as long
// as the process lives.
func runInhibit(ctx context.Context, cfg config.Config, pos []string) int {
	name, reason, command := pos[0], pos[1], pos[3:]
	dir := cfg.Power.Sleep.KeepAwakeDir
	if dir == "" {
		fmt.Fprintln(os.Stderr, "[power.sleep] keep_awake_dir is empty")
		return 2
	}
	if !power.ValidKeepAwakeName(name) {
		fmt.Fprintln(os.Stderr, "name: letters, digits, . _ - only (at most 64)")
		return 2
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	file := filepath.Join(dir, name)
	body := "pid=" + strconv.Itoa(os.Getpid()) + "\nreason=" + strings.NewReplacer("\n", " ", "\r", " ").Replace(reason) + "\n"
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.Remove(file)
	c := exec.CommandContext(ctx, command[0], command[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := c.Run(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

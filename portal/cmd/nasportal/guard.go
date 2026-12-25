package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"nasportal/internal/config"
	"nasportal/internal/guard"
	"nasportal/internal/priv"
	"nasportal/internal/sysexec"
)

const guardUsage = `usage: nasportal guard status|preview|apply|confirm|revert|off|restore|scan [--config FILE]
       nasportal guard ban <address> [minutes] [--config FILE]
       nasportal guard unban <address> [--config FILE]

  status    state, bans and the last events
  preview   print the nft rules the stored state would load (nothing is loaded)
  apply     load the table and arm the automatic fall-back; confirm keeps it
  confirm   keep the loaded table (stops the fall-back timer)
  revert    back to the last confirmed state (also run by the fall-back timer)
  off       EMERGENCY: stop the timer and delete the nft table, stays off at boot
  restore   load the confirmed table (run at boot, no timer); nothing when off
  scan      read the failed sshd logins from the journal once (needs [guard] ssh)
  ban/unban by hand (the never_ban sources are refused)`

// runGuard is the command line of the firewall guard (docs/admin/firewall-guard.md). Root only.
func runGuard(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, guardUsage)
		return 2
	}
	sub, rest := args[0], args[1:]
	fl := flag.NewFlagSet("nasportal guard "+sub, flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	// flags may stand after the positional arguments
	var pos []string
	for len(rest) > 0 {
		if err := fl.Parse(rest); err != nil {
			return 2
		}
		rest = fl.Args()
		if len(rest) > 0 {
			pos, rest = append(pos, rest[0]), rest[1:]
		}
	}
	switch sub {
	case "status", "preview", "apply", "confirm", "revert", "off", "restore", "scan":
		if len(pos) != 0 {
			fmt.Fprintln(os.Stderr, guardUsage)
			return 2
		}
	case "ban":
		if len(pos) < 1 || len(pos) > 2 {
			fmt.Fprintln(os.Stderr, guardUsage)
			return 2
		}
	case "unban":
		if len(pos) != 1 {
			fmt.Fprintln(os.Stderr, guardUsage)
			return 2
		}
	default:
		fmt.Fprintln(os.Stderr, guardUsage)
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "needs root (sudo nasportal guard …)")
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		if sub != "off" {
			fmt.Fprintln(os.Stderr, "configuration:", err)
			return 2
		}
		// the emergency switch must work with a broken configuration, too
		fmt.Fprintln(os.Stderr, "configuration:", err, "– using the defaults for the table name and state folder")
		cfg = config.Defaults()
	}
	self, err := os.Executable()
	if err != nil {
		self = "/usr/bin/nasportal"
	}
	m := priv.GuardMgr(cfg, self, *cfgPath, sysexec.Run)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var st guard.Status
	switch sub {
	case "restore":
		did, err := m.Restore(ctx)
		if err != nil {
			return fail(err)
		}
		if did {
			fmt.Println("guard loaded")
		}
		return 0
	case "scan":
		n, err := m.ScanSSH(ctx)
		if err != nil {
			return fail(err)
		}
		fmt.Println("new bans:", n)
		return 0
	case "status", "preview":
		st, err = m.Status(ctx)
	case "apply":
		st, err = m.Apply(ctx, cfg.Guard.ConfirmSeconds, "cli")
	case "confirm":
		st, err = m.Confirm(ctx, "cli")
	case "revert":
		st, err = m.Revert(ctx, "cli")
	case "off":
		st, err = m.Off(ctx, "cli")
	case "ban":
		min := 60
		if len(pos) == 2 {
			if min, err = strconv.Atoi(pos[1]); err != nil {
				return fail(fmt.Errorf("minutes: %q is not a number", pos[1]))
			}
		}
		st, err = m.Ban(ctx, pos[0], min, "manual (cli)", "cli")
	case "unban":
		st, err = m.Unban(ctx, pos[0], "cli")
	}
	if err != nil {
		return fail(err)
	}
	if sub == "preview" {
		fmt.Print(st.Rules)
		return 0
	}
	fmt.Printf("enabled: %v loaded: %v pending: %v bans: %d\n", st.Enabled, st.Loaded, st.Pending, len(st.Bans))
	if sub == "status" {
		for _, b := range st.Bans {
			fmt.Printf("  %-40s %6ds  %s  %s\n", b.Addr, b.RemainingSeconds, b.Source, b.Reason)
		}
		for i := len(st.Events) - 1; i >= 0 && i >= len(st.Events)-10; i-- {
			e := st.Events[i]
			fmt.Printf("  %s %-8s %s %s %s\n", e.Time.Format("2006-01-02 15:04:05"), e.Kind, e.Addr, e.Source, e.Detail)
		}
	}
	return 0
}

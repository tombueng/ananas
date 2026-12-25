package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"nasportal/internal/catalog"
	"nasportal/internal/config"
	"nasportal/internal/priv"
)

// runKatalog is the command line of the app catalogue:
//
//	nasportal catalog postrun [--config FILE] [--local-off|--local-on] [--enforce] <app>
//	nasportal catalog postrun [--config FILE] --all
//	nasportal catalog status  [--config FILE] [<app>]
//	nasportal catalog backup-sync [--config FILE]
//
// backup-sync (re)writes <app>/.ananas-backup of every installed app from the
// catalogue templates: the recipe hw/sicherung/ananas-app-dump reads (dump
// command, exclusions). Quiet when nothing changes; idempotent.
//
// The old German names still work and say so on stderr: katalog, nachlauf,
// --alle, --lokal-aus, --lokal-an, --erzwingen.
//
// postrun runs the adaptation of an installed catalogue app (single
// sign-on with the portal, time zone, language, telemetry): after the start
// of an app and after every update. It is safe to run any time: what is
// already as wanted stays untouched, a failure never stops the app. As root
// only; the same steps the "Run customisation again" button runs.
func runCatalog(args []string) int {
	if len(args) == 0 || (args[0] != "postrun" && args[0] != "nachlauf" && args[0] != "status" && args[0] != "backup-sync") {
		fmt.Fprintln(os.Stderr, "usage: nasportal catalog postrun [--config FILE] [--local-off|--local-on] [--enforce] <app> | --all\n       nasportal catalog status [--config FILE] [<app>]\n       nasportal catalog backup-sync [--config FILE]")
		return 2
	}
	sub := args[0]
	if sub == "nachlauf" {
		deprecatedName("nachlauf", "postrun")
		sub = "postrun"
	}
	fl := flag.NewFlagSet("nasportal catalog "+sub, flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	var all, localOff, localOn, enforce bool
	fl.BoolVar(&all, "all", false, "adapt every installed app that has an adaptation")
	fl.BoolVar(&all, "alle", false, "old name of --all")
	fl.BoolVar(&localOff, "local-off", false, "switch local sign-in off (after single sign-on works); remembered")
	fl.BoolVar(&localOff, "lokal-aus", false, "old name of --local-off")
	fl.BoolVar(&localOn, "local-on", false, "switch local sign-in on again")
	fl.BoolVar(&localOn, "lokal-an", false, "old name of --local-on")
	fl.BoolVar(&enforce, "enforce", false, "accept what the adapter would otherwise refuse (see the text of the refusal)")
	fl.BoolVar(&enforce, "erzwingen", false, "old name of --enforce")
	if err := fl.Parse(args[1:]); err != nil {
		return 2
	}
	fl.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "alle":
			deprecatedName("--alle", "--all")
		case "lokal-aus":
			deprecatedName("--lokal-aus", "--local-off")
		case "lokal-an":
			deprecatedName("--lokal-an", "--local-on")
		case "erzwingen":
			deprecatedName("--erzwingen", "--enforce")
		}
	})
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "needs root (sudo nasportal catalog …)")
		return 2
	}
	d := priv.NewDirect(cfg)
	d.ConfigPath = *cfgPath
	m := d.CatalogManager()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	say := func(s string) { fmt.Println(s) }
	if sub == "backup-sync" {
		m.RecipeDir = "/var/lib/ananas/app-recipes"
		changed, err := m.SyncBackupSpecs()
		for _, id := range changed {
			fmt.Println("backup recipe updated:", id)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if sub == "status" {
		st := m.State(ctx)
		for _, a := range st.Apps {
			if !a.Installed || (fl.NArg() == 1 && fl.Arg(0) != a.ID) {
				continue
			}
			if a.Customization == nil {
				fmt.Printf("%-16s not customized yet (sso_support=%s)\n", a.ID, a.SSOSupport)
				continue
			}
			fmt.Printf("%-16s %-15s %s\n", a.ID, a.Customization.SSO, a.Customization.Text)
		}
		return 0
	}
	if all {
		if err := m.PostRunAll(ctx, say); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	if fl.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "app id or --all expected")
		return 2
	}
	o := catalog.PostRunOpts{Enforce: enforce}
	switch {
	case localOff && localOn:
		fmt.Fprintln(os.Stderr, "--local-off and --local-on exclude each other")
		return 2
	case localOff:
		t := true
		o.LocalOff = &t
	case localOn:
		f := false
		o.LocalOff = &f
	}
	st, err := m.PostRun(ctx, fl.Arg(0), o, say)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("Result: %s – %s\n", st.SSO, st.Text)
	if st.SSO == "active" || st.SSO == "incomplete" {
		fmt.Println("Note: the running portal picks up new login-service entries the next time the catalog page is opened (or: sudo systemctl restart nasportal).")
	}
	if st.SSO == "incomplete" {
		return 3 // the app runs; the adaptation is incomplete
	}
	return 0
}

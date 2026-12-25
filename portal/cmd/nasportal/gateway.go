package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"nasportal/internal/config"
	"nasportal/internal/priv"
)

// runGateway is the command line of the app gateway:
//
//	nasportal gateway apply  [--config FILE] <app>   put nginx (HTTPS, network filter, error pages) in front of an installed catalogue app
//	nasportal gateway remove [--config FILE] <app>   take it away again, the app goes back to its direct port
//	nasportal gateway status [--config FILE]         availability, certificates, services
//	nasportal gateway states [--config FILE]         probe all services and refresh the state of their error pages
//	nasportal gateway direct-block preview|apply|confirm|revert|restore [--config FILE]
//	                                                 nft rules that block direct access to VMs (switch per service, default off);
//	                                                 apply arms an automatic fall-back (revert) that confirm cancels;
//	                                                 restore loads the confirmed rules (boot); preview only prints
//
// apply moves the app's published web port to 127.0.0.1:<internal port>
// (web port + gateway.port_offset), waits until the app answers there, writes
// the nginx file, tests it (nginx -t) and reloads. When anything fails the
// app is put back on its direct port. Safe to run again. Root only.
func runGateway(args []string) int {
	if len(args) == 0 || (args[0] != "apply" && args[0] != "remove" && args[0] != "status" && args[0] != "states" && args[0] != "direct-block") {
		fmt.Fprintln(os.Stderr, "usage: nasportal gateway apply|remove [--config FILE] <app>\n       nasportal gateway status|states [--config FILE]\n       nasportal gateway direct-block preview|apply|confirm|revert|restore [--config FILE]")
		return 2
	}
	sub := args[0]
	action := ""
	if sub == "direct-block" {
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "direct-block: preview, apply, confirm, revert or restore expected")
			return 2
		}
		action, args = args[1], append([]string{args[0]}, args[2:]...)
	}
	fl := flag.NewFlagSet("nasportal gateway "+sub, flag.ContinueOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	if err := fl.Parse(args[1:]); err != nil {
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "needs root (sudo nasportal gateway …)")
		return 2
	}
	d := priv.NewDirect(cfg)
	d.ConfigPath = *cfgPath
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	say := func(s string) { fmt.Println(s) }
	if sub == "status" {
		st, err := d.GatewayState(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Printf("nginx: %v, valid certificates: %d, ok: %v %s\n", st.Availability.Nginx, st.Availability.Certificates, st.Availability.OK, st.Availability.Reason)
		for _, s := range st.Services {
			fmt.Printf("%-18s %-5s %-4s %s -> %s  active=%v\n", s.ID, s.Kind, s.Mode, s.URL, s.Target, s.Active)
		}
		return 0
	}
	if sub == "states" {
		got, err := d.GatewayManager().RefreshStates(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for id, st := range got {
			fmt.Printf("%-18s %s\n", id, st)
		}
		return 0
	}
	if sub == "direct-block" {
		if action == "restore" {
			if err := d.GatewayManager().DirectRestore(ctx); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
			return 0
		}
		st, err := d.GatewayDirect(ctx, action)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if action == "preview" {
			fmt.Print(st.Rules)
		}
		fmt.Printf("blocked: %v pending: %v loaded: %v %s\n", st.Blocked, st.Pending, st.Loaded, st.Deadline.Format("15:04:05"))
		return 0
	}
	if fl.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "app id expected")
		return 2
	}
	if sub == "apply" {
		err = d.GatewayApplyApp(ctx, fl.Arg(0), say)
	} else {
		_, err = d.GatewayRemove(ctx, fl.Arg(0))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

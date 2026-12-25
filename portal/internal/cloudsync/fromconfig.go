package cloudsync

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"nasportal/internal/config"
	"nasportal/internal/sysexec"
)

// FromConfig builds the service the way the helper and the runner use it.
func FromConfig(cfg config.Config) *Service {
	vol := cfg.Samba.Volume
	if vol == "" {
		vol = "/volume1"
	}
	return &Service{Root: "/", StateDir: cfg.Helper.StateDir, Run: sysexec.Run, Volume: vol, StatusFile: cfg.CloudSync.StatusFile}
}

// RunCLI is `nasportal cloudsync run|dry <job> [--config file]`, what the units call. It refuses to do anything
// while [cloudsync] enabled = false.
func RunCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 || (args[0] != "run" && args[0] != "dry") {
		fmt.Fprintln(stderr, "usage: nasportal cloudsync run|dry <job> [--config file]")
		return 2
	}
	mode, name := args[0], args[1]
	fl := flag.NewFlagSet("cloudsync", flag.ContinueOnError)
	fl.SetOutput(stderr)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	if err := fl.Parse(args[2:]); err != nil {
		return 2
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "configuration:", err)
		return 2
	}
	if !cfg.CloudSync.Enabled {
		fmt.Fprintln(stderr, "cloud sync is switched off ([cloudsync] enabled)")
		return 3
	}
	svc := FromConfig(cfg)
	svc.ConfigPath = *cfgPath
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := svc.Execute(ctx, name, map[string]string{"run": "run", "dry": "dry"}[mode], stdout); err != nil {
		fmt.Fprintln(stderr, "cloudsync:", err)
		return 1
	}
	_ = os.Stdout.Sync
	return 0
}

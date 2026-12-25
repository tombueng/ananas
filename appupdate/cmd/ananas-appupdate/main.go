// ananas-appupdate updates Docker Compose projects with a recovery point
// and automatic rollback.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"ananas-appupdate/internal/registry"
	"ananas-appupdate/internal/updater"
)

var version = "0.2.5"

const usage = `ananas-appupdate [-config FILE] <command>

  run [project...]     check and update according to the mode (default for the timer)
  check [project...]   only show what would happen; changes nothing
  resume               roll back an interrupted update
  status               show the last status file
  unlock <project>     allow a version again that was blocked after a failure
  version

Old names still work: lauf = run, pruefen = check, fortsetzen = resume, entsperren = unlock.
`

// legacyCommands maps the old German command names to the current ones.
var legacyCommands = map[string]string{"lauf": "run", "pruefen": "check", "fortsetzen": "resume", "entsperren": "unlock"}

func main() {
	cfgPath := flag.String("config", "/etc/ananas-appupdate/config.toml", "configuration file")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	cmd, args := flag.Arg(0), flag.Args()[1:]
	if n, ok := legacyCommands[cmd]; ok {
		fmt.Fprintf(os.Stderr, "ananas-appupdate: %q is now %q\n", cmd, n)
		cmd = n
	}
	if cmd == "version" {
		fmt.Println(version)
		return
	}
	cfg, err := updater.LoadConfig(*cfgPath)
	if err != nil {
		die(err)
	}
	for _, w := range cfg.Warnings {
		fmt.Fprintln(os.Stderr, "ananas-appupdate: warning:", w)
	}
	if cmd == "status" {
		b, err := os.ReadFile(cfg.StatusFile)
		if err != nil {
			die(err)
		}
		var v json.RawMessage = b
		os.Stdout.Write(v)
		return
	}
	platform := "linux/" + runtime.GOARCH
	if runtime.GOARCH == "arm" {
		platform = "linux/arm/v7"
	}
	u := &updater.Updater{Config: cfg, Exec: updater.RealExec, FS: updater.RealFS{}, Registry: &registry.Client{}, Platform: platform,
		Log: func(f string, a ...any) { fmt.Printf(f+"\n", a...) }}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	switch cmd {
	case "run", "check":
		u.DryRun = cmd == "check"
		if _, err := u.Run(ctx, args...); err != nil {
			die(err)
		}
	case "resume":
		if err := u.Resume(ctx); err != nil {
			die(err)
		}
	case "unlock":
		if len(args) != 1 {
			flag.Usage()
			os.Exit(2)
		}
		n, err := u.Unblock(args[0])
		if err != nil {
			die(err)
		}
		fmt.Printf("%d blocks lifted\n", n)
	default:
		flag.Usage()
		os.Exit(2)
	}
}

func die(err error) {
	fmt.Fprintln(os.Stderr, "ananas-appupdate:", err)
	os.Exit(1)
}

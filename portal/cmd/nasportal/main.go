// Command nasportal is the web portal for a Debian/OpenMediaVault NAS.
//
//	nasportal [--config FILE] [--mock]   web server (runs as user nasportal)
//	nasportal helper [--config FILE]     root helper (runs as root)
//	nasportal check-config [FILE]        validate a configuration file
//	nasportal selftest [--config FILE]   query all live data sources once and print JSON
//	nasportal run-upgrade --exit-file F  apt update + dist-upgrade (started by the helper via systemd-run)
//	nasportal oidc-client-secret [--config FILE] [--force] <id>   create an OIDC client secret
//	nasportal power status|apply|revert|confirm|reset|restore|wol|wake|sleep|inhibit   energy control centre
//	nasportal guard status|preview|apply|confirm|revert|off|restore|scan|ban|unban   firewall with automatic ban (guard off = emergency switch)
//	nasportal version
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"nasportal/internal/cloudsync"
	"nasportal/internal/sftp"
	"net"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/access"
	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/config"
	"nasportal/internal/files"
	"nasportal/internal/fsx"
	"nasportal/internal/hardware"
	"nasportal/internal/mock"
	"nasportal/internal/model"
	"nasportal/internal/netedit"
	"nasportal/internal/priv"
	"nasportal/internal/server"
	"nasportal/internal/source"
	"nasportal/internal/sysexec"
	"nasportal/internal/system"
	"nasportal/internal/tlsutil"
	"nasportal/internal/totp"
	"nasportal/internal/webauthn"
	"nasportal/web"
)

var version = "0.34.0"

func newLogger() *log.Logger {
	if os.Getenv("JOURNAL_STREAM") != "" { // journald adds timestamps itself
		return log.New(os.Stderr, "", 0)
	}
	return log.New(os.Stderr, "", log.LstdFlags)
}

func main() {
	if len(os.Args) > 1 {
		if n, ok := map[string]string{"datei": "file", "zugang-zuruecksetzen": "access-reset", "katalog": "catalog",
			"tunnel-vorbereiten": "tunnel-prepare"}[os.Args[1]]; ok {
			deprecatedName(os.Args[1], n)
		}
		switch os.Args[1] {
		case "helper":
			os.Exit(runHelper(os.Args[2:]))
		case "selftest":
			os.Exit(runSelftest(os.Args[2:]))
		case "file", "datei":
			// one file operation of the explorer, started by the helper as the logged-in user
			os.Exit(files.KindMain())
		case "run-upgrade":
			// started by the helper via systemd-run (see internal/system)
			exitFile := ""
			if len(os.Args) > 3 && os.Args[2] == "--exit-file" {
				exitFile = os.Args[3]
			}
			os.Exit(system.RunUpgrade(exitFile))
		case "version", "--version", "-v":
			fmt.Println("nasportal", version)
			return
		case "check-config":
			path := config.DefaultPath
			if len(os.Args) > 2 {
				path = os.Args[2]
			}
			c, err := config.Load(path)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			for _, w := range c.Warnings {
				fmt.Println("Warning:", w)
			}
			fmt.Println(path, "OK")
			return
		case "pam-token":
			// pam_exec (expose_authtok) for Cockpit: the "password" is a
			// portal token (aud=cockpit) for PAM_USER, see hw/ds218plus/debian/post-install/apps/cockpit-sso-einrichten.sh
			os.Exit(runPamToken(os.Args[2:]))
		case "example-config":
			os.Stdout.Write(config.Example())
			return
		case "totp-reset":
			os.Exit(runTOTPReset(os.Args[2:]))
		case "passkey-reset":
			os.Exit(runPasskeyReset(os.Args[2:]))
		case "oidc-client-secret":
			os.Exit(runOIDCSecret(os.Args[2:]))
		case "access-reset", "zugang-zuruecksetzen":
			// emergency way without the portal: the user may sign in from
			// every origin again (root only, audited)
			os.Exit(runAccessReset(os.Args[2:]))
		case "catalog", "katalog":
			// app catalogue: adaptation (single sign-on …) of installed apps, see docs/admin/katalog-anpassung.md
			os.Exit(runCatalog(os.Args[2:]))
		case "cloudsync":
			os.Exit(cloudsync.RunCLI(os.Args[2:], os.Stdout, os.Stderr))
		case "sftp":
			// ExecStartPre of ananas-sftp.service: checks the mounts of the device SFTP access again, see docs/admin/sftp.md
			os.Exit(sftp.RunCLI(os.Args[2:], os.Stdout, os.Stderr))
		case "gateway":
			// app gateway: nginx in front of catalogue apps, see docs/admin/gateway.md
			os.Exit(runGateway(os.Args[2:]))
		case "guard":
			// firewall with automatic ban, see docs/admin/firewall-guard.md; also the
			// target of the fall-back timer (guard revert) and of the boot unit (guard restore)
			os.Exit(runGuard(os.Args[2:]))
		case "power":
			// energy control centre, see docs/admin/power.md; also the target of the sleep timers,
			// of the boot unit (power restore) and of the units the helper starts for changes
			os.Exit(runPower(os.Args[2:]))
		case "tunnel-prepare", "tunnel-vorbereiten":
			// emergency way without the portal: prepare an older tunnel
			// firewall (empty chain + jump), root only, audited
			os.Exit(runTunnelPrepare(os.Args[2:]))
		case "tunnel-rollback":
			// started by the transient timer the helper arms when it changes
			// the tunnel exposure (see internal/tunnelzugang)
			os.Exit(runTunnelRollback(os.Args[2:]))
		case "net-rollback":
			// started by the transient timer the helper arms when applying a
			// network change (see internal/netedit). Everything it touches
			// comes from the configuration; the state file is checked.
			os.Exit(runNetRollback(os.Args[2:]))
		case "totp-code":
			// development aid (mock mode): current code of a base32 secret
			if len(os.Args) != 3 {
				fmt.Fprintln(os.Stderr, "usage: nasportal totp-code <base32 secret>")
				os.Exit(2)
			}
			secret, err := totp.DecodeSecret(os.Args[2])
			if err != nil {
				fmt.Fprintln(os.Stderr, "invalid secret:", err)
				os.Exit(2)
			}
			fmt.Println(totp.Code(secret, totp.Step(time.Now().Unix())))
			return
		}
	}
	os.Exit(runServer(os.Args[1:]))
}

func loadConfig(path string, mockMode bool) (config.Config, error) {
	if mockMode && path == "" {
		cfg, err := config.Parse(config.Example())
		cfg.Auth.Passkeys = true          // demo: register a passkey on https://localhost:5001
		cfg.Memory.Enabled = true         // demo: the memory page works against simulated values
		cfg.SFTP.Enabled = true           // demo: the SFTP access works against a small demo tree
		cfg.CloudSync.Enabled = true      // demo: cloud sync works against a fake rclone
		cfg.Logs.Manage = true            // demo: the log settings work against simulated values
		if len(cfg.Backup.Incoming) > 0 { // demo: neutral names instead of the real default site
			cfg.Backup.Incoming[0] = config.Incoming{Name: "Site B", Path: "/volume1/Backup-SiteB/kopia", Account: "siteb-backup"}
		}
		return cfg, err
	}
	if path == "" {
		path = config.DefaultPath
	}
	return config.Load(path)
}

// adaptHardware drops the built-in hardware defaults on a machine without that hardware.
func adaptHardware(cfg *config.Config) {
	if name, generic := hardware.Detect(cfg.Hardware.Model, cfg.Hardware.StateFile); generic {
		cfg.Hardware.Model, cfg.Hardware.StateFile = name, ""
	}
}

func runServer(args []string) int {
	fl := flag.NewFlagSet("nasportal", flag.ExitOnError)
	cfgPath := fl.String("config", "", "configuration file (default "+config.DefaultPath+")")
	mockMode := fl.Bool("mock", false, "simulate a DS218+ with fake data (development, demo)")
	stateDir := fl.String("state-dir", "", "override server.state_dir (certificate location)")
	httpAddr := fl.String("http", "", "override server.http listen address")
	httpsAddr := fl.String("https", "", "override server.https listen address (\"off\" disables HTTPS)")
	fl.Parse(args)
	lg := newLogger()

	// Small box, small footprint: collect garbage earlier than Go's default.
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(24 << 20)
	if ramMB() >= 4096 {
		// plenty of RAM: larger pictures for the thumbnails, a few more MB before the GC works hard
		files.LargeDevices()
		server.LargeDevices()
		debug.SetMemoryLimit(160 << 20)
	}

	cfg, err := loadConfig(*cfgPath, *mockMode)
	if err != nil {
		lg.Printf("configuration: %v", err)
		return 2
	}
	for _, w := range cfg.Warnings {
		lg.Printf("configuration: %s", w)
	}
	if *mockMode && *stateDir == "" && *cfgPath == "" {
		*stateDir = "mock-data"
	}
	if *stateDir != "" {
		cfg.Server.StateDir = *stateDir
	}
	if *httpAddr != "" {
		cfg.Server.HTTP = *httpAddr
	}
	if *httpsAddr == "off" {
		cfg.Server.HTTPS = ""
	} else if *httpsAddr != "" {
		cfg.Server.HTTPS = *httpsAddr
	}

	if !*mockMode {
		adaptHardware(&cfg)
	}

	var src source.Source
	if *mockMode {
		src = mock.New(cfg)
		lg.Printf("MOCK MODE: simulated data, accounts admin/admin and gast/gast")
	} else {
		var backend priv.Backend
		if cfg.Helper.Socket != "" {
			backend = priv.Client{Socket: cfg.Helper.Socket}
		} else {
			if os.Geteuid() != 0 {
				lg.Printf("warning: helper.socket is empty and not running as root – login, SMART, Docker and VMs will fail")
			}
			// same validation and audit log as with the separate helper
			backend = priv.NewLocal(priv.NewDirect(cfg), &audit.Log{Path: cfg.Admin.AuditLog})
		}
		src = source.NewLive(cfg, backend)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	useTLS := cfg.Server.HTTPS != ""
	srv := server.New(cfg, src, web.FS(), server.Options{Version: version, TLS: useTLS,
		SecureCookie: useTLS, Logger: lg})
	srv.Run(ctx)
	src.Start(ctx)
	app := srv.Handler()

	var servers []*http.Server
	errc := make(chan error, 2)
	start := func(addr string, h http.Handler, tc *tls.Config) {
		hs := &http.Server{Addr: addr, Handler: h, TLSConfig: tc, ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, MaxHeaderBytes: 64 << 10,
			ErrorLog: log.New(newFilteredWriter(lg), "", 0)}
		servers = append(servers, hs)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			errc <- err
			return
		}
		if tc != nil {
			ln = tls.NewListener(ln, tc)
		}
		go func() { errc <- hs.Serve(ln) }()
	}

	if useTLS {
		certPath, keyPath := cfg.Server.TLSCert, cfg.Server.TLSKey
		if certPath == "" {
			var created bool
			certPath, keyPath, created, err = tlsutil.EnsureSelfSigned(cfg.Server.StateDir)
			if err != nil {
				lg.Printf("self-signed certificate in %s: %v", cfg.Server.StateDir, err)
				return 1
			}
			if created {
				lg.Printf("created self-signed certificate %s", certPath)
			}
		}
		cert, fp, err := tlsutil.Load(certPath, keyPath)
		if err != nil {
			lg.Print(err)
			return 1
		}
		lg.Printf("HTTPS on %s (certificate %s, SHA-256 %s)", cfg.Server.HTTPS, filepath.Base(certPath), fp)
		start(cfg.Server.HTTPS, app, tlsutil.Config(cert))
		if cfg.Server.HTTP != "" {
			h := app
			if cfg.Server.RedirectHTTP {
				h = server.RedirectHandlerWith(config.ListenPort(cfg.Server.HTTPS), app)
				lg.Printf("HTTP on %s (redirects to HTTPS)", cfg.Server.HTTP)
			} else {
				lg.Printf("HTTP on %s", cfg.Server.HTTP)
			}
			start(cfg.Server.HTTP, h, nil)
		}
	} else {
		lg.Printf("HTTP on %s (no TLS – use only behind a TLS reverse proxy)", cfg.Server.HTTP)
		start(cfg.Server.HTTP, app, nil)
	}
	lg.Printf("nasportal %s ready", version)

	select {
	case <-ctx.Done():
	case err := <-errc:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			lg.Printf("server: %v", err)
			return 1
		}
	}
	shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, hs := range servers {
		hs.Shutdown(shCtx)
	}
	srv.Wait(5 * time.Second) // resource history is written on shutdown
	return 0
}

func runHelper(args []string) int {
	fl := flag.NewFlagSet("nasportal helper", flag.ExitOnError)
	cfgPath := fl.String("config", config.DefaultPath, "configuration file")
	fl.Parse(args)
	lg := newLogger()
	debug.SetGCPercent(50)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		lg.Printf("configuration: %v", err)
		return 2
	}
	for _, w := range cfg.Warnings {
		lg.Printf("configuration: %s", w)
	}
	adaptHardware(&cfg)
	if cfg.Helper.Socket == "" {
		lg.Printf("helper.socket is empty – nothing to do")
		return 2
	}
	if os.Geteuid() != 0 {
		lg.Printf("warning: helper is not running as root; privileged operations will fail")
	} else if !canIdentitySwitch() {
		lg.Printf("warning: helper lacks CAP_SETUID/CAP_SETGID (User=root together with NoNewPrivileges=yes in the unit?) – the file explorer cannot start its per-user processes")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Helper.Socket), 0o755); err != nil {
		lg.Print(err)
		return 1
	}
	ln, gid, err := priv.Listen(cfg.Helper.Socket, cfg.Helper.AllowedGroup)
	if err != nil {
		lg.Printf("listen %s: %v", cfg.Helper.Socket, err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		ln.Close()
		os.Remove(cfg.Helper.Socket)
	}()
	// a network change whose confirmation window passed while nothing ran
	// (NAS restarted, transient rollback timer gone) is rolled back now
	for _, l := range priv.PrepareState(cfg, time.Now()) {
		lg.Print(l)
	}
	go func() { // old backup sets are deleted daily, not only at start
		t := time.NewTicker(24 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if n, err := fsx.PruneBackups(cfg.Admin.BackupDir, cfg.Admin.BackupKeepDays, cfg.Admin.BackupKeepSets, now); n > 0 || err != nil {
					lg.Printf("pruned %d old backup sets (err=%v)", n, err)
				}
			}
		}
	}()
	if did, err := netedit.RecoverOnStart(ctx, sysexec.Run, priv.NetEnv(cfg), time.Now()); did || err != nil {
		lg.Printf("unconfirmed network change: rolled back=%v err=%v", did, err)
	}
	if did, err := priv.TunnelMgr(cfg, "", *cfgPath, sysexec.Run).RecoverOnStart(ctx); did || err != nil {
		lg.Printf("unconfirmed tunnel exposure change: rolled back=%v err=%v", did, err)
	}
	if did, err := priv.GuardMgr(cfg, "", *cfgPath, sysexec.Run).RecoverOnStart(ctx); did || err != nil {
		lg.Printf("unconfirmed firewall guard activation: reverted=%v err=%v", did, err)
	}
	go priv.GuardLoop(ctx, cfg, *cfgPath, lg)
	lg.Printf("nasportal helper %s listening on %s (group %s)", version, cfg.Helper.Socket, cfg.Helper.AllowedGroup)
	d := priv.NewDirect(cfg)
	d.ConfigPath = *cfgPath
	go d.ClientBackupLoop(ctx, lg)
	go d.HostingLoop(ctx, lg)
	s := &priv.Server{Backend: d, AllowGID: gid, AllowUID: helperPeerUID(cfg.Helper.AllowedGroup, lg), Log: lg,
		Audit: &audit.Log{Path: cfg.Admin.AuditLog}}
	if err := s.Serve(ln); err != nil {
		lg.Print(err)
		return 1
	}
	return 0
}

// filteredWriter hides the noisy "TLS handshake error" lines that every
// browser produces when it first meets a self-signed certificate.
type filteredWriter struct{ lg *log.Logger }

func newFilteredWriter(lg *log.Logger) filteredWriter { return filteredWriter{lg} }

func (f filteredWriter) Write(p []byte) (int, error) {
	s := string(p)
	if strings.Contains(s, "TLS handshake error") || strings.Contains(s, "http: superfluous") {
		return len(p), nil
	}
	f.lg.Print(s)
	return len(p), nil
}

// runTOTPReset removes the second factor of a user whose authenticator is
// lost (sudo nasportal totp-reset [--config FILE] <user>). Root only, audited.
func runTOTPReset(args []string) int {
	path := config.DefaultPath
	if len(args) > 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nasportal totp-reset [--config FILE] <user>")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "totp-reset must run as root")
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	user := args[0]
	st := &totp.Store{Dir: cfg.Auth.TOTPDir}
	err = st.Reset(user)
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = "root"
	}
	(&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: who, IP: "console"}, "totp.reset", map[string]any{"name": user}, err, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("two-factor login removed for %s\n", user)
	return 0
}

// runPasskeyReset removes all passkeys of a user whose authenticators are
// lost (sudo nasportal passkey-reset [--config FILE] <user>). Root only, audited.
func runPasskeyReset(args []string) int {
	path := config.DefaultPath
	if len(args) > 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nasportal passkey-reset [--config FILE] <user>")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "passkey-reset must run as root")
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	user := args[0]
	err = (&webauthn.Store{Dir: priv.PasskeyDir(cfg.Auth.TOTPDir)}).Reset(user)
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = "root"
	}
	(&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: who, IP: "console"}, "passkey.reset", map[string]any{"name": user}, err, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("passkeys removed for %s\n", user)
	return 0
}

// runAccessReset: nasportal access-reset [--config FILE] <user>. The
// user may sign in from the home network, the tunnel and the internet again
// (the rule is replaced by "all origins"; a damaged rules file is moved aside).
// Works without the portal, root only, written to the audit log.
func runAccessReset(args []string) int {
	path := config.DefaultPath
	if len(args) >= 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nasportal access-reset [--config FILE] <user>")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "access-reset must run as root")
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	user := args[0]
	if !auth.ValidUsername(user) {
		fmt.Fprintln(os.Stderr, "invalid user name")
		return 2
	}
	if cfg.Networks.LoginOriginFile == "" {
		fmt.Fprintln(os.Stderr, "networks.login_origin_file is empty – the rules are not stored, nothing to reset")
		return 1
	}
	err = (&access.Store{Path: cfg.Networks.LoginOriginFile}).Reset(user)
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = "root"
	}
	(&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: who, IP: "console"}, "origin.reset", map[string]any{"name": user}, err, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("%s darf sich wieder von Heimnetz, Tunnel und Internet anmelden / %s may sign in from all origins again\n", user, user)
	return 0
}

// runTunnelVorbereiten: nasportal tunnel-prepare [--config FILE]. Same
// function as the button "Jetzt einrichten": adds the empty chain and the
// jump to the configured firewall file (backup <file>.vor-zugang), checks and
// loads it; restores the old file on any error. Nothing to do if prepared.
func runTunnelPrepare(args []string) int {
	path := config.DefaultPath
	if len(args) >= 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	if len(args) != 0 {
		fmt.Fprintln(os.Stderr, "usage: nasportal tunnel-prepare [--config FILE]")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "tunnel-prepare must run as root")
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	res, err := priv.TunnelMgr(cfg, "", path, sysexec.Run).Prepare(context.Background())
	who := os.Getenv("SUDO_USER")
	if who == "" {
		who = "root"
	}
	(&audit.Log{Path: cfg.Admin.AuditLog}).Write(model.Actor{User: who, IP: "console"}, "tunnel.prepare", nil, err, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	switch {
	case res.Changed:
		fmt.Printf("Firewall vorbereitet (Sicherung: %s) / firewall prepared\n", res.Backup)
	case res.Loaded:
		fmt.Println("Firewall neu geladen / firewall loaded")
	default:
		fmt.Println("Schon vorbereitet, nichts zu tun / already prepared, nothing to do")
	}
	return 0
}

// runTunnelRollback: nasportal tunnel-rollback [--config FILE] <id>.
func runTunnelRollback(args []string) int {
	path := config.DefaultPath
	if len(args) >= 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nasportal tunnel-rollback [--config FILE] <id>")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "tunnel-rollback must run as root")
		return 1
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	if err := priv.TunnelMgr(cfg, "", path, sysexec.Run).Rollback(context.Background(), args[0], "not confirmed in time"); err != nil {
		fmt.Fprintln(os.Stderr, "rollback:", err)
		return 1
	}
	fmt.Println("tunnel exposure change rolled back")
	return 0
}

// runNetRollback: nasportal net-rollback [--config FILE] <id>. The legacy form
// (<state file> <id>) is accepted when the file is the configured one.
func runNetRollback(args []string) int {
	path := config.DefaultPath
	if len(args) >= 2 && args[0] == "--config" {
		path, args = args[1], args[2:]
	}
	cfg, err := config.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "configuration:", err)
		return 2
	}
	env := priv.NetEnv(cfg)
	switch {
	case len(args) == 1:
	case len(args) == 2 && filepath.Clean(args[0]) == env.StateFile:
		args = args[1:]
	default:
		fmt.Fprintln(os.Stderr, "usage: nasportal net-rollback [--config FILE] <id>")
		return 2
	}
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "net-rollback must run as root")
		return 1
	}
	if err := netedit.Rollback(context.Background(), sysexec.Run, env, args[0], nil, "not confirmed in time"); err != nil {
		fmt.Fprintln(os.Stderr, "rollback:", err)
		return 1
	}
	fmt.Println("network change rolled back")
	return 0
}

// helperPeerUID is the UID of the web service account: besides the primary
// group the helper checks the UID, so group members cannot use it via
// sg/newgrp. -1 = not found.
func helperPeerUID(group string, lg *log.Logger) int {
	u, err := user.Lookup(group) // the account has the same name as its group (nasportal)
	if err != nil {
		lg.Printf("helper: user %q not found – only the group is checked (%v)", group, err)
		return -1
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return -1
	}
	return uid
}

// kannIdentitaetWechseln: CAP_SETUID (7) and CAP_SETGID (6) are effective.
func canIdentitySwitch() bool {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return true // cannot tell: no warning
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "CapEff:"); ok {
			n, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			return err != nil || n&(1<<7|1<<6) == 1<<7|1<<6
		}
	}
	return true
}

// ramMB: physical memory in MB (0 if unknown).
func ramMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "MemTotal:"); ok {
			f := strings.Fields(v)
			if len(f) > 0 {
				if kb, err := strconv.Atoi(f[0]); err == nil {
					return kb / 1024
				}
			}
		}
	}
	return 0
}

// deprecatedName tells on stderr that a command or option was renamed (the
// old name keeps working).
func deprecatedName(old, new string) {
	fmt.Fprintf(os.Stderr, "nasportal: %q is now %q (the old name still works)\n", old, new)
}

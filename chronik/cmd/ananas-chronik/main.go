// ananas-chronik collects measurements, backup runs and updates in SQLite and
// serves them over a Unix socket (and over TCP for foreign apps).
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"ananas-chronik/internal/api"
	"ananas-chronik/internal/backup"
	"ananas-chronik/internal/collector"
	"ananas-chronik/internal/config"
	"ananas-chronik/internal/store"
	"ananas-chronik/internal/updates"
)

var version = "0.3.4"

const help = `ananas-chronik – collect measurements, backups and updates

  ananas-chronik [--config FILE] run                       start the service
  ananas-chronik [--config FILE] token new NAME            create a token for an app
  ananas-chronik [--config FILE] token list
  ananas-chronik [--config FILE] token delete NAME
  ananas-chronik [--config FILE] api METHOD PATH [JSON]    call the running service over the socket
  ananas-chronik version

Deprecated names that still work: token neu|liste|loeschen, --containernamen.
`

func main() {
	log.SetFlags(0)
	cfgPath := flag.String("config", "/etc/ananas-chronik/config.toml", "configuration file")
	names := flag.String("container-names", "/run/ananas-chronik-namen/container.tsv", "names of the containers (written by root)")
	flag.StringVar(names, "containernamen", "/run/ananas-chronik-namen/container.tsv", "deprecated: use --container-names")
	flag.Usage = func() { fmt.Fprint(os.Stderr, help) }
	flag.Parse()
	args := flag.Args()
	if len(args) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if args[0] == "version" {
		fmt.Println(version)
		return
	}
	args = legacyVerbs(args)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	for _, w := range cfg.Warnings {
		log.Print(w)
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "containernamen" {
			log.Print("ananas-chronik: --containernamen is deprecated, use --container-names")
		}
	})
	switch {
	case args[0] == "run" && len(args) == 1:
		err = execute(cfg, *names)
	case args[0] == "token" && len(args) == 2 && args[1] == "list":
		err = tokenList(cfg)
	case args[0] == "token" && len(args) == 3 && args[1] == "new":
		err = tokenNew(cfg, args[2])
	case args[0] == "token" && len(args) == 3 && args[1] == "delete":
		_, err = call(cfg, "DELETE", "/v1/tokens", map[string]string{"name": args[2]})
		if err == nil {
			fmt.Println("deleted:", args[2])
		}
	case args[0] == "api" && (len(args) == 3 || len(args) == 4):
		var body any
		if len(args) == 4 {
			body = json.RawMessage(args[3])
		}
		var b []byte
		if b, err = call(cfg, strings.ToUpper(args[1]), args[2], body); err == nil {
			os.Stdout.Write(b)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

// call talks to the running service over the socket.
func call(cfg *config.Config, method, path string, body any) ([]byte, error) {
	c := &http.Client{Timeout: time.Minute, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", cfg.Socket)
		}}}
	var r io.Reader
	if body != nil {
		j, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(j)
	}
	req, err := http.NewRequest(method, "http://unix"+path, r)
	if err != nil {
		return nil, err
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("service not reachable (is it running? call as root or as a member of the group ananas-chronik): %w", err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		var f struct{ Error string }
		_ = json.Unmarshal(b, &f)
		return nil, fmt.Errorf("%s: %s", res.Status, f.Error)
	}
	return b, nil
}

func tokenNew(cfg *config.Config, name string) error {
	b, err := call(cfg, "POST", "/v1/tokens", map[string]string{"name": name})
	if err != nil {
		return err
	}
	var t struct{ Name, Token string }
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	fmt.Printf("Token for %s (shown only now):\n%s\nAllowed: names starting with app.%s.\n", t.Name, t.Token, t.Name)
	return nil
}

func tokenList(cfg *config.Config) error {
	b, err := call(cfg, "GET", "/v1/tokens", nil)
	if err != nil {
		return err
	}
	var l struct{ Tokens []store.Token }
	if err := json.Unmarshal(b, &l); err != nil {
		return err
	}
	when := func(t int64) string {
		if t == 0 {
			return "never"
		}
		return time.Unix(t, 0).Format("2006-01-02 15:04")
	}
	for _, t := range l.Tokens {
		fmt.Printf("%-32s created %s, last used %s\n", t.Name, when(t.Created), when(t.LastSeen))
	}
	return nil
}

func unixListen(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(path)
	}
	old := syscall.Umask(0o117)
	l, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, err
	}
	return l, os.Chmod(path, 0o660)
}

// limited allows at most n connections at the same time.
type limited struct {
	net.Listener
	free chan struct{}
}

type connection struct {
	net.Conn
	free chan struct{}
	once chan struct{}
}

func (b limited) Accept() (net.Conn, error) {
	b.free <- struct{}{}
	c, err := b.Listener.Accept()
	if err != nil {
		<-b.free
		return nil, err
	}
	return &connection{Conn: c, free: b.free, once: make(chan struct{}, 1)}, nil
}

func (v *connection) Close() error {
	select {
	case v.once <- struct{}{}:
		<-v.free
	default:
	}
	return v.Conn.Close()
}

// tcpService waits until the address exists (e.g. the Docker bridge at boot).
func tcpService(ctx context.Context, address string, srv *http.Server) {
	reported := false
	for {
		l, err := net.Listen("tcp", address)
		if err == nil {
			log.Printf("TCP (token only) on %s", address)
			if err := srv.Serve(limited{l, make(chan struct{}, 16)}); !errors.Is(err, http.ErrServerClosed) {
				log.Printf("TCP %s: %v", address, err)
			}
			return
		}
		if !reported {
			log.Printf("TCP %s: %v (retrying every minute)", address, err)
			reported = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func execute(cfg *config.Config, containerNames string) error {
	// frugal with memory (goal on small devices: below 30 MB)
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(24 << 20)
	}
	st, err := store.Open(filepath.Join(cfg.Data, "chronik.db"))
	if err != nil {
		return err
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Printf("close: %v", err)
		}
	}()

	host, _ := os.Hostname()
	bk := &backup.Service{Store: st, Cfg: cfg, Host: host, Systemctl: backup.Systemctl}
	upd := &updates.Service{Store: st}
	cleanup := make(chan struct{}, 1)
	srv := &api.Server{Store: st, Cfg: cfg,
		Backups: func(ctx context.Context) (any, error) { return bk.View(ctx) },
		Updates: func(from, to int64, limit int) (any, error) { return upd.View(from, to, limit) },
		Cleanup: func() {
			select {
			case cleanup <- struct{}{}:
			default:
			}
		},
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	ul, err := unixListen(cfg.Socket)
	if err != nil {
		return err
	}
	server := []*http.Server{api.Service(srv.Handler(false))}
	apiError := make(chan error, 1)
	go func() { apiError <- server[0].Serve(ul) }()
	tcpHandler := srv.Handler(true)
	for _, a := range cfg.TCP {
		s := api.Service(tcpHandler)
		server = append(server, s)
		go tcpService(ctx, a, s)
	}
	defer func() {
		c, end := context.WithTimeout(context.Background(), 5*time.Second)
		defer end()
		for _, s := range server {
			_ = s.Shutdown(c)
		}
	}()

	sys := &collector.System{}
	proc := &collector.Processes{NamesFile: containerNames, MinCPU: cfg.Processes.MinCPU,
		MinMem: uint64(cfg.Processes.MinMemMB * (1 << 20)), MaxCount: cfg.Processes.MaxCount}
	apps := &collector.Apps{NamesFile: containerNames, NetFile: filepath.Join(filepath.Dir(containerNames), "net.tsv"), MaxApps: cfg.Apps.MaxCount}
	vms := &collector.VMs{File: filepath.Join(filepath.Dir(containerNames), "vm-memstat.txt"), MaxCount: cfg.VMs.MaxCount}
	pw := &collector.Power{File: cfg.Power.File, MaxCount: cfg.Power.MaxCount}
	if proc.MinMem == 0 {
		proc.MinMem = max(collector.Meminfo("/proc/meminfo")["MemTotal"]*15/1000, 8<<20)
	}
	measure := func() {
		now := time.Now()
		ps := sys.Measure(now)
		if cfg.Processes.Enabled {
			ps = append(ps, proc.Measure(now)...)
		}
		if cfg.Apps.Enabled {
			ps = append(ps, apps.Measure(now)...)
		}
		if cfg.VMs.Enabled {
			ps = append(ps, vms.Measure(now)...)
		}
		if cfg.Power.Enabled && cfg.Power.File != "" {
			ps = append(ps, pw.Measure(now)...)
		}
		if err := st.Add(ps...); err != nil {
			log.Printf("store: %v", err)
		}
		bk.Collect()
	}
	updatesRead := func() {
		if err := upd.Collect(); err != nil {
			log.Printf("update history: %v", err)
		}
	}
	clean := func() {
		if err := st.Cleanup(); err != nil {
			log.Printf("cleanup: %v", err)
		}
		debug.FreeOSMemory()
	}

	log.Printf("ananas-chronik %s, data %s, socket %s", version, cfg.Data, cfg.Socket)
	measure()
	updatesRead()
	debug.FreeOSMemory()

	beat := time.NewTicker(cfg.Interval.Duration)
	write := time.NewTicker(cfg.WriteInterval.Duration)
	updBeat := time.NewTicker(15 * time.Minute)
	// first cleanup shortly after the start, then hourly
	cleanBeat := time.NewTimer(2 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-apiError:
			return err
		case <-beat.C:
			measure()
		case <-write.C:
			if err := st.Flush(); err != nil {
				log.Printf("store: %v", err)
			}
		case <-updBeat.C:
			updatesRead()
		case <-cleanBeat.C:
			clean()
			cleanBeat.Reset(time.Hour)
		case <-cleanup:
			clean()
		}
	}
}

// legacyVerbs maps the old German verbs to the new ones and says so on stderr.
func legacyVerbs(args []string) []string {
	if len(args) >= 2 && args[0] == "token" {
		if n, ok := map[string]string{"neu": "new", "liste": "list", "loeschen": "delete"}[args[1]]; ok {
			log.Printf("ananas-chronik: 'token %s' is now 'token %s'", args[1], n)
			args = append([]string{args[0], n}, args[2:]...)
		}
	}
	return args
}

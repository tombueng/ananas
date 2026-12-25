package hosting

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/assistants"
	"nasportal/internal/model"
)

// FakeEngine is an in-memory Engine for the demo source and the tests. It
// reads the compose content it is given, so what the Service renders is what
// the "containers" are made of.
type FakeEngine struct {
	mu       sync.Mutex
	Networks map[string]bool
	// Internal marks the networks created without a route to the outside.
	Internal map[string]bool
	// Attached maps a network to the containers attached to it with ConnectNetwork.
	Attached map[string]map[string]bool
	// containers by name
	ctrs map[string]*fakeCtr
	// Registry: image reference -> current image ID in the "registry"; Local: what was pulled.
	Registry map[string]string
	Local    map[string]string
	// Calls records every call ("up ws-x-a", "down ws-x-b" ...).
	Calls []string
	// FailUp makes Up of a project fail; Unhealthy keeps the containers of a project unhealthy.
	FailUp    map[string]error
	FailPull  error
	Unhealthy map[string]bool
	// Starting is how many polls a new container reports "starting" before it is healthy.
	Starting  int
	composeOf map[string]string
	// Execs are the commands run through Exec; ExecHook, when set, answers them.
	Execs    []FakeExec
	ExecHook func(ctx context.Context, container string, argv []string) (ExecResult, error)
	// ExecInHook, when set, is used instead of ExecHook and also sees environment and standard input.
	ExecInHook func(ctx context.Context, container string, argv []string, o ExecOpts) (ExecResult, error)
	// LogLines replaces the generated log of a container (tests, demo).
	LogLines map[string][]string
}

type fakeCtr struct {
	c        model.Container
	project  string
	polls    int
	startAt  time.Time
	seed     int64
	memLimit int64
}

// NewFakeEngine returns an empty fake.
func NewFakeEngine() *FakeEngine {
	return &FakeEngine{Networks: map[string]bool{}, Internal: map[string]bool{}, Attached: map[string]map[string]bool{}, ctrs: map[string]*fakeCtr{}, Registry: map[string]string{},
		Local: map[string]string{}, composeOf: map[string]string{}, FailUp: map[string]error{}, Unhealthy: map[string]bool{}}
}

func (f *FakeEngine) rec(format string, a ...any) {
	f.Calls = append(f.Calls, fmt.Sprintf(format, a...))
}

func (f *FakeEngine) idFor(ref string) string {
	if id, ok := f.Registry[ref]; ok {
		return id
	}
	id := fmt.Sprintf("sha256:%064x", fnv(ref))
	f.Registry[ref] = id
	return id
}

func fnv(s string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint64(s[i])) * 1099511628211
	}
	return h
}

// Publish simulates a new image in the registry: the next Pull gets it.
func (f *FakeEngine) Publish(ref string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Registry[ref] = fmt.Sprintf("sha256:%064x", rand.Uint64())
}

// CallLog returns a copy of the recorded calls.
func (f *FakeEngine) CallLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.Calls...)
}

func (f *FakeEngine) EnsureNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("network %s", name)
	f.Networks[name] = true
	return nil
}

func (f *FakeEngine) EnsureInternalNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("network-internal %s", name)
	f.Networks[name] = true
	f.Internal[name] = true
	return nil
}

func (f *FakeEngine) RemoveNetwork(_ context.Context, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("network-rm %s", name)
	delete(f.Networks, name)
	delete(f.Attached, name)
	delete(f.Internal, name)
	return nil
}

func (f *FakeEngine) NetworkExists(_ context.Context, name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Networks[name]
}

func (f *FakeEngine) ConnectNetwork(_ context.Context, container, network string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("network-connect %s %s", network, container)
	if !f.Networks[network] {
		return fmt.Errorf("network %s not found", network)
	}
	if f.Attached[network] == nil {
		f.Attached[network] = map[string]bool{}
	}
	f.Attached[network][container] = true
	return nil
}

func (f *FakeEngine) DisconnectNetwork(_ context.Context, container, network string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("network-disconnect %s %s", network, container)
	delete(f.Attached[network], container)
	return nil
}

type composeDoc struct {
	Services map[string]struct {
		Image string `json:"image"`
		Name  string `json:"container_name"`
	} `json:"services"`
}

func parseCompose(s string) (composeDoc, error) {
	var d composeDoc
	i := strings.Index(s, "{")
	if i < 0 {
		return d, fmt.Errorf("compose content is not JSON")
	}
	if err := json.Unmarshal([]byte(s[i:]), &d); err != nil {
		return d, err
	}
	return d, nil
}

func (f *FakeEngine) Pull(_ context.Context, u Unit) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("pull %s", u.Project)
	if f.FailPull != nil {
		return f.FailPull
	}
	d, err := parseCompose(u.Compose)
	if err != nil {
		return err
	}
	for _, sv := range d.Services {
		f.Local[sv.Image] = f.idFor(sv.Image)
	}
	return nil
}

func (f *FakeEngine) Up(_ context.Context, u Unit) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("up %s", u.Project)
	if err := f.FailUp[u.Project]; err != nil {
		return err
	}
	if u.Compose != "" {
		f.composeOf[u.Project] = u.Compose
	}
	d, err := parseCompose(f.composeOf[u.Project])
	if err != nil {
		return err
	}
	for _, sv := range d.Services {
		if _, ok := f.Local[sv.Image]; !ok {
			f.Local[sv.Image] = f.idFor(sv.Image)
		}
		c := &fakeCtr{project: u.Project, startAt: time.Now(), seed: int64(fnv(sv.Name)),
			c: model.Container{ID: fmt.Sprintf("%012x", fnv(sv.Name+u.Project)), Name: sv.Name, Image: sv.Image,
				ImageID: f.Local[sv.Image], State: "running", Status: "Up 1 second", Project: u.Project}}
		f.ctrs[sv.Name] = c
	}
	return nil
}

func (f *FakeEngine) forProject(p string, fn func(*fakeCtr)) {
	for _, c := range f.ctrs {
		if c.project == p {
			fn(c)
		}
	}
}

func (f *FakeEngine) Down(_ context.Context, u Unit) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("down %s", u.Project)
	for n, c := range f.ctrs {
		if c.project == u.Project {
			delete(f.ctrs, n)
		}
	}
	return nil
}

func (f *FakeEngine) Stop(_ context.Context, u Unit) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("stop %s", u.Project)
	f.forProject(u.Project, func(c *fakeCtr) { c.c.State, c.c.Status, c.c.Health = "exited", "Exited (0) 1 second ago", "" })
	return nil
}

func (f *FakeEngine) Restart(_ context.Context, u Unit) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rec("restart %s", u.Project)
	f.forProject(u.Project, func(c *fakeCtr) { c.c.State, c.c.Status, c.polls, c.startAt = "running", "Up 1 second", 0, time.Now() })
	return nil
}

func (f *FakeEngine) Containers(context.Context) ([]model.Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []model.Container{}
	for _, c := range f.ctrs {
		x := c.c
		if x.State == "running" {
			switch {
			case f.Unhealthy[c.project]:
				x.Health = "unhealthy"
			case c.polls < f.Starting:
				c.polls++
				x.Health = "starting"
			default:
				x.Health = "healthy"
			}
			x.Status = "Up " + time.Since(c.startAt).Round(time.Second).String() + " (" + x.Health + ")"
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

func (f *FakeEngine) ImageIDs(_ context.Context, refs []string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for _, r := range refs {
		if id, ok := f.Local[r]; ok {
			out[r] = id
		}
	}
	return out, nil
}

func (f *FakeEngine) Stats(_ context.Context, name string) (Usage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.ctrs[name]
	if !ok || c.c.State != "running" {
		return Usage{}, model.Errorf(model.KindNotFound, "container %s is not running", name)
	}
	r := rand.New(rand.NewSource(c.seed + time.Now().Unix()/5))
	return Usage{CPUPercent: 2 + r.Float64()*18, MemMB: 28 + float64(uint64(c.seed)%90) + r.Float64()*6, MemLimitMB: 256,
		NetRx: 1_200_000 + int64(r.Intn(900_000)), NetTx: 4_800_000 + int64(r.Intn(2_000_000)), PIDs: 4 + r.Intn(8), At: time.Now().Unix()}, nil
}

func (f *FakeEngine) Logs(_ context.Context, name string, tail int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l, ok := f.LogLines[name]; ok {
		if tail > 0 && len(l) > tail {
			l = l[len(l)-tail:]
		}
		return append([]string(nil), l...), nil
	}
	c, ok := f.ctrs[name]
	if !ok {
		return nil, model.Errorf(model.KindNotFound, "no container %s", name)
	}
	now := time.Now()
	var l []string
	for i := 0; i < 12; i++ {
		t := now.Add(-time.Duration(12-i) * 37 * time.Second).UTC().Format("2006-01-02T15:04:05.000Z")
		l = append(l, fmt.Sprintf(`%s 192.168.1.%d - - "GET /%s HTTP/1.1" 200 %d "-" "Mozilla/5.0"`, t, 20+i%5, []string{"", "style.css", "logo.svg", "about.html"}[i%4], 800+i*131))
	}
	l = append([]string{now.Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000Z") + " " + c.c.Image + " started (demo)"}, l...)
	if tail > 0 && len(l) > tail {
		l = l[len(l)-tail:]
	}
	return l, nil
}

// FakeExec records Exec calls and answers with a canned result.
type FakeExec struct {
	Container string
	Argv      []string
	// Env, Stdin: what ExecWith was given (tests check that secrets only travel there).
	Env   map[string]string
	Stdin string
}

// Exec records the call; ExecHook, when set, answers it; the default is exit 0 and "ok".
func (f *FakeEngine) Exec(ctx context.Context, container string, argv []string) (ExecResult, error) {
	return f.ExecWith(ctx, container, argv, ExecOpts{})
}

// ExecWith records the call with environment and standard input. Standard output goes to o.Stdout when
// the hook answers with output.
func (f *FakeEngine) ExecWith(ctx context.Context, container string, argv []string, o ExecOpts) (ExecResult, error) {
	f.mu.Lock()
	f.rec("exec %s %s", container, strings.Join(argv, " "))
	ex := FakeExec{Container: container, Argv: append([]string(nil), argv...), Stdin: o.Stdin}
	if len(o.Env) > 0 {
		ex.Env = map[string]string{}
		for k, v := range o.Env {
			ex.Env[k] = v
		}
	}
	f.Execs = append(f.Execs, ex)
	hook := f.ExecHook
	f.mu.Unlock()
	var res ExecResult
	var err error
	f.mu.Lock()
	inHook := f.ExecInHook
	f.mu.Unlock()
	if inHook != nil {
		res, err = inHook(ctx, container, argv, o)
	} else if hook != nil {
		res, err = hook(ctx, container, argv)
	} else {
		res = ExecResult{Output: "ok\n"}
	}
	if o.Stdout != nil && err == nil {
		_, _ = io.WriteString(o.Stdout, res.Output)
		res.Output = ""
	}
	return res, err
}

// FakeGateway is an in-memory Gateway (demo source, tests).
type FakeGateway struct {
	mu sync.Mutex
	// Sites by ID as last applied.
	Sites map[string]GatewaySite
	// CertSuffixes: hosts below one of these have a valid certificate.
	CertSuffixes []string
	// Others are host names of other gateway services (Reserved).
	Others []string
	// NotAvailable makes Available fail with this text.
	NotAvailable string
	FailApply    error
	// Strict makes Apply fail like the real gateway when no certificate covers the first host.
	Strict bool
	// Log receives "gateway apply <id> <target>" lines (may be shared with a FakeEngine log).
	Log func(string)
}

// NewFakeGateway returns a gateway with a certificate for *.example.org.
func NewFakeGateway() *FakeGateway {
	return &FakeGateway{Sites: map[string]GatewaySite{}, CertSuffixes: []string{"example.org"}}
}

func (g *FakeGateway) rec(s string) {
	if g.Log != nil {
		g.Log(s)
	}
}

func (g *FakeGateway) Available() (bool, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.NotAvailable != "" {
		return false, g.NotAvailable
	}
	return true, ""
}

func (g *FakeGateway) Apply(_ context.Context, s GatewaySite) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rec("gateway apply " + s.ID + " " + s.Target)
	if g.FailApply != nil {
		return g.FailApply
	}
	if g.Strict && len(s.Hosts) > 0 && !g.certLocked(s.Hosts[0]) {
		return fmt.Errorf("no valid certificate covers the name %q", s.Hosts[0])
	}
	g.Sites[s.ID] = s
	return nil
}

func (g *FakeGateway) Remove(_ context.Context, id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rec("gateway remove " + id)
	delete(g.Sites, id)
	return nil
}

func (g *FakeGateway) Reserved() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.Others...)
}

func (g *FakeGateway) certLocked(host string) bool {
	for _, s := range g.CertSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return true
		}
	}
	return false
}

func (g *FakeGateway) Cert(host string) CertStatus {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.CertSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return CertStatus{OK: true, Expires: time.Now().Add(61 * 24 * time.Hour).UTC().Format(time.RFC3339)}
		}
	}
	return CertStatus{}
}

// AddCert makes the fake gateway see a valid certificate for the host.
func (g *FakeGateway) AddCert(host string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.CertSuffixes = append(g.CertSuffixes, host)
}

func (g *FakeGateway) Activity(id string) int64 { return time.Now().Add(-7 * time.Minute).Unix() }

// FakeNet is an in-memory NetProbe: a DNS table and a router.
type FakeNet struct {
	Info RouterInfo
	// IPs and CNAMEs by name; a name that is in neither does not resolve.
	IPs    map[string][]string
	CNAMEs map[string]string
	Names  []string
	// Rule, when set, answers names that are not in the tables (the demo).
	Rule func(host string) (ips []string, cname string)
}

// NewFakeNet returns a router with a public IPv4 address and port 80 forwarded to the device.
func NewFakeNet() *FakeNet {
	return &FakeNet{
		Info: RouterInfo{Reachable: true, WAN4: "203.0.113.7", OwnIPv4: []string{"192.168.1.52"},
			Shares: []assistants.Share{{Protocol: "TCP", External: 80, Intern: 80, Target: "192.168.1.52", Active: true}}},
		IPs: map[string][]string{}, CNAMEs: map[string]string{}, Names: []string{"home.example.net"}}
}

func (f *FakeNet) Router(context.Context) RouterInfo { return f.Info }
func (f *FakeNet) DeviceNames() []string             { return f.Names }

func (f *FakeNet) lookup(host string) ([]string, string) {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if c, ok := f.CNAMEs[host]; ok {
		ips, _ := f.lookup(c)
		return ips, c
	}
	if ips, ok := f.IPs[host]; ok {
		return ips, ""
	}
	if f.Rule != nil {
		return f.Rule(host)
	}
	return nil, ""
}

func (f *FakeNet) LookupIP(_ context.Context, _, host string) ([]net.IP, error) {
	ips, _ := f.lookup(host)
	if len(ips) == 0 {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []net.IP
	for _, s := range ips {
		out = append(out, net.ParseIP(s))
	}
	return out, nil
}

func (f *FakeNet) LookupCNAME(_ context.Context, host string) (string, error) {
	if _, c := f.lookup(host); c != "" {
		return c + ".", nil
	}
	return host + ".", nil
}

// FakeCertbot is an in-memory Certbot: it records the arguments and, on success, calls OnIssue.
type FakeCertbot struct {
	mu      sync.Mutex
	State   CertbotInfo
	Calls   [][]string
	Err     error
	Output  []string
	OnIssue func(domain string)
	// Opts are the options of every Run.
	Opts []RunOpts
	// Infos counts the test flags Info was asked with.
	Tests []bool
}

// NewFakeCertbot returns an installed certbot with an account, a webroot and a renewal timer.
func NewFakeCertbot() *FakeCertbot {
	return &FakeCertbot{State: CertbotInfo{Installed: true, Account: true, Email: "admin@example.net", Webroot: DefaultWebroot, WebrootOK: true, Renewal: "timer"}}
}

func (c *FakeCertbot) Info(_ context.Context, test bool) CertbotInfo {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.Tests = append(c.Tests, test)
	return c.State
}

func (c *FakeCertbot) Run(_ context.Context, args []string, opts RunOpts, emit func(string)) error {
	c.mu.Lock()
	c.Opts = append(c.Opts, opts)
	c.Calls = append(c.Calls, append([]string(nil), args...))
	err, out, hook := c.Err, c.Output, c.OnIssue
	c.mu.Unlock()
	lines := out
	if len(lines) == 0 {
		lines = []string{"Saving debug log to /var/log/letsencrypt/letsencrypt.log", "Requesting a certificate for " + argAfter(args, "-d")}
	}
	for _, l := range lines {
		emit(l)
	}
	if err != nil {
		return err
	}
	dry := false
	for _, a := range args {
		if a == "--dry-run" {
			dry = true
		}
	}
	if !dry && hook != nil {
		hook(argAfter(args, "-d"))
	}
	return nil
}

func argAfter(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

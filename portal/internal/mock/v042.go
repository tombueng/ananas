package mock

// Simulation of image update results, energy schedules and network changes
// (in memory; the rollback happens when the deadline has passed).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"nasportal/internal/auth"
	"nasportal/internal/model"
	"nasportal/internal/netedit"
	"nasportal/internal/powerschedules"
	"nasportal/internal/sysexec"
)

type v042State struct {
	mu         sync.Mutex
	init       bool
	lastCheck  time.Time
	checkUntil time.Time
	schedules  []model.EnergySchedule
	netFile    string
	hostname   string
	pending    *model.NetPending
	tokenHash  string
	prevFile   string
}

const mockNetwork = `# Brücke für NAS, Home-Assistant-VM und macvlan-Container
[Match]
Name=br0

[Network]
Address=192.168.1.52/24
Gateway=192.168.1.1
DNS=192.168.1.1
IPv6AcceptRA=yes
`

func (s *Source) v042() *v042State {
	st := &s.v042Data
	st.mu.Lock()
	if !st.init {
		st.init = true
		st.lastCheck = time.Now().Add(-2*time.Hour - 17*time.Minute)
		st.netFile, st.hostname = mockNetwork, "nas1"
		next := nextAt(time.Now(), 4, 30)
		st.schedules = []model.EnergySchedule{{ID: "a1b2c3", Action: "reboot", Calendar: "Sun 04:30", Label: "Wöchentlicher Neustart",
			Timer: powerschedules.Prefix + "a1b2c3.timer", Active: "active", Next: nextWeekday(next, time.Sunday).Unix()}}
	}
	st.mu.Unlock()
	return st
}

func nextAt(now time.Time, h, m int) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), h, m, 0, 0, time.Local)
	if !t.After(now) {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

func nextWeekday(t time.Time, wd time.Weekday) time.Time {
	for t.Weekday() != wd {
		t = t.AddDate(0, 0, 1)
	}
	return t
}

// ---------------- images ----------------

func fakeDigest(s string) string {
	h := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(h[:])
}

func (s *Source) DockerImages(context.Context) ([]model.ImageInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []model.ImageInfo{}
	for _, c := range s.containers {
		if c.State != "running" {
			continue
		}
		name := strings.SplitN(c.Image, ":", 2)[0]
		info := model.ImageInfo{Container: c.Name, Project: c.Project, Service: c.Service, State: c.State, Image: c.Image,
			ImageID: fakeDigest(c.Image), RepoDigests: []string{name + "@" + fakeDigest("old"+c.Image)}, OS: "linux", Arch: "amd64"}
		if c.Name == "brotherscan" {
			info.Image, info.RepoDigests = "paperless-brother-scan:local", []string{}
		}
		out = append(out, info)
	}
	return out, nil
}

func (s *Source) ImageUpdates(ctx context.Context) model.ImageUpdates {
	st := s.v042()
	infos, _ := s.DockerImages(ctx)
	st.mu.Lock()
	last, checking := st.lastCheck, time.Now().Before(st.checkUntil)
	st.mu.Unlock()
	out := model.ImageUpdates{Available: true, Checking: checking, LastCheck: last.Unix(), NextCheck: last.Add(6 * time.Hour).Unix(),
		CacheHours: 6, Counts: map[string]int{}, Containers: []model.ImageUpdate{}, Stacks: []model.ImageStack{}}
	stacks := map[string]*model.ImageStack{}
	for _, i := range infos {
		u := model.ImageUpdate{Container: i.Container, Project: i.Project, Service: i.Service, Image: i.Image, Checked: last.Unix()}
		if len(i.RepoDigests) > 0 {
			u.LocalDigest = strings.SplitN(i.RepoDigests[0], "@", 2)[1]
		}
		switch {
		case len(i.RepoDigests) == 0:
			u.Status, u.Reason, u.Checked = "local", "built locally (no registry digest)", 0
		case strings.HasSuffix(i.Image, ":release") || i.Container == "paperless-webserver-1":
			u.Status, u.RemoteDigest, u.UpdateSince = "update", fakeDigest("new"+i.Image), last.Add(-26*time.Hour).Unix()
		case strings.Contains(i.Image, "teddycloud"):
			u.Status, u.Reason = "unknown", "registry ghcr.io not reachable: i/o timeout"
		default:
			u.Status, u.RemoteDigest = "current", u.LocalDigest
		}
		out.Counts[u.Status]++
		out.Containers = append(out.Containers, u)
		if i.Project != "" {
			sk := stacks[i.Project]
			if sk == nil {
				sk = &model.ImageStack{Name: i.Project}
				stacks[i.Project] = sk
			}
			sk.Containers++
			if u.Status == "update" {
				sk.Updates++
			}
			if u.Status == "unknown" {
				sk.Unknown++
			}
		}
	}
	for _, sk := range stacks {
		out.Stacks = append(out.Stacks, *sk)
	}
	sort.Slice(out.Stacks, func(a, b int) bool { return out.Stacks[a].Name < out.Stacks[b].Name })
	return out
}

func (s *Source) ImageUpdatesCheck(ctx context.Context) model.ImageUpdates {
	st := s.v042()
	st.mu.Lock()
	st.checkUntil = time.Now().Add(3 * time.Second)
	st.lastCheck = time.Now()
	st.mu.Unlock()
	return s.ImageUpdates(ctx)
}

func (s *Source) imageDetections() []model.ImageDetection {
	st := s.v042()
	st.mu.Lock()
	last := st.lastCheck
	st.mu.Unlock()
	return []model.ImageDetection{{Time: last.Add(-26 * time.Hour).Unix(), Image: "ghcr.io/immich-app/immich-server:release",
		Container: "immich_server", Project: "immich", Digest: fakeDigest("newghcr.io/immich-app/immich-server:release")}}
}

// ---------------- energy ----------------

func (s *Source) energyMgr() *powerschedules.Manager {
	return &powerschedules.Manager{Run: sysexec.Run}
}

func (s *Source) EnergyList(context.Context) (model.Energy, error) {
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	e := model.Energy{Schedules: append([]model.EnergySchedule{}, st.schedules...), Max: powerschedules.MaxSchedules,
		Wake: model.EnergyWake{Reason: "Einschalten per RTC-Wecker folgt später (der RTC-Treiber für die DS218+ fehlt noch)",
			ReasonEN: "Wake-up by RTC alarm comes later (the DS218+ RTC driver is still missing)"}}
	for _, sc := range e.Schedules {
		if sc.Next > 0 && (e.Next == nil || sc.Next < e.Next.Time) {
			e.Next = &model.EnergyNext{ID: sc.ID, Action: sc.Action, Time: sc.Next, Source: "schedule", Label: sc.Label}
		}
	}
	return e, nil
}

func (s *Source) EnergyCheck(ctx context.Context, cal string) (model.EnergyCheck, error) {
	return s.energyMgr().CheckCalendar(ctx, cal) // systemd-analyze only computes, it changes nothing
}

func (s *Source) EnergyCreate(ctx context.Context, action, cal, label string) (sc model.EnergySchedule, err error) {
	defer func() {
		s.audit(ctx, "energy.create", map[string]any{"action": action, "calendar": cal, "label": label}, err, "")
	}()
	if action != "reboot" && action != "poweroff" {
		return sc, model.Errorf(model.KindInvalid, "action must be reboot or poweroff")
	}
	chk, err := s.EnergyCheck(ctx, cal)
	if err != nil {
		return sc, err
	}
	if len(chk.Next) == 0 {
		return sc, model.Errorf(model.KindInvalid, "calendar %q never elapses again", cal)
	}
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	id := fakeDigest(cal + label + time.Now().String())[7:13]
	sc = model.EnergySchedule{ID: id, Action: action, Calendar: strings.TrimSpace(cal), Label: strings.TrimSpace(label),
		Timer: powerschedules.Prefix + id + ".timer", Active: "active", Next: chk.Next[0]}
	st.schedules = append(st.schedules, sc)
	return sc, nil
}

func (s *Source) EnergyDelete(ctx context.Context, id string) (err error) {
	defer func() { s.audit(ctx, "energy.delete", map[string]any{"id": id}, err, "") }()
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	for i, sc := range st.schedules {
		if sc.ID == id {
			st.schedules = append(st.schedules[:i], st.schedules[i+1:]...)
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "schedule %s not found", id)
}

// ---------------- network ----------------

var mockAttached = []model.NetAttached{{Kind: "vm", Name: "homeassistant"}, {Kind: "container", Name: "teddycloud", Detail: "macvlan teddy-net"}}

// expireLocked rolls back a pending change after its deadline.
func (st *v042State) expireLocked() {
	if st.pending != nil && time.Now().Unix() > st.pending.Deadline {
		st.netFile, st.hostname = st.prevFile, st.pending.Previous.Hostname
		st.pending, st.tokenHash = nil, ""
	}
}

func (s *Source) netNotes() []string {
	n := append([]string{}, s.cfg.NetworkSettings.Notes...)
	for _, a := range mockAttached {
		kind := "VM"
		if a.Kind == "container" {
			kind = "Container"
		}
		n = append(n, fmt.Sprintf("%s %s hängt an %s", kind, a.Name, s.cfg.NetworkSettings.Interface))
	}
	return n
}

func (s *Source) NetStatus(context.Context) (model.NetConfig, error) {
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expireLocked()
	cur, ok, reason := netedit.Read(st.netFile)
	cur.Hostname = st.hostname
	c := model.NetConfig{Available: true, Interface: s.cfg.NetworkSettings.Interface, Editable: ok, Reason: reason, Current: cur,
		Files: append([]string{s.cfg.NetworkSettings.NetworkFile}, s.cfg.NetworkSettings.PortFiles...), Attached: mockAttached,
		Notes: s.netNotes(), ConfirmSeconds: s.cfg.NetworkSettings.ConfirmSeconds}
	if st.pending != nil {
		p := *st.pending
		c.Pending = &p
	}
	return c, nil
}

func (s *Source) netPlan(req model.NetSettings) (model.NetPreview, string, error) {
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expireLocked()
	n, err := netedit.Validate(req)
	if err != nil {
		return model.NetPreview{}, "", err
	}
	cur, _, _ := netedit.Read(st.netFile)
	cur.Hostname = st.hostname
	after := netedit.Render(st.netFile, n)
	pv := model.NetPreview{Settings: n, Warnings: []string{}, Notes: s.netNotes(), Attached: mockAttached,
		ConfirmSeconds: s.cfg.NetworkSettings.ConfirmSeconds, HostnameChange: n.Hostname != cur.Hostname,
		AddressChange: netedit.AddressIP(n) != netedit.AddressIP(cur) || n.Mode != cur.Mode,
		Files: []model.NetFileDiff{{File: s.cfg.NetworkSettings.NetworkFile, Changed: after != st.netFile,
			Diff: netedit.Diff(s.cfg.NetworkSettings.NetworkFile, st.netFile, after), After: after}}}
	if pv.AddressChange && n.Mode == "static" {
		pv.Warnings = append(pv.Warnings, fmt.Sprintf("Die Oberfläche ist danach nur noch unter %s erreichbar; dort muss die Änderung innerhalb von %d s bestätigt werden.",
			netedit.AddressIP(n), s.cfg.NetworkSettings.ConfirmSeconds))
	}
	if n.Mode == "dhcp" {
		pv.Warnings = append(pv.Warnings, "DHCP: Die neue Adresse ist vorher nicht bekannt. Nur mit fester Zuordnung in der Fritzbox verwenden.")
	}
	return pv, after, nil
}

func (s *Source) NetPreview(_ context.Context, req model.NetSettings) (model.NetPreview, error) {
	pv, _, err := s.netPlan(req)
	return pv, err
}

func (s *Source) NetApply(ctx context.Context, req model.NetSettings) (res model.NetApply, err error) {
	defer func() { s.audit(ctx, "net.apply", map[string]any{"net": structMap(req)}, err, "") }()
	pv, after, err := s.netPlan(req)
	if err != nil {
		return res, err
	}
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pending != nil {
		return res, model.Errorf(model.KindConflict, "a network change is waiting for confirmation")
	}
	if after == st.netFile && !pv.HostnameChange {
		return res, model.Errorf(model.KindConflict, "nothing to change")
	}
	cur, _, _ := netedit.Read(st.netFile)
	cur.Hostname = st.hostname
	now := time.Now()
	token := auth.RandomToken(24)
	h := sha256.Sum256([]byte(token))
	st.pending = &model.NetPending{ID: fmt.Sprintf("m%x", now.Unix()), Created: now.Unix(),
		Deadline: now.Add(time.Duration(s.cfg.NetworkSettings.ConfirmSeconds)*time.Second + 3*time.Second).Unix(),
		By:       actorName(ctx), Settings: pv.Settings, Previous: cur, NewAddress: netedit.AddressIP(pv.Settings)}
	st.tokenHash, st.prevFile = hex.EncodeToString(h[:]), st.netFile
	st.netFile, st.hostname = after, pv.Settings.Hostname
	return model.NetApply{Pending: *st.pending, Token: token, Notes: pv.Notes}, nil
}

// NetConfirm: the mock cannot change its address, so the address the
// request reached is not checked (the token is).
func (s *Source) NetConfirm(ctx context.Context, id, token, localIP string) (err error) {
	defer func() {
		s.audit(ctx, "net.confirm", map[string]any{"id": id, "token": token, "local_ip": localIP}, err, "")
	}()
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.expireLocked()
	if st.pending == nil || st.pending.ID != id {
		return model.Errorf(model.KindNotFound, "no network change waiting for confirmation")
	}
	h := sha256.Sum256([]byte(token))
	if hex.EncodeToString(h[:]) != st.tokenHash {
		return model.Errorf(model.KindDenied, "wrong confirmation token")
	}
	st.pending, st.tokenHash = nil, ""
	return nil
}

func (s *Source) NetRevert(ctx context.Context, id string) (err error) {
	defer func() { s.audit(ctx, "net.revert", map[string]any{"id": id}, err, "") }()
	st := s.v042()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pending == nil || st.pending.ID != id {
		return model.Errorf(model.KindNotFound, "no network change waiting for confirmation")
	}
	st.netFile, st.hostname = st.prevFile, st.pending.Previous.Hostname
	st.pending, st.tokenHash = nil, ""
	return nil
}

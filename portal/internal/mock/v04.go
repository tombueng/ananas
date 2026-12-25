package mock

// Simulation of timeline sources, DMI, nasmelder, the app catalogue and the VM consoles
// (a tiny RFB server for noVNC and a fake serial login prompt).

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"strings"
	"sync"
	"time"

	catalogFiles "nasportal/catalog"
	"nasportal/internal/catalog"
	"nasportal/internal/melder"
	"nasportal/internal/model"
	"nasportal/internal/priv"
	"nasportal/internal/timeline"
	"nasportal/internal/totp"
)

type v04State struct {
	once     sync.Once
	mu       sync.Mutex
	channels model.MelderChannels
	tokenSet bool
	passSet  bool
	apps     map[string]*catalog.Marker             // catalogue installs (marker in the simulated folder)
	foreign  map[string]bool                        // folders that exist but were not created by the catalogue
	totp     *totp.Store                            // in memory
	custom   map[string]*model.CatalogCustomization // customisation state of installed apps (simulated)
}

func (s *Source) v04() *v04State {
	st := &s.v04Data
	st.once.Do(func() {
		st.channels = model.MelderChannels{
			Ntfy: model.MelderNtfy{Enabled: true, URL: "https://ntfy.sh", Topic: "nas-demo-topic", Tags: []string{"nas"},
				Click: "https://nas1.local:5001/"},
			Mail: model.MelderMail{Port: 587, To: []string{}},
		}
		st.apps = map[string]*catalog.Marker{
			"uptime-kuma": {ID: "uptime-kuma", Image: "louislam/uptime-kuma:2.5.12", InstalledAt: time.Now().Add(-9 * 24 * time.Hour).Unix(), InstalledBy: "admin"},
		}
		st.foreign = map[string]bool{"opencloud": true} // hand-made stack in /volume1/docker/opencloud
		s.mu.Lock()
		s.containers = append(s.containers, model.Container{ID: "5c0ffee0a1b2", Name: "uptime-kuma-uptime-kuma-1",
			Image: "louislam/uptime-kuma:2.5.12", State: "running", Status: "Up 3 days (healthy)", Health: "healthy",
			Created: time.Now().Add(-9 * 24 * time.Hour).Unix(), Project: "uptime-kuma", Service: "uptime-kuma",
			WorkDir: "/volume1/docker/uptime-kuma", Ports: []string{"3001→3001/tcp"}})
		s.mu.Unlock()
	})
	return st
}

// ---------------- timeline ----------------

func (s *Source) SystemEvents(_ context.Context, since int64) (model.SystemEvents, error) {
	d := 24 * time.Hour
	b1 := s.boot.Add(-11 * d)
	b2 := s.boot.Add(-4 * d)
	boots := []model.BootEntry{
		{Index: -2, ID: "1d5e8a0c33b84f0f9a7e2b6c4d1e0f21", First: b1.Unix(), Last: b2.Add(-6 * time.Minute).Unix()},
		{Index: -1, ID: "7a2c9e4b51d64c3e8f0a1b2c3d4e5f60", First: b2.Unix(), Last: s.boot.Add(-3 * time.Minute).Unix()},
		{Index: 0, ID: "c4f1a9e27b3d4e5f8a6b7c8d9e0f1a2b", First: s.boot.Unix(), Last: time.Now().Unix()},
	}
	ev := model.SystemEvents{Boots: []model.BootEntry{}, Docker: []model.DockerEvent{}}
	for i, b := range boots {
		if b.Last >= since || (i+1 < len(boots) && boots[i+1].Last >= since) {
			ev.Boots = append(ev.Boots, b)
		}
	}
	now := time.Now()
	for _, e := range []model.DockerEvent{
		{Time: now.Add(-2*d - 3*time.Hour).Unix(), Action: "die", Name: "immich_machine_learning", ExitCode: "137"},
		{Time: now.Add(-2*d - 3*time.Hour + 40*time.Second).Unix(), Action: "die", Name: "immich_machine_learning", ExitCode: "137"},
		{Time: now.Add(-5 * time.Hour).Unix(), Action: "restart", Name: "paperless-webserver-1"},
	} {
		if e.Time >= since {
			ev.Docker = append(ev.Docker, e)
		}
	}
	return ev, nil
}

func aptBlock(start time.Time, cmd, user string, lines ...string) string {
	b := "Start-Date: " + start.Format("2006-01-02  15:04:05") + "\nCommandline: " + cmd + "\n"
	if user != "" {
		b += "Requested-By: " + user + "\n"
	}
	for _, l := range lines {
		b += l + "\n"
	}
	return b + "End-Date: " + start.Add(37*time.Second).Format("2006-01-02  15:04:05") + "\n\n"
}

func (s *Source) mockApt(now time.Time) []byte {
	day := func(n int, h, m int) time.Time {
		t := now.AddDate(0, 0, -n)
		return time.Date(t.Year(), t.Month(), t.Day(), h, m, 12, 0, time.Local)
	}
	return []byte(aptBlock(day(6, 6, 24), "/usr/bin/unattended-upgrade", "",
		"Upgrade: libssl3t64:amd64 (3.5.1-1, 3.5.1-1+deb13u1), openssl:amd64 (3.5.1-1, 3.5.1-1+deb13u1), openssl-provider-legacy:amd64 (3.5.1-1, 3.5.1-1+deb13u1)") +
		aptBlock(day(3, 21, 2), "apt-get install smartmontools nvme-cli", "alice (1026)",
			"Install: nvme-cli:amd64 (2.13-2), libnvme1t64:amd64 (1.13-2, automatic)") +
		aptBlock(day(1, 6, 18), "/usr/bin/unattended-upgrade", "",
			"Upgrade: tzdata:all (2025b-4, 2025c-0+deb13u1), linux-image-amd64:amd64 (6.12.57-1, 6.12.63-1), linux-image-6.12.63+deb13-amd64:amd64 (6.12.63-1)"))
}

func (s *Source) EventInput(ctx context.Context, since time.Time) timeline.Input {
	in := timeline.Input{Now: time.Now(), Since: since, Apt: [][]byte{s.mockApt(time.Now())}}
	in.System, _ = s.SystemEvents(ctx, since.Unix())
	in.BootAttempt = model.BootAttempt{Present: true, Value: "0", Since: s.boot.Add(95 * time.Second).Unix()}
	in.Snapshots = s.Snapshots(ctx)
	in.Audit, _ = s.AuditTail(ctx, 5000)
	in.Melder = s.Melder(ctx)
	in.ImageDetections = s.imageDetections()
	return in
}

// ---------------- system ----------------

func (s *Source) SystemDMI(context.Context) (model.DMI, error) {
	return model.DMI{Vendor: "Example Corp.", Product: "DS218+", Version: "1.0", Serial: "MOCK00SERIAL", Board: "DS218+",
		BIOS: "M.204", BIOSDate: "04/29/2021"}, nil
}

func (s *Source) SystemDetails(ctx context.Context, version string) model.SystemDetails {
	info := s.Info(ctx)
	dmi, _ := s.SystemDMI(ctx)
	return model.SystemDetails{Hostname: info.Hostname, OS: info.OS, Kernel: info.Kernel, Arch: info.Arch,
		CPUModel: info.CPUModel, Cores: info.Cores, MemTotal: info.Mem.Total, Uptime: info.Uptime, BootTime: info.BootTime,
		Model: s.cfg.Hardware.Model, DMI: dmi, Version: version,
		BootAttempt: model.BootAttempt{Present: true, Value: "0", Since: s.boot.Add(95 * time.Second).Unix()}}
}

// ---------------- nasmelder ----------------

func (s *Source) Melder(context.Context) model.MelderStatus {
	now := time.Now()
	ts := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	gen := now.Add(-time.Duration(now.Unix()%300) * time.Second)
	checks := []model.MelderCheck{
		{Key: "snapshots.video", Check: "snapshots", CheckLabel: "Snapshots", Level: "warn", Title: "Snapshots von video veraltet",
			Text: "Neuester Snapshot vor 26 h (erlaubt: 3 h)", Action: "btrbk-Konfiguration für video prüfen",
			Since: ts(23 * time.Hour), LastCheck: gen.Format(time.RFC3339), Notified: "warn"},
		{Key: "updates", Check: "updates", CheckLabel: "Updates", Level: "info", Title: "2 Updates verfügbar",
			Text: "tzdata, libc-bin", Since: ts(5 * time.Hour), LastCheck: gen.Format(time.RFC3339), Notified: "ok"},
	}
	for _, c := range []struct{ key, check, label, title string }{
		{"smart.sda", "smart", "SMART", "SSD sda in Ordnung"}, {"fs./volume1", "filesystem", "Dateisysteme", "/volume1 zu 34 % belegt"},
		{"systemd", "systemd", "Dienste", "Alle Dienste laufen"}, {"hardware", "hardware", "Hardware", "CPU 41 °C, SSD 33 °C"},
		{"docker", "docker", "Container", "13 Container laufen"}, {"vms", "vms", "VMs", "homeassistant läuft"},
	} {
		checks = append(checks, model.MelderCheck{Key: c.key, Check: c.check, CheckLabel: c.label, Level: "ok", Title: c.title,
			Since: ts(3 * 24 * time.Hour), LastCheck: gen.Format(time.RFC3339), Notified: "ok"})
	}
	return model.MelderStatus{Available: true, File: s.cfg.Melder.Status, Age: math.Round(now.Sub(gen).Seconds()),
		Generated: gen.Format(time.RFC3339), NextCheck: gen.Add(5 * time.Minute).Format(time.RFC3339), Level: "warn",
		Counts: map[string]int{"ok": 6, "info": 1, "warn": 1, "critical": 0},
		Notify: map[string]any{"channels": []string{"ntfy"}, "min_level": "warn", "quiet_hours": "22:00-07:00"},
		Checks: checks}
}

func (s *Source) MelderSettings(context.Context) (model.MelderSettings, error) {
	st := s.v04()
	st.mu.Lock()
	defer st.mu.Unlock()
	ch := st.channels
	ch.Ntfy.Tags = append([]string{}, ch.Ntfy.Tags...)
	ch.Mail.To = append([]string{}, ch.Mail.To...)
	ch.Ntfy.TokenSet, ch.Mail.PasswordSet = st.tokenSet, st.passSet
	return model.MelderSettings{Available: true, File: s.cfg.Melder.Config, Unit: s.cfg.Melder.Unit, Channels: ch}, nil
}

func (s *Source) MelderSave(ctx context.Context, ch model.MelderChannels) (err error) {
	defer func() { s.audit(ctx, "melder.save", map[string]any{"channels": structMap(ch)}, err, "") }()
	st := s.v04()
	st.mu.Lock()
	defer st.mu.Unlock()
	tokenSet := ch.Ntfy.Token != "" || (st.tokenSet && !ch.Ntfy.ClearTok)
	passSet := ch.Mail.Password != "" || (st.passSet && !ch.Mail.ClearPass)
	if err := melder.Validate(ch, tokenSet, passSet); err != nil {
		return err
	}
	ch.Ntfy.Token, ch.Mail.Password, ch.Ntfy.ClearTok, ch.Mail.ClearPass = "", "", false, false
	if ch.Ntfy.Tags == nil {
		ch.Ntfy.Tags = []string{}
	}
	if ch.Mail.To == nil {
		ch.Mail.To = []string{}
	}
	st.channels, st.tokenSet, st.passSet = ch, tokenSet, passSet
	return nil
}

func (s *Source) MelderTest(ctx context.Context, channel string) (res model.MelderTest, err error) {
	defer func() { s.audit(ctx, "melder.test", map[string]any{"channel": channel}, err, "") }()
	st := s.v04()
	st.mu.Lock()
	ch := st.channels
	st.mu.Unlock()
	switch channel {
	case "ntfy":
		if !ch.Ntfy.Enabled {
			return model.MelderTest{Output: "ntfy ist nicht eingeschaltet ([ntfy] enabled = false)"}, nil
		}
		return model.MelderTest{OK: true, Output: "Testnachricht an " + ch.Ntfy.URL + "/" + ch.Ntfy.Topic + " gesendet (simuliert)"}, nil
	case "mail":
		if !ch.Mail.Enabled {
			return model.MelderTest{Output: "Mail ist nicht eingeschaltet ([mail] enabled = false)"}, nil
		}
		return model.MelderTest{OK: true, Output: "Testmail an " + strings.Join(ch.Mail.To, ", ") + " gesendet (simuliert)"}, nil
	}
	return model.MelderTest{}, model.Errorf(model.KindInvalid, "channel must be ntfy or mail")
}

// structMap turns a struct into the map form the audit log cleans.
func structMap(v any) map[string]any {
	m := map[string]any{}
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &m)
	return m
}

// ---------------- app catalogue ----------------

func (s *Source) catalogTemplates() []catalog.Template {
	ts, _ := catalog.Load(catalogFiles.Files)
	return ts
}

func (s *Source) CatalogState(context.Context) (model.Catalog, error) {
	st := s.v04()
	s.mu.Lock()
	cts := append([]model.Container(nil), s.containers...)
	s.mu.Unlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	k := model.Catalog{Available: true, AppsDir: s.cfg.Catalog.AppsDir, Apps: []model.CatalogApp{}, SSOAvailable: true, HostArch: catalog.HostArch(),
		Issuer: "https://nas.example.org:5001"}
	u := catalog.Usage{Reserved: s.cfg.Catalog.ReservedPorts, Containers: cts, Others: map[string][]catalog.Port{}}
	ts := s.catalogTemplates()
	for _, t := range ts {
		if mk := st.apps[t.Meta.ID]; mk != nil && !mk.Removed {
			u.Others[t.Meta.ID] = t.Meta.PortList()
		}
	}
	for _, t := range ts {
		a := t.App()
		a.RunsHere = t.Meta.RunsOn(catalog.HostArch())
		dir := s.cfg.Catalog.AppsDir + "/" + t.Meta.ID
		mk := st.apps[t.Meta.ID]
		if mk != nil || st.foreign[t.Meta.ID] {
			a.DataPresent, a.Dir = true, dir
		}
		if mk != nil && !mk.Removed {
			a.Installed, a.InstalledAt = true, mk.InstalledAt
			a.Customization = s.mockCustomization(st, t)
			if a.Backup != nil {
				a.Backup.LastDump = mockDump(t.Meta.ID, time.Now())
			}
		}
		for _, c := range cts {
			if c.Project == t.Meta.ID {
				a.Containers++
				if c.State == "running" {
					a.Running++
				}
			}
		}
		if !a.Installed {
			a.Conflicts = catalog.Conflicts(t.Meta, map[string]string{"DNS_BIND": "192.168.1.52"}, u)
			if st.foreign[t.Meta.ID] {
				a.Conflicts = append(a.Conflicts, "folder "+dir+" (not created by the catalogue)")
			}
		}
		k.Apps = append(k.Apps, a)
	}
	return k, nil
}

func (s *Source) CatalogInstall(ctx context.Context, id string, accept bool) (ref model.JobRef, err error) {
	defer func() { s.audit(ctx, "catalog.install", map[string]any{"name": id, "accept": accept}, err, ref.Job) }()
	k, _ := s.CatalogState(ctx)
	var app *model.CatalogApp
	for i := range k.Apps {
		if k.Apps[i].ID == id {
			app = &k.Apps[i]
		}
	}
	switch {
	case !catalog.ValidID(id):
		return ref, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	case app == nil:
		return ref, model.Errorf(model.KindNotFound, "app %q is not in the catalogue", id)
	case !app.RunsHere:
		return ref, model.Errorf(model.KindInvalid, "%s does not run on this device: the image exists for %v, the device is %s", app.Name, app.Arch, k.HostArch)
	case app.NeedsAck && !accept:
		return ref, model.Errorf(model.KindInvalid, "this app needs the notice to be accepted (accept_notice)")
	case app.Installed:
		return ref, model.Errorf(model.KindConflict, "%s is already installed", app.Name)
	case s.v04().foreign[id]:
		return ref, model.Errorf(model.KindConflict, "%s already exists and was not created by the catalogue – move or rename it first", app.Dir)
	case len(app.Conflicts) > 0:
		return ref, model.Errorf(model.KindConflict, "ports already in use: %s", strings.Join(app.Conflicts, ", "))
	}
	st := s.v04()
	st.mu.Lock()
	st.apps[id] = &catalog.Marker{ID: id, Image: app.Image, InstalledAt: time.Now().Unix(), InstalledBy: actorName(ctx)}
	st.mu.Unlock()
	dir := app.Dir
	if dir == "" {
		dir = s.cfg.Catalog.AppsDir + "/" + id
	}
	lines := []string{"$ docker compose -f " + dir + "/compose.yaml --project-directory " + dir + " -p " + id + " --env-file " + dir + "/.env pull --quiet",
		"Images werden geladen / pulling images … (10 s)", "$ docker compose … up -d --quiet-pull",
		" Network " + id + "_default  Creating", " Network " + id + "_default  Created",
		" Container " + id + "-" + id + "-1  Creating", " Container " + id + "-" + id + "-1  Started", "",
		fmt.Sprintf("%s läuft: %s://<NAS>:%d%s", app.Name, app.WebScheme, app.WebPort, app.WebPath)}
	var creds []model.Credential
	for _, e := range app.Env {
		if id == "opencloud" && e.Name == "ADMIN_PASSWORD" {
			creds = append(creds, model.Credential{Name: e.Name, Value: "Simul8tionPw4Demo", Description: e.Description})
			lines = append(lines, "ADMIN_PASSWORD: steht in der Antwort der Installation (nicht im Protokoll) / shown in the install answer, not logged")
		}
	}
	if app.Notice != "" {
		lines = append(lines, "Hinweis: "+app.Notice)
	}
	lines = append(lines, "(simuliert – es wurde nichts installiert)")
	ports := []string{}
	for _, p := range app.Ports {
		n, proto, _ := strings.Cut(p, "/")
		ports = append(ports, n+"→"+n+"/"+proto)
	}
	run := fakeJob(lines, 250*time.Millisecond, "")
	wrapped := func(ctx context.Context, emit func(string)) error {
		if err := run(ctx, emit); err != nil {
			return err
		}
		s.mu.Lock()
		s.containers = append(s.containers, model.Container{ID: fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff),
			Name: id + "-" + id + "-1", Image: app.Image, State: "running", Status: "Up 1 second", Created: time.Now().Unix(),
			Project: id, Service: id, WorkDir: dir, Ports: ports})
		s.mu.Unlock()
		return nil
	}
	ref, err = s.start(ctx, "katalog", "App "+id+": installieren", "katalog:"+id, wrapped, dir)
	ref.Credentials = creds
	return ref, err
}

func (s *Source) CatalogRemove(ctx context.Context, id string, deleteData bool, confirm string, removeImage bool) (ref model.JobRef, err error) {
	defer func() {
		s.audit(ctx, "catalog.remove", map[string]any{"name": id, "delete_data": deleteData, "confirm": confirm,
			"remove_image": removeImage}, err, ref.Job)
	}()
	if !catalog.ValidID(id) {
		return ref, model.Errorf(model.KindInvalid, "invalid app id %q", id)
	}
	st := s.v04()
	st.mu.Lock()
	mk := st.apps[id]
	foreign := st.foreign[id]
	st.mu.Unlock()
	dir := s.cfg.Catalog.AppsDir + "/" + id
	switch {
	case mk == nil && foreign:
		return ref, model.Errorf(model.KindDenied, "%s was not created by the catalogue – not touched", dir)
	case mk == nil:
		return ref, model.Errorf(model.KindNotFound, "%s is not installed", id)
	case deleteData && confirm != id:
		return ref, model.Errorf(model.KindInvalid, "type the app id %q to confirm deleting its data", id)
	case !deleteData && mk.Removed:
		return ref, model.Errorf(model.KindConflict, "%s is already removed (data kept)", id)
	}
	lines := []string{"$ docker compose -f " + dir + "/compose.yaml --project-directory " + dir + " -p " + id + " --env-file " + dir + "/.env down --remove-orphans",
		" Container " + id + "-" + id + "-1  Stopping", " Container " + id + "-" + id + "-1  Removed", " Network " + id + "_default  Removed"}
	if deleteData {
		lines = append(lines, "Lösche / deleting "+dir)
	} else {
		lines = append(lines, "Daten bleiben erhalten / data kept: "+dir)
	}
	if removeImage {
		lines = append(lines, "Image gelöscht / image removed: "+mk.Image)
	}
	lines = append(lines, "(simuliert)")
	run := fakeJob(lines, 250*time.Millisecond, "")
	wrapped := func(ctx context.Context, emit func(string)) error {
		if err := run(ctx, emit); err != nil {
			return err
		}
		s.mu.Lock()
		kept := s.containers[:0]
		for _, c := range s.containers {
			if c.Project != id {
				kept = append(kept, c)
			}
		}
		s.containers = kept
		s.mu.Unlock()
		st.mu.Lock()
		if deleteData {
			delete(st.apps, id)
		} else {
			mk.Removed, mk.RemovedAt = true, time.Now().Unix()
		}
		st.mu.Unlock()
		return nil
	}
	title := "App " + id + ": entfernen"
	if deleteData {
		title += " (mit Daten)"
	}
	return s.start(ctx, "katalog", title, "katalog:"+id, wrapped, dir)
}

func actorName(ctx context.Context) string {
	a, _ := priv.ActorFrom(ctx)
	return a.User
}

// ---------------- VM consoles ----------------

func (s *Source) runningVM(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.vms {
		if v.Name == name {
			if v.State != "running" {
				return model.Errorf(model.KindBusy, "VM %s is not running (%s)", name, v.State)
			}
			return nil
		}
	}
	return model.Errorf(model.KindNotFound, "failed to get domain '%s'", name)
}

func (s *Source) VMDisplay(ctx context.Context, name string) (t model.VNCTarget, err error) {
	defer func() { s.audit(ctx, "vm.display", map[string]any{"name": name}, err, "") }()
	if err := s.runningVM(name); err != nil {
		return t, err
	}
	return model.VNCTarget{Host: "127.0.0.1", Port: 5900}, nil
}

func (s *Source) VNCDial(ctx context.Context, name string) (net.Conn, error) {
	if _, err := s.VMDisplay(ctx, name); err != nil {
		return nil, err
	}
	a, b := net.Pipe()
	go fakeRFB(b, name+" (Simulation)")
	return a, nil
}

func (s *Source) VMSerial(ctx context.Context, name string) (rw io.ReadWriteCloser, err error) {
	err = s.runningVM(name)
	s.audit(ctx, "vm.serial", map[string]any{"name": name}, err, "")
	if err != nil {
		return nil, err
	}
	a, b := net.Pipe()
	go fakeSerial(b, name)
	return a, nil
}

// fakeSerial imitates a getty on ttyS0.
func fakeSerial(c net.Conn, host string) {
	defer c.Close()
	write := func(s string) bool { _, err := c.Write([]byte(s)); return err == nil }
	prompt := "\r\n" + host + " login: "
	if !write("\r\nDebian GNU/Linux 13 " + host + " ttyS0 (Simulation)\r\n" + prompt) {
		return
	}
	state, line := 0, ""
	buf := make([]byte, 256)
	for {
		n, err := c.Read(buf)
		if err != nil {
			return
		}
		for _, ch := range buf[:n] {
			switch {
			case ch == '\r' || ch == '\n':
				var ok bool
				switch {
				case state == 0 && line == "":
					ok = write(prompt)
				case state == 0:
					state = 1
					ok = write("\r\nPassword: ")
				default:
					state = 0
					ok = write("\r\n\r\nLogin incorrect (Simulation – keine echte VM)\r\n" + prompt)
				}
				line = ""
				if !ok {
					return
				}
			case ch == 0x7f || ch == 0x08:
				if len(line) > 0 {
					line = line[:len(line)-1]
					if state == 0 && !write("\b \b") {
						return
					}
				}
			case ch >= 0x20 && ch < 0x7f:
				line += string(ch)
				if state == 0 && !write(string(ch)) { // no echo for the password
					return
				}
			}
		}
	}
}

// fakeRFB is a minimal RFB 3.8 server (no authentication, raw encoding)
// that shows a test picture with a moving bar.
func fakeRFB(c net.Conn, name string) {
	defer c.Close()
	const w, h = 800, 480
	if _, err := c.Write([]byte("RFB 003.008\n")); err != nil {
		return
	}
	ver := make([]byte, 12)
	if _, err := io.ReadFull(c, ver); err != nil {
		return
	}
	c.Write([]byte{1, 1}) // one security type: None
	sec := make([]byte, 1)
	if _, err := io.ReadFull(c, sec); err != nil || sec[0] != 1 {
		return
	}
	c.Write([]byte{0, 0, 0, 0})                                // SecurityResult OK
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil { // ClientInit
		return
	}
	// pixel format: 32 bpp, depth 24, little endian, true colour, shifts 16/8/0
	pf := []byte{32, 24, 0, 1, 0, 255, 0, 255, 0, 255, 16, 8, 0, 0, 0, 0}
	init := binary.BigEndian.AppendUint16(nil, w)
	init = binary.BigEndian.AppendUint16(init, h)
	init = append(init, pf...)
	init = binary.BigEndian.AppendUint32(init, uint32(len(name)))
	if _, err := c.Write(append(init, name...)); err != nil {
		return
	}
	bigEndian, rs, gs, bs := false, uint(16), uint(8), uint(0)
	var wmu sync.Mutex
	frame := func(x0, y0, rw, rh int, tick int) error {
		msg := []byte{0, 0, 0, 1}
		for _, v := range []int{x0, y0, rw, rh} {
			msg = binary.BigEndian.AppendUint16(msg, uint16(v))
		}
		msg = binary.BigEndian.AppendUint32(msg, 0) // raw
		px := make([]byte, 0, rw*rh*4)
		for y := y0; y < y0+rh; y++ {
			for x := x0; x < x0+rw; x++ {
				r, g, b := 0x1e, 0x29, 0x3b // slate background
				switch {
				case y >= 420 && y < 440 && x >= 40 && x < 760: // progress track
					r, g, b = 0x33, 0x41, 0x55
					if x < 40+(tick*12)%720 {
						r, g, b = 0x38, 0xbd, 0xf8
					}
				case x >= 150 && x < 650 && y >= 90 && y < 370: // "screen"
					r, g, b = 0x0f+(y-90)/6, 0x17+(x-150)/8, 0x2a+(y-90)/4
					if (x/40+y/40)%2 == 0 {
						r, g, b = r+12, g+12, b+12
					}
				}
				var v uint32 = uint32(r)<<rs | uint32(g)<<gs | uint32(b)<<bs
				if bigEndian {
					px = binary.BigEndian.AppendUint32(px, v)
				} else {
					px = binary.LittleEndian.AppendUint32(px, v)
				}
			}
		}
		wmu.Lock()
		defer wmu.Unlock()
		_, err := c.Write(append(msg, px...))
		return err
	}
	tick := 0
	for {
		t := make([]byte, 1)
		if _, err := io.ReadFull(c, t); err != nil {
			return
		}
		switch t[0] {
		case 0: // SetPixelFormat
			b := make([]byte, 19)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			p := b[3:]
			bigEndian = p[2] != 0
			rs, gs, bs = uint(p[10]), uint(p[11]), uint(p[12])
		case 2: // SetEncodings
			b := make([]byte, 3)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			n := int(binary.BigEndian.Uint16(b[1:]))
			if _, err := io.ReadFull(c, make([]byte, 4*n)); err != nil {
				return
			}
		case 3: // FramebufferUpdateRequest
			b := make([]byte, 9)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			if b[0] == 0 {
				if frame(0, 0, w, h, tick) != nil {
					return
				}
				continue
			}
			time.Sleep(500 * time.Millisecond)
			tick++
			if frame(0, 420, w, 20, tick) != nil {
				return
			}
		case 4: // KeyEvent
			if _, err := io.ReadFull(c, make([]byte, 7)); err != nil {
				return
			}
		case 5: // PointerEvent
			if _, err := io.ReadFull(c, make([]byte, 5)); err != nil {
				return
			}
		case 6: // ClientCutText
			b := make([]byte, 7)
			if _, err := io.ReadFull(c, b); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(b[3:])
			if n > 1<<20 {
				return
			}
			if _, err := io.ReadFull(c, make([]byte, n)); err != nil {
				return
			}
		default:
			return
		}
	}
}

package mock

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"time"

	"nasportal/internal/journal"
	"nasportal/internal/model"
	"nasportal/internal/samba"
	"nasportal/internal/snapshots"
)

//go:embed smb.conf
var smbConf []byte

// Shares parses the embedded smb.conf with the real parser.
func (s *Source) Shares(context.Context) model.Shares {
	out := model.Shares{ConfigFile: "/etc/samba/smb.conf", Shares: []model.Share{}}
	s.mu.Lock()
	cur := s.currentConf()
	s.mu.Unlock()
	conf, err := samba.Parse(cur, nil)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	out.Available = true
	out.Global = conf.GlobalInfo()
	out.Shares = conf.Shares()
	out.NFSInstalled = true
	s.mu.Lock()
	for i := range out.Shares {
		if n, ok := s.admin().nfs[out.Shares[i].Name]; ok {
			n := n
			out.Shares[i].NFS = &n
		}
	}
	s.mu.Unlock()
	vol := &model.Filesystem{Mount: "/volume1", Device: "/dev/mapper/data", FSType: "btrfs",
		Size: 3_930_000_000_000, Used: 1_331_000_000_000, Avail: 2_590_000_000_000}
	root := &model.Filesystem{Mount: "/", Device: "/dev/mapper/system", FSType: "ext4",
		Size: 64 * give, Used: uint64(98 * give / 10), Avail: 51 * give}
	for i := range out.Shares {
		switch p := samba.StaticPrefix(out.Shares[i].Path); {
		case strings.HasPrefix(p, "/volume1"):
			out.Shares[i].FS = vol
		case p != "":
			out.Shares[i].FS = root
		}
	}
	now := time.Now()
	out.Status = model.SambaStatus{Available: true, Version: "4.22.4-Debian-4.22.4+dfsg-1~deb13u1", Sessions: 3,
		Connections: []model.SMBConnection{
			{Share: "homeassistant-backup", User: "homeassistant", Group: "users", Machine: "192.168.1.147", Address: "192.168.1.147",
				Protocol: "SMB3_11", Since: now.Add(-7*time.Hour - 12*time.Minute).Unix(), Encrypted: true, Signed: true},
			{Share: "photo", User: "svetlana", Group: "users", Machine: "192.168.1.41", Address: "192.168.1.41",
				Protocol: "SMB3_11", Since: now.Add(-23 * time.Minute).Unix(), Signed: true},
			{Share: "share", User: "alice", Group: "users", Machine: "192.168.1.30", Address: "192.168.1.30",
				Protocol: "SMB3_11", Since: now.Add(-2*time.Hour - 5*time.Minute).Unix(), Signed: true},
			{Share: "music", User: "alice", Group: "users", Machine: "192.168.1.30", Address: "192.168.1.30",
				Protocol: "SMB3_11", Since: now.Add(-2*time.Hour - 4*time.Minute).Unix(), Signed: true},
		}}
	return out
}

// mockSnapshotNames follows "24h 14d 8w 6m": hourly snapshots for a day,
// dailies at 04:00, Sunday weeklies and monthlies on the 1st. "video" has
// been stuck for five hours to show the warning.
func mockSnapshotNames(now time.Time) []string {
	var names []string
	add := func(group string, t time.Time) {
		names = append(names, group+"."+t.Format("20060102T1504"))
	}
	base := now.Truncate(time.Hour)
	seen := map[string]bool{}
	for _, g := range []string{"share", "photo", "music", "video", "homeassistant-backup", "homes"} {
		last := base
		if g == "video" {
			last = base.Add(-5 * time.Hour)
		}
		for h := 0; h < 24; h++ {
			add(g, last.Add(-time.Duration(h)*time.Hour))
		}
		day := time.Date(last.Year(), last.Month(), last.Day(), 4, 0, 0, 0, time.Local)
		for d := 1; d <= 14; d++ {
			add(g, day.AddDate(0, 0, -d))
		}
		for w, d := 0, day.AddDate(0, 0, -15); w < 8; d = d.AddDate(0, 0, -1) {
			if d.Weekday() == time.Sunday {
				add(g, d)
				w++
			}
		}
		for m, d := 0, day.AddDate(0, 0, -71); m < 6; d = d.AddDate(0, 0, -1) {
			if d.Day() == 1 {
				add(g, d)
				m++
			}
		}
	}
	out := names[:0]
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return append(out, "lost+found")
}

func (s *Source) Snapshots(context.Context) model.Snapshots {
	now := time.Now()
	c := s.cfg.Snapshots
	out := model.Snapshots{Available: true, Dir: c.Dir, Retention: c.Retention, MaxAgeHours: c.MaxAgeHours}
	s.mu.Lock()
	names := s.allSnapNames(now)
	s.mu.Unlock()
	out.Groups, out.Unknown = snapshots.Group(names, now, time.Duration(c.MaxAgeHours)*time.Hour, time.Local)
	for _, g := range out.Groups {
		out.Total += g.Count
	}
	if c.Timer != "" {
		h := now.Truncate(time.Hour)
		out.Timer = &model.TimerInfo{Unit: c.Timer, Found: true, Active: "active", Last: h.Unix() + 7, Next: h.Add(time.Hour).Unix()}
	}
	return out
}

func (s *Source) Network(context.Context) model.Network {
	s.mu.Lock()
	rx, tx := uint64(s.rxTotal), uint64(s.txTotal)
	s.mu.Unlock()
	return model.Network{
		Hostname: "nas1",
		Interfaces: []model.NetInterface{
			{Name: "br0", Index: 4, Kind: "bridge", State: "up", Carrier: true, MAC: "00:11:32:aa:bb:cc", MTU: 1500,
				Ports: []string{"eth0"}, IPv4: []string{"192.168.1.52/24"},
				IPv6:        []string{"2003:e1:3f0b:7a00:211:32ff:feaa:bbcc/64", "fd00::211:32ff:feaa:bbcc/64", "fe80::211:32ff:feaa:bbcc/64"},
				NetworkFile: "/etc/systemd/network/20-br0.network", RXBytes: rx, TXBytes: tx},
			{Name: "eth0", Index: 2, Kind: "ethernet", State: "up", Carrier: true, MAC: "00:11:32:aa:bb:cc", MTU: 1500,
				SpeedMbps: 1000, Master: "br0", IPv4: []string{}, IPv6: []string{},
				NetworkFile: "/etc/systemd/network/10-eth0.network", RXBytes: rx + 81_000_000, TXBytes: tx + 12_000_000},
			{Name: "eth1", Index: 3, Kind: "ethernet", State: "down", MAC: "00:11:32:aa:bb:cd", MTU: 1500,
				IPv4: []string{}, IPv6: []string{}},
		},
		Gateway4: &model.Route{Gateway: "192.168.1.1", Dev: "br0", Metric: 1024},
		Gateway6: &model.Route{Gateway: "fe80::3ea6:2fff:fe11:2233", Dev: "br0", Metric: 1024},
		DNS: model.DNSInfo{Servers: []string{"127.0.0.53"}, Search: []string{"fritz.box"}, Resolver: "systemd-resolved",
			Upstream: []string{"192.168.1.1", "fd00::3ea6:2fff:fe11:2233"}},
	}
}

func (s *Source) LogUnits() []string { return s.cfg.Services.Units }

// Logs invents a plausible journal per unit, with a few warnings and errors.
func (s *Source) Logs(_ context.Context, unit string, lines int) ([]model.LogLine, error) {
	if !journal.Allowed(unit, s.cfg.Services.Units) {
		return nil, model.Errorf(model.KindInvalid, "unit %q is not in [services].units", unit)
	}
	if lines < 1 || lines > journal.MaxLines {
		lines = 200
	}
	type msg struct {
		priority int
		text     string
	}
	identity := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(unit, ".service"), ".socket"), ".timer")
	msgs := []msg{{6, "Started " + unit + "."}, {6, "Reloading configuration"}, {6, "Running normally"}}
	switch identity {
	case "smbd":
		msgs = []msg{
			{6, "smbd version 4.22.4-Debian-4.22.4+dfsg-1~deb13u1 started."},
			{6, "[2026/11/28 09:01:02.123456,  2] ../../source3/auth/auth.c:344(auth_check_ntlm_password) check_ntlm_password:  authentication for user [alice] -> [alice] -> [alice] succeeded"},
			{4, "[2026/11/28 07:12:44.000123,  0] ../../source3/smbd/smb2_server.c:4071 smbd_smb2_request_error_ex: idx[1] status[NT_STATUS_ACCESS_DENIED] || at ../../source3/smbd/smb2_create.c:353"},
			{3, "[2026/11/28 06:58:10.554321,  0] ../../source3/auth/auth.c:344(auth_check_ntlm_password) check_ntlm_password:  Authentication for user [gast] -> [gast] FAILED with error NT_STATUS_WRONG_PASSWORD"},
			{6, "STATUS=daemon 'smbd' finished starting up and ready to serve connections"},
		}
	case "docker":
		msgs = []msg{
			{6, "level=info msg=\"Container started\" container=immich_server"},
			{6, "level=info msg=\"ignoring event\" module=libcontainerd namespace=moby topic=/tasks/delete"},
			{4, "level=warning msg=\"Health check for container 3f2a9c1b2d4e error: context deadline exceeded\""},
			{6, "level=info msg=\"Loading containers: done.\""},
		}
	case "btrbk":
		msgs = []msg{
			{6, "Starting btrbk.service - btrbk snapshots..."},
			{6, "--------------------------------------------------------------------------------"},
			{6, "Backup Summary (btrbk command line client, version 0.32.6)"},
			{6, "    Date:   " + time.Now().Format("Mon Jan  2 15:04:05 2006")},
			{6, "+++ /volume1/.snapshots/share." + time.Now().Truncate(time.Hour).Format("20060102T1504")},
			{4, "WARNING: Skipping subvolume \"/volume1/video\": snapshot already exists (locked)"},
			{6, "Finished btrbk.service - btrbk snapshots."},
		}
	case "ds218plus-hw":
		msgs = []msg{{6, "Befehl: fan 40"}, {6, "Befehl: auto"}, {6, "Reset-Taste gedrückt (ignoriert)"}, {6, "Befehl: led-test"}}
	case "nfs-server":
		msgs = []msg{{6, "Stopped nfs-server.service - NFS server and services."}}
	case "unattended-upgrades":
		msgs = []msg{{6, "Started unattended-upgrades.service - Unattended Upgrades Shutdown."}}
	}
	n := lines
	if n > 120 {
		n = 120
	}
	start := time.Now().Add(-time.Duration(n) * 7 * time.Minute)
	out := make([]model.LogLine, 0, n)
	for i := 0; i < n; i++ {
		m := msgs[(i*11+len(identity))%len(msgs)] // 11 is coprime to every list length used here
		out = append(out, model.LogLine{T: start.Add(time.Duration(i) * 7 * time.Minute).UnixMilli(), Priority: m.priority,
			Identity: identity, PID: fmt.Sprint(800 + len(identity)*13), Msg: m.text})
	}
	return out, nil
}

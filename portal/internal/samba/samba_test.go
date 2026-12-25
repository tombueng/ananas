package samba

import (
	"os"
	"strings"
	"testing"
)

func load(t *testing.T) Conf {
	t.Helper()
	data, err := os.ReadFile("../mock/smb.conf")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestParseRealLayout(t *testing.T) {
	c := load(t)
	shares := c.Shares()
	names := []string{}
	byName := map[string]int{}
	for i, s := range shares {
		names = append(names, s.Name)
		byName[s.Name] = i
	}
	want := "ActiveBackupforBusiness Backup-Remote docker home homeassistant-backup homes music photo share surveillance video web web_packages"
	if strings.Join(names, " ") != want {
		t.Fatalf("shares:\n got %s\nwant %s", strings.Join(names, " "), want)
	}
	bi := shares[byName["Backup-Remote"]]
	if bi.Browseable || strings.Join(bi.ValidUsers, ",") != "remote-backup" || bi.Path != "/volume1/Backup-Remote" {
		t.Errorf("Backup-Remote: %+v", bi)
	}
	if d := shares[byName["docker"]]; d.Browseable {
		t.Errorf("docker must be hidden")
	}
	home := shares[byName["home"]]
	if !home.PerUser || home.Path != "/srv/samba-home/%U" || !home.Browseable {
		t.Errorf("home: %+v", home)
	}
	ha := shares[byName["homeassistant-backup"]]
	if strings.Join(ha.ValidUsers, " ") != "alice homeassistant" {
		t.Errorf("homeassistant-backup valid users: %v", ha.ValidUsers)
	}
	if h := shares[byName["homes"]]; h.Special != "homes" || h.Browseable || !h.PerUser {
		t.Errorf("homes: %+v", h)
	}
	ph := shares[byName["photo"]]
	if !ph.HideUnreadable || ph.ValidUsers[0] != "@administrators" {
		t.Errorf("photo: %+v", ph)
	}
	s := shares[byName["share"]]
	if !s.Recycle || s.RecycleRepo != "#recycle" || !s.ShadowCopy {
		t.Errorf("share: %+v", s)
	}
	// global "read only = no" is the default for all shares ...
	if shares[byName["music"]].ReadOnly {
		t.Error("music should inherit read only = no from [global]")
	}
	// ... "writeable = no" is the inverse synonym
	if !shares[byName["surveillance"]].ReadOnly {
		t.Error("surveillance: writeable = no must mean read only")
	}
	// global vfs objects (fruit) do not count as recycle/shadow copy
	if shares[byName["music"]].Recycle || shares[byName["music"]].ShadowCopy {
		t.Error("music: no recycle/shadow copy expected")
	}
	if shares[byName["web"]].Browseable {
		t.Error("web: browsable = no (synonym) must hide the share")
	}
	if shares[byName["web_packages"]].Available {
		t.Error("web_packages: available = no")
	}
	g := c.GlobalInfo()
	if g.Workgroup != "WORKGROUP" || g.MinProtocol != "SMB2_10" || g.NetbiosName != "NAS1" {
		t.Errorf("global: %+v", g)
	}
}

func TestParseDetails(t *testing.T) {
	src := "workgroup = X\n[A]\n path = /a \\\n/b\n   Valid   Users = a,b  @g\n include = /inc.conf\n[printers]\n printable = yes\n[print$]\n path = /p\n[B]\n path = /b\n vfs objects = recycle\n"
	c, err := Parse([]byte(src), func(p string) ([]byte, error) {
		if p != "/inc.conf" {
			t.Errorf("include %q", p)
		}
		return []byte("comment = from include\n"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sh := c.Shares()
	if len(sh) != 2 {
		t.Fatalf("printers must be skipped: %+v", sh)
	}
	if sh[0].Path != "/a /b" || strings.Join(sh[0].ValidUsers, "|") != "a|b|@g" || sh[0].Comment != "from include" {
		t.Errorf("A: %+v", sh[0])
	}
	if !sh[0].ReadOnly || !sh[0].Browseable {
		t.Error("samba defaults: read only = yes, browseable = yes")
	}
	if sh[1].RecycleRepo != ".recycle" {
		t.Errorf("default recycle repository: %q", sh[1].RecycleRepo)
	}
	if c.Global["workgroup"] != "X" {
		t.Error("parameters before the first section belong to [global]")
	}
	if _, err := Parse([]byte("[broken\n"), nil); err == nil {
		t.Error("broken header accepted")
	}
}

func TestStaticPrefix(t *testing.T) {
	for in, want := range map[string]string{"/srv/samba-home/%U": "/srv/samba-home", "/srv/h_%U": "/srv", "/volume1/share/": "/volume1/share", "%H": "", "": ""} {
		if got := StaticPrefix(in); got != want {
			t.Errorf("StaticPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

const statusSample = `{
  "timestamp": "2026-11-28T10:15:00.000000+0100",
  "version": "4.22.4-Debian-4.22.4+dfsg-1~deb13u1",
  "smb_conf": "/etc/samba/smb.conf",
  "sessions": {
    "3420373843": {"session_id": "3420373843", "uid": 1026, "gid": 100, "username": "alice", "groupname": "users",
      "remote_machine": "192.168.1.30", "hostname": "ipv4:192.168.1.30:51234", "session_dialect": "SMB3_11",
      "encryption": {"cipher": "-", "degree": "none"}, "signing": {"cipher": "AES-128-GMAC", "degree": "partial"}},
    "11": {"session_id": "11", "username": "homeassistant", "groupname": "users", "remote_machine": "192.168.1.147",
      "hostname": "ipv4:192.168.1.147:40112", "session_dialect": "SMB3_11",
      "encryption": {"cipher": "AES-128-GCM", "degree": "full"}, "signing": {"cipher": "-", "degree": "none"}}
  },
  "tcons": {
    "1": {"service": "share", "session_id": "3420373843", "machine": "192.168.1.30", "connected_at": "2026-11-28T09:01:02.123456+01:00",
      "encryption": {"cipher": "-", "degree": "none"}, "signing": {"cipher": "-", "degree": "none"}},
    "2": {"service": "IPC$", "session_id": "3420373843", "machine": "192.168.1.30", "connected_at": "2026-11-28T09:01:02+01:00"},
    "3": {"service": "homeassistant-backup", "session_id": "11", "machine": "192.168.1.147", "connected_at": "2026-11-28T03:00:00+01:00"}
  },
  "open_files": {}
}`

func TestParseStatus(t *testing.T) {
	st, err := ParseStatus([]byte(statusSample))
	if err != nil {
		t.Fatal(err)
	}
	if !st.Available || st.Sessions != 2 || len(st.Connections) != 2 || !strings.HasPrefix(st.Version, "4.22") {
		t.Fatalf("status: %+v", st)
	}
	ha, sh := st.Connections[0], st.Connections[1]
	if ha.Share != "homeassistant-backup" || ha.User != "homeassistant" || !ha.Encrypted || ha.Address != "192.168.1.147" {
		t.Errorf("ha: %+v", ha)
	}
	if sh.User != "alice" || sh.Protocol != "SMB3_11" || !sh.Signed || sh.Encrypted || sh.Since == 0 {
		t.Errorf("share: %+v", sh)
	}
	if _, err := ParseStatus([]byte("smbd not running")); err == nil {
		t.Error("garbage accepted")
	}
	if a := addressOf("ipv6:fe80::1:445"); a != "fe80::1" {
		t.Errorf("ipv6 address: %q", a)
	}
}

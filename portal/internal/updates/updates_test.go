package updates

import "testing"

func TestParseSimulate(t *testing.T) {
	out := []byte(`Reading package lists...
Building dependency tree...
Calculating upgrade...
The following packages will be upgraded:
  libssl3t64 openssl tzdata
3 upgraded, 0 newly installed, 0 to remove and 0 not upgraded.
Inst libssl3t64 [3.5.1-1] (3.5.1-1+deb13u1 Debian-Security:13/stable-security [amd64])
Inst openssl [3.5.1-1] (3.5.1-1+deb13u1 Debian-Security:13/stable-security [amd64]) []
Inst tzdata [2025b-4] (2025c-0+deb13u1 Debian:13.3/stable [all])
Inst newpkg (1.0-1 Debian:13.3/stable [amd64])
Conf libssl3t64 (3.5.1-1+deb13u1 Debian-Security:13/stable-security [amd64])
`)
	p := ParseSimulate(out)
	if len(p) != 4 {
		t.Fatalf("got %d: %+v", len(p), p)
	}
	if p[0].Name != "libssl3t64" || p[0].From != "3.5.1-1" || p[0].To != "3.5.1-1+deb13u1" || !p[0].Security {
		t.Errorf("p0: %+v", p[0])
	}
	if p[2].Security || p[2].Suite != "Debian:13.3/stable" {
		t.Errorf("p2: %+v", p[2])
	}
	if p[3].From != "" || p[3].Name != "newpkg" {
		t.Errorf("p3: %+v", p[3])
	}
}

func TestParseUnattendedLog(t *testing.T) {
	log := []byte(`2026-11-26 06:10:01,100 INFO Starting unattended upgrades script
2026-11-26 06:10:01,200 INFO Allowed origins are: origin=Debian,codename=trixie,label=Debian-Security
2026-11-26 06:10:05,300 INFO No packages found that can be upgraded unattended and no pending auto-removals
2026-11-27 06:25:01,123 INFO Starting unattended upgrades script
2026-11-27 06:25:02,000 INFO Packages that will be upgraded: libssl3t64 openssl
2026-11-27 06:25:40,000 INFO All upgrades installed
`)
	u := ParseUnattendedLog(log)
	if u.Result != "installed" || len(u.Lines) != 3 || u.LastRun == 0 {
		t.Fatalf("got %+v", u)
	}
	if u := ParseUnattendedLog([]byte("")); u.LastRun != 0 {
		t.Fatal("empty log")
	}
}

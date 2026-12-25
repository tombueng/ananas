package assistants

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// `wg show all dump` (private key replaced by a placeholder)
const wgDump = "wg-nas2\tPRIVATERSCHLUESSELNIEZEIGEN0000000000000000=\tAbCdEfGhIjKlMnOpQrStUvWxYz0123456789ABCDEF0=\t51820\toff\n" +
	"wg-nas2\t3AzQNWqV4httbLdUMCZXDIpQrWrGCfhI7OkiipKu21s=\t(none)\t192.168.1.107:59794\t10.213.218.2/32\t1796044165\t39576103796\t79094947396\toff\n" +
	"wg0\tX\tY\t1\toff\n"

func TestParseWGDump(t *testing.T) {
	now := time.Unix(1796044165+60, 0)
	l := ParseWGDump(wgDump, now)
	if len(l) != 1 || l[0].Name != "wg-nas2" || l[0].Port != 51820 || l[0].Key != "AbCdEfGhIjKlMnOpQrStUvWxYz0123456789ABCDEF0=" || len(l[0].Peers) != 1 {
		t.Fatalf("%+v", l)
	}
	p := l[0].Peers[0]
	if p.Endpoint != "192.168.1.107:59794" || p.Networks[0] != "10.213.218.2/32" || p.Received != 39576103796 || p.Sent != 79094947396 ||
		!p.Connected || p.Keepalive != 0 {
		t.Fatalf("peer %+v", p)
	}
	if strings.Contains(strings.Join([]string{l[0].Name, l[0].Key, p.Key}, " "), "PRIVATER") {
		t.Fatal("private key was taken over")
	}
	if ParseWGDump(wgDump, now.Add(10*time.Minute))[0].Peers[0].Connected {
		t.Error("alter Handschlag gilt als verbunden")
	}
	if ParseTC("qdisc noqueue 0: root refcnt 2 \n") != "" {
		t.Error("noqueue als Drossel")
	}
	if got := ParseTC("qdisc tbf 8001: root refcnt 2 rate 20Mbit burst 64Kb lat 50ms \n"); got != "tbf 20Mbit" {
		t.Errorf("tbf: %q", got)
	}
}

// Sample systemctl output
const (
	unitsJSON  = `[{"unit":"kopia-nach-nas2-pruefen.service","load":"loaded","active":"inactive","sub":"dead","job":"","description":"Sicherung nach-nas2 prüfen (Stichprobe)"},{"unit":"kopia-nach-nas2.service","load":"loaded","active":"activating","sub":"start","job":"start","description":"Sicherung nach-nas2 (Kopia nach 10.213.218.2)"},{"unit":"kopia-nach-nas2-pruefen.timer","load":"loaded","active":"active","sub":"waiting","job":"","description":"Sicherung nach-nas2 wöchentlich prüfen"},{"unit":"kopia-nach-nas2.timer","load":"loaded","active":"active","sub":"waiting","job":"","description":"Sicherung nach-nas2 täglich"},{"unit":"tunnel-nas2-upnp.timer","load":"loaded","active":"active","sub":"waiting","job":"","description":"UPnP"}]`
	timersJSON = `[{"next":1796044506014694,"left":1796044506014694,"last":1796043305981813,"passed":209303129605,"unit":"tunnel-nas2-upnp.timer","activates":"tunnel-nas2-upnp.service"},{"next":1796085786391971,"left":1796085786391971,"last":0,"passed":0,"unit":"kopia-nach-nas2.timer","activates":"kopia-nach-nas2.service"}]`
	showText   = "Id=kopia-nach-nas2-pruefen.service\nResult=success\nExecMainStartTimestamp=\nExecMainExitTimestamp=\n\n" +
		"Id=kopia-nach-nas2.service\nResult=success\nExecMainStartTimestamp=@1796009145\nExecMainExitTimestamp=\n"
)

func TestLiesPartner(t *testing.T) {
	dir := t.TempDir()
	now := time.Unix(1796044165+30, 0)
	var calls []string
	run := func(_ context.Context, _ string, name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		switch {
		case name == "wg":
			return wgDump, nil
		case name == "tc":
			return "qdisc tbf 8001: root refcnt 2 rate 20Mbit burst 64Kb lat 50ms", nil
		case name == "systemctl" && args[0] == "list-units":
			return unitsJSON, nil
		case name == "systemctl" && args[0] == "list-timers":
			return timersJSON, nil
		case name == "systemctl" && args[0] == "show":
			return showText, nil
		}
		return "", errors.New("unexpected")
	}
	p := LiesPartner(context.Background(), run, dir, now)
	if !p.WireGuard || len(p.Tunnel) != 1 || p.Tunnel[0].Throttle != "tbf 20Mbit" || len(p.Failure) != 0 {
		t.Fatalf("%+v", p)
	}
	if len(p.Jobs) != 1 || len(p.Services) != 1 {
		t.Fatalf("auftraege %+v dienste %+v", p.Jobs, p.Services)
	}
	a := p.Jobs[0]
	if a.Name != "nach-nas2" || a.Service == nil || a.Timer == nil || a.Check == nil || a.CheckTimer == nil || !a.Running ||
		a.Level != LevelNote || a.Service.Start != 1796009145 || a.Timer.Next != 1796085786 || a.Spur.Present {
		t.Fatalf("auftrag %+v / %+v", a, a.Service)
	}
	if p.Services[0].Last != 1796043305 {
		t.Errorf("tunnel-timer %+v", p.Services[0])
	}

	// trace present and fresh → ok; old and job idle → warning or critical
	units, _ := ParseUnits([]byte(unitsJSON))
	units[1].Active, units[1].Below = "inactive", "dead"
	spur := filepath.Join(dir, "nach-nas2.ok")
	os.WriteFile(spur, nil, 0o644)
	os.Chtimes(spur, now.Add(-2*time.Hour), now.Add(-2*time.Hour))
	if a := Jobs(units, dir, now)[0]; a.Level != LevelOK || !a.Spur.Present {
		t.Errorf("frisch %+v", a)
	}
	os.Chtimes(spur, now.Add(-40*time.Hour), now.Add(-40*time.Hour))
	if a := Jobs(units, dir, now)[0]; a.Level != LevelWarning {
		t.Errorf("40h %+v", a)
	}
	os.Chtimes(spur, now.Add(-80*time.Hour), now.Add(-80*time.Hour))
	if a := Jobs(units, dir, now)[0]; a.Level != LevelCritical {
		t.Errorf("80h %+v", a)
	}
	units[1].Active = "failed"
	os.Chtimes(spur, now, now)
	if a := Jobs(units, dir, now)[0]; a.Level != LevelCritical {
		t.Errorf("failed %+v", a)
	}

	// device without WireGuard and without jobs: nothing present, no error
	leer := func(_ context.Context, _ string, name string, args ...string) (string, error) {
		if name == "wg" {
			return `exec: "wg": executable file not found in $PATH`, errors.New(`wg: exec: "wg": executable file not found in $PATH`)
		}
		return "[]", nil
	}
	p = LiesPartner(context.Background(), leer, dir, now)
	if p.WireGuard || len(p.Tunnel) != 0 || len(p.Jobs) != 0 || len(p.Failure) != 0 {
		t.Fatalf("leer %+v", p)
	}
}

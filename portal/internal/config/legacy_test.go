package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const oldConfig = `
[netze]
lan = ["192.168.1.0/24"]
anmelde_datei = "/etc/nasportal/anmeldeherkunft.json"

[tunnelzugang]
datei = "/etc/ananas/tunnel-zugang.nft"
tabelle = "inet tunnel_nas2"
kette = "zugang"
gesperrte_ports = [22]
vorbereitung_datei = "/etc/nftables.conf"
vorbereitung_kette = "aus_nas1"

[katalog]
apps_dir = "/volume1/docker"

[sicherung]
schluessel_dir = "/etc/ssh/sicherung"
[[sicherung.empfang]]
name = "A"
pfad = "/volume1/Backups/a"
konto = "a-backup"
freigabe = "Backups"

[netzwerk]
interface = "br0"
hinweise = ["x"]

[energie]
unit_dir = "/etc/systemd/system"

[einrichtung]
zertifikat = "/etc/letsencrypt/live/x/fullchain.pem"
zertifikat_tage = 9
ha_backup_tage = 3
aus = ["immich"]
`

func TestOldKeysAreAcceptedWithOneWarningEach(t *testing.T) {
	c, err := Parse([]byte(oldConfig))
	if err != nil {
		t.Fatal(err)
	}
	if c.Networks.LoginOriginFile != "/etc/nasportal/anmeldeherkunft.json" || c.TunnelAccess.File != "/etc/ananas/tunnel-zugang.nft" ||
		c.TunnelAccess.Chain != "zugang" || c.TunnelAccess.BlockedPorts[0] != 22 || c.TunnelAccess.PreparationChain != "aus_nas1" ||
		c.Catalog.AppsDir != "/volume1/docker" || c.Backup.KeyDir != "/etc/ssh/sicherung" ||
		c.Backup.Incoming[0].Path != "/volume1/Backups/a" || c.Backup.Incoming[0].Account != "a-backup" || c.Backup.Incoming[0].ProtectingShare() != "Backups" ||
		c.NetworkSettings.Interface != "br0" || c.NetworkSettings.Notes[0] != "x" || c.PowerSchedules.UnitDir != "/etc/systemd/system" ||
		c.GettingStarted.CertificateDays != 9 || c.GettingStarted.HABackupDays != 3 || c.GettingStarted.Off[0] != "immich" {
		t.Fatalf("%+v", c)
	}
	seen := map[string]int{}
	for _, w := range c.Warnings {
		seen[w]++
		if !strings.Contains(w, "deprecated") {
			t.Errorf("warning %q", w)
		}
	}
	for _, want := range []string{"[netze] is deprecated", "[tunnel_access] datei is deprecated", "[[backup.incoming]] pfad is deprecated", "[einrichtung] is deprecated"} {
		n := 0
		for w := range seen {
			if strings.HasPrefix(w, want) {
				n++
			}
		}
		if n != 1 {
			t.Errorf("%q: %d warnings in %v", want, n, c.Warnings)
		}
	}
	for w, n := range seen {
		if n != 1 {
			t.Errorf("warned %d times: %s", n, w)
		}
	}
}

func TestNewKeysWinAndExampleIsClean(t *testing.T) {
	mixed := "[tunnelzugang]\ndatei = \"/old.nft\"\n[tunnel_access]\nfile = \"/new.nft\"\n"
	c, err := Parse([]byte(mixed))
	if err != nil {
		t.Fatal(err)
	}
	if c.TunnelAccess.File != "/new.nft" {
		t.Fatalf("file %q", c.TunnelAccess.File)
	}
	ex, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ex.Warnings {
		if strings.Contains(w, "deprecated") {
			t.Errorf("the example uses an old name: %s", w)
		}
	}
	if _, err := Parse([]byte("[netze]\nunbekannt = 1\n")); err == nil {
		t.Fatal("unknown keys must still be refused")
	}
}

func TestPathFallbackToOldFiles(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte("[server]\nstate_dir = \""+dir+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// neither file exists on this machine: the new defaults stay
	if c.Networks.LoginOriginFile != DefaultLoginOriginFile || c.History.Dir != DefaultHistoryDir {
		t.Fatalf("%q %q", c.Networks.LoginOriginFile, c.History.Dir)
	}
}

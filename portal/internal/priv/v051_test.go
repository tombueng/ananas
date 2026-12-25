package priv

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nasportal/internal/config"
)

func TestSetupChecksThroughHelper(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	cfg.Melder.Config = filepath.Join(dir, "nasmelder", "config.toml")
	os.MkdirAll(filepath.Dir(cfg.Melder.Config), 0o755)
	os.WriteFile(cfg.Melder.Config, []byte("[ntfy]\nenabled = true\nurl = \"https://ntfy.sh\"\ntopic = \"x\"\n"), 0o644)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "home.example.org"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(60 * 24 * time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	cfg.GettingStarted.Certificate = filepath.Join(dir, "fullchain.pem")
	os.WriteFile(cfg.GettingStarted.Certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	cfg.GettingStarted.HABackupDir = filepath.Join(dir, "homeassistant-backup")
	os.MkdirAll(cfg.GettingStarted.HABackupDir, 0o755)
	os.WriteFile(filepath.Join(cfg.GettingStarted.HABackupDir, "Automatic_backup.tar"), []byte("x"), 0o644)
	cfg.GettingStarted.DockgeDB = filepath.Join(dir, "missing", "dockge.db")
	cfg.GettingStarted.Arcane = ""
	c, _, _ := startHelper04(t, NewDirect(cfg))
	res, err := c.SetupChecks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res["notifications"].Done || !res["certificate"].Done || !res["ha_backup"].Done || !res["dockge"].Absent || !res["arcane"].Absent || len(res) != 5 {
		t.Fatalf("checks %+v", res)
	}
	if def := adminOps["setup.checks"]; def.mutating {
		t.Fatal("setup.checks must be read-only")
	}
}

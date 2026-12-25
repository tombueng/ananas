package priv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/protection"
)

func TestProtectionFiles(t *testing.T) {
	if def, ok := adminOps["protection.files"]; !ok || def.mutating {
		t.Fatalf("registered=%v mutating=%v: reading must not be audited", ok, def.mutating)
	}
	dir := t.TempDir()
	old := protectionPaths
	protectionPaths = func() protection.Paths {
		return protection.Paths{ConfigState: filepath.Join(dir, "s.json"), ConfigConf: filepath.Join(dir, "c"), KopiaLib: dir}
	}
	defer func() { protectionPaths = old }()
	os.WriteFile(filepath.Join(dir, "s.json"), []byte(`{"end":5,"ok":true,"last_ok":5,"encrypted":true}`), 0o644)
	os.WriteFile(filepath.Join(dir, "a.restore-test.json"), []byte(`{"job":"a","time":3,"result":"failed"}`), 0o644)
	d := NewDirect(config.Defaults())
	f, err := d.ProtectionFiles(context.Background())
	if err != nil || f.Config == nil || f.Config.LastOK != 5 || len(f.RestoreTests) != 1 || f.RestoreTests[0].Result != "failed" {
		t.Fatalf("%+v %v", f, err)
	}
}

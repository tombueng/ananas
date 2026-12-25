package cloudsync

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/config"
)

// The unit of a job calls RunCLI; with [cloudsync] enabled = false (the default) it does nothing.
func TestRunCLIOffByDefault(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfgFile, config.Example(), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := RunCLI([]string{"run", "fotos", "--config", cfgFile}, &out, &errb); code != 3 || !strings.Contains(errb.String(), "switched off") {
		t.Errorf("code %d: %s", code, errb.String())
	}
	if code := RunCLI([]string{"dry", "fotos", "--config", cfgFile}, &out, &errb); code != 3 {
		t.Errorf("dry: %d", code)
	}
	if code := RunCLI([]string{"explode", "fotos"}, &out, &errb); code != 2 {
		t.Errorf("unknown verb: %d", code)
	}
	if code := RunCLI([]string{"run"}, &out, &errb); code != 2 {
		t.Errorf("no job: %d", code)
	}
	if code := RunCLI([]string{"run", "x", "--config", filepath.Join(dir, "nope.toml")}, &out, &errb); code != 2 {
		t.Errorf("no config: %d", code)
	}
}

func TestConfigValidation(t *testing.T) {
	c, err := config.Parse(config.Example())
	if err != nil {
		t.Fatal(err)
	}
	if c.CloudSync.Enabled || c.CloudSync.StatusFile != "/run/ananas/cloud-sync.json" {
		t.Errorf("defaults: %+v", c.CloudSync)
	}
	if _, err := config.Parse(append(config.Example(), []byte("\n[cloudsync]\nenabled = true\nstatus_file = \"relative.json\"\n")...)); err == nil {
		t.Error("a relative status_file passed")
	}
	if c2, err := config.Parse(append(config.Example(), []byte("\n[cloudsync]\nenabled = true\n")...)); err != nil || !c2.CloudSync.Enabled {
		t.Errorf("enabled: %v", err)
	}
}

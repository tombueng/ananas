package config

import (
	"strings"
	"testing"
)

func TestStorageAssistDefaultsAndValidation(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	a := c.StorageAssist
	if a.Enabled {
		t.Fatal("the storage assistant must be off by default")
	}
	if a.Mount != "/volume1" || a.MapperName != "daten2" || a.MaxBackupAgeHours != 24 || strings.Contains(strings.Join(a.Transports, ","), "usb") {
		t.Errorf("defaults: %+v", a)
	}
	for name, toml := range map[string]string{
		"mapper_name":          `mapper_name = "daten"`,
		"mapper name chars":    `mapper_name = "x; reboot"`,
		"key_file":             `key_file = "relative/key"`,
		"key_file traversal":   `key_file = "/etc/../root/key"`,
		"mount":                `mount = "/volume1 -f"`,
		"transports usb":       `transports = ["sata", "usb"]`,
		"backup_jobs":          `backup_jobs = ["a/b"]`,
		"max_backup_age_hours": `max_backup_age_hours = 0`,
	} {
		if _, err := Parse([]byte("[storage_assistant]\n" + toml + "\n")); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := Parse([]byte("[storage_assistant]\nenabled = true\nsecret = 1\n")); err == nil {
		t.Error("unknown key accepted")
	}
}

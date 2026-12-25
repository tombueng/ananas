package config

import "testing"

func TestLogsOffByDefault(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	if c.Logs.Manage {
		t.Fatal("[logs] manage must be off by default")
	}
	if c.Logs.SambaLog != "/var/log/samba/log.smbd" {
		t.Errorf("samba log: %q", c.Logs.SambaLog)
	}
	c, err = Parse([]byte("[logs]\nmanage = true\nextra_units = [\"foo.service\"]\n"))
	if err != nil || !c.Logs.Manage || len(c.Logs.ExtraUnits) != 1 {
		t.Fatalf("%v %+v", err, c.Logs)
	}
	for _, bad := range []string{
		"[logs]\nextra_units = [\"-k\"]\n",
		"[logs]\nextra_units = [\"a;b.service\"]\n",
		"[logs]\nsamba_log = \"/etc/shadow\"\n",
		"[logs]\nsamba_log = \"/var/log/../etc/shadow\"\n",
		"[logs]\nsamba_log = \"relative.log\"\n",
		"[logs]\nunknown = 1\n",
	} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	}
}

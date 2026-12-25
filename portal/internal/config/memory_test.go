package config

import "testing"

func TestMemoryOffByDefault(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	if c.Memory.Enabled {
		t.Fatal("[memory] must be off by default")
	}
	c, err = Parse([]byte("[memory]\nenabled = true\n"))
	if err != nil || !c.Memory.Enabled {
		t.Fatalf("%v %+v", err, c.Memory)
	}
	if _, err := Parse([]byte("[memory]\nenabled = true\nswap = 1\n")); err == nil {
		t.Error("unknown key accepted")
	}
}

func TestSFTPOffByDefault(t *testing.T) {
	c, err := Parse(Example())
	if err != nil {
		t.Fatal(err)
	}
	if c.SFTP.Enabled || c.SFTP.Passwords || c.SFTP.Port != 2023 {
		t.Fatalf("[sftp] must be off by default: %+v", c.SFTP)
	}
	if c, err = Parse([]byte("[sftp]\nenabled = true\nport = 2300\n")); err != nil || !c.SFTP.Enabled || c.SFTP.Port != 2300 {
		t.Fatalf("%v %+v", err, c.SFTP)
	}
	for _, bad := range []string{"[sftp]\nenabled = true\nport = 22\n", "[sftp]\nenabled = true\nport = 2022\n", "[sftp]\nenabled = true\nport = 2222\n",
		"[sftp]\nenabled = true\nport = 2200\n", "[sftp]\npasswords = true\n", "[sftp]\nenabled = true\nkeys = 1\n", "[sftp]\nenabled = true\nport = 70000\n"} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("accepted: %q", bad)
		}
	}
}

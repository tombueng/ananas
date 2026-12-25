package ups

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/config"
)

const listAnswer = `BEGIN LIST VAR ups
VAR ups battery.charge "87"
VAR ups battery.runtime "1500"
VAR ups device.mfr "APC"
VAR ups device.model "Back-UPS \"X\" 700"
VAR ups input.voltage "230.4"
VAR ups ups.load "31"
VAR ups ups.status "OB DISCHRG"
END LIST VAR ups
`

// fakeNUT answers every connection with the given text, or with ERR when the
// requested UPS name differs from "ups".
func fakeNUT(t *testing.T) (string, int) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				f := strings.Fields(line)
				switch {
				case len(f) == 3 && f[0] == "LIST" && f[2] == "ups":
					c.Write([]byte(listAnswer))
				case len(f) == 4 && f[0] == "GET" && f[2] == "ups" && f[3] == "ups.status":
					c.Write([]byte("VAR ups ups.status \"OL\"\n"))
				default:
					c.Write([]byte("ERR UNKNOWN-UPS\n"))
				}
			}()
		}
	}()
	a := ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", a.Port
}

func TestVarsAndState(t *testing.T) {
	host, port := fakeNUT(t)
	vars, err := Vars(context.Background(), host, port, "ups")
	if err != nil {
		t.Fatal(err)
	}
	st := State(vars)
	if st.Status != "OB" || *st.Charge != 87 || *st.Runtime != 1500 || *st.Load != 31 || *st.Voltage != 230.4 {
		t.Errorf("state: %+v", st)
	}
	if st.Model != `APC Back-UPS "X" 700` {
		t.Errorf("model: %q", st.Model)
	}
	if _, err := Vars(context.Background(), host, port, "other"); err == nil || !strings.Contains(err.Error(), "UNKNOWN-UPS") {
		t.Errorf("unknown ups: %v", err)
	}
	v, err := Get(context.Background(), host, port, "ups", "ups.status")
	if err != nil || v != "OL" {
		t.Errorf("get: %q %v", v, err)
	}
}

func TestUnreachable(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cfg := config.Defaults().UPS
	cfg.NutHost, cfg.NutPort = "127.0.0.1", port
	u := Read(context.Background(), cfg, time.Now())
	if !u.Enabled || u.Available || u.Error == "" {
		t.Errorf("%+v", u)
	}
}

func TestStatusPriorityAndEvaluate(t *testing.T) {
	cfg := config.Defaults().UPS
	cases := []struct {
		vars      map[string]string
		status    string
		shutdown  bool
		onBattery bool
	}{
		{map[string]string{"ups.status": "OL CHRG", "battery.charge": "100"}, "OL", false, false},
		{map[string]string{"ups.status": "OB DISCHRG", "battery.charge": "80", "battery.runtime": "1200"}, "OB", false, true},
		{map[string]string{"ups.status": "OB DISCHRG", "battery.charge": "25", "battery.runtime": "1200"}, "OB", true, true},
		{map[string]string{"ups.status": "OB DISCHRG", "battery.charge": "80", "battery.runtime": "200"}, "OB", true, true},
		{map[string]string{"ups.status": "OB LB"}, "LB", true, true},
		{map[string]string{"ups.status": "OL", "battery.charge": "5"}, "OL", false, false},
		{map[string]string{}, "unknown", false, false},
	}
	for i, c := range cases {
		u := Evaluate(cfg, State(c.vars), time.Unix(100, 0))
		if u.State.Status != c.status || u.ShutdownRecommended != c.shutdown || u.OnBattery != c.onBattery {
			t.Errorf("case %d: %+v state %+v", i, u, u.State)
		}
	}
}

func TestWriteStatus(t *testing.T) {
	cfg := config.Defaults().UPS
	u := Evaluate(cfg, State(map[string]string{"ups.status": "OL", "battery.charge": "99"}), time.Unix(1700000000, 0))
	path := filepath.Join(t.TempDir(), "run", "ups.json")
	if err := WriteStatus(path, u); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got["time"].(float64) != 1700000000 || got["available"] != true || got["state"].(map[string]any)["charge"].(float64) != 99 {
		t.Errorf("status file: %s", data)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode())
	}
}

package check

import (
	"fmt"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
)

const pfFile = "/run/ananas/portforwards.json"

func pfConfig() config.PortForwards {
	return config.PortForwards{Enabled: true, File: pfFile, MaxAge: config.Duration(15 * time.Minute)}
}

func pfJSON(at time.Time, states ...string) string {
	fw := ""
	for i, s := range states {
		if i > 0 {
			fw += ","
		}
		fw += fmt.Sprintf(`{"name":"f%d","protocol":"TCP","external":%d,"state":%q}`, i, 5020+i, s)
	}
	return fmt.Sprintf(`{"enabled":true,"available":true,"time":%d,"error":"timeout","forwards":[%s]}`, at.Unix(), fw)
}

func TestPortForwardsOK(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[pfFile] = pfJSON(env.Now.Add(-time.Minute), "ok", "off")
	want(t, run(t, &PortForwards{Cfg: pfConfig()}, env), "port_forwards", model.OK, "1 von 2")
}

func TestPortForwardsMissingExpiredCritical(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[pfFile] = pfJSON(env.Now, "missing")
	want(t, run(t, &PortForwards{Cfg: pfConfig()}, env), "port_forwards:f0", model.Critical, "f0 (TCP 5020)")
	f.Texts[pfFile] = pfJSON(env.Now, "expired")
	want(t, run(t, &PortForwards{Cfg: pfConfig()}, env), "port_forwards:f0", model.Critical, "abgelaufen")
}

func TestPortForwardsForeignAndUnknownWarn(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	f.Texts[pfFile] = pfJSON(env.Now, "foreign")
	want(t, run(t, &PortForwards{Cfg: pfConfig()}, env), "port_forwards:f0", model.Warn, "f0 (TCP 5020)")
	f.Texts[pfFile] = pfJSON(env.Now, "unknown")
	want(t, run(t, &PortForwards{Cfg: pfConfig()}, env), "port_forwards:f0", model.Warn, "timeout")
}

func TestPortForwardsStale(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &PortForwards{Cfg: pfConfig()}
	f.Texts[pfFile] = pfJSON(env.Now.Add(-16*time.Minute), "ok")
	want(t, run(t, c, env), "port_forwards", model.Warn, "Portal")
	f.Texts[pfFile] = pfJSON(env.Now.Add(-14*time.Minute), "ok")
	want(t, run(t, c, env), "port_forwards", model.OK)
}

func TestPortForwardsSilentAndUnreadable(t *testing.T) {
	f := fake(t)
	env := envOf(f)
	c := &PortForwards{Cfg: pfConfig()}
	if r := run(t, c, env); len(r) != 0 {
		t.Fatalf("no file: got %v", r)
	}
	f.Texts[pfFile] = `{"enabled":false}`
	if r := run(t, c, env); len(r) != 0 {
		t.Fatalf("disabled: got %v", r)
	}
	f.Texts[pfFile] = "{"
	want(t, run(t, c, env), "port_forwards", model.Warn, "unlesbar")
}

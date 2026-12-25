package check

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nasmelder/internal/config"
	"nasmelder/internal/model"
	"nasmelder/internal/sys"
)

func TestHealStuckContainer(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := &Docker{Cfg: config.Docker{Socket: "/s", RestartStuck: true}}
	cs := []Container{{ID: "abc", Names: []string{"/ai"}, State: "created"}}
	warn := func() []model.Result {
		return []model.Result{problem("docker", "docker.ai", model.Warn, "t", "x.", "i", "a")}
	}
	fake := &sys.Fake{}
	env := &Env{Sys: fake, Now: now, Memory: nil}
	env.Memory = map[string]json.RawMessage{}

	// only looking: nothing is started
	if out := c.heal(context.Background(), env, cs, warn()); len(fake.Posted) != 0 || out[0].Level != model.Warn {
		t.Fatalf("read-only run started something: %v %+v", fake.Posted, out)
	}
	// the service starts it and says so
	env.Act = true
	out := c.heal(context.Background(), env, cs, warn())
	if len(fake.Posted) != 1 || out[0].Level != model.Info || !strings.Contains(out[0].Title, "automatisch gestartet") {
		t.Fatalf("%v %+v", fake.Posted, out)
	}
	// start fails: error in the report, at most three attempts with pauses
	fake.PostErr = map[string]string{"/containers/abc/start": "port is already allocated"}
	env.Memory = map[string]json.RawMessage{}
	for i := 0; i < 6; i++ {
		env.Now = now.Add(time.Duration(i) * time.Hour)
		out = c.heal(context.Background(), env, cs, warn())
	}
	if len(fake.Posted) != 1+healMax || !strings.Contains(out[0].Text, "port is already allocated") || !strings.Contains(out[0].Action, "nicht weiter") {
		t.Fatalf("%v %+v", fake.Posted, out)
	}
	// stopped by hand: left alone
	fake.Posted = nil
	env.Memory = map[string]json.RawMessage{}
	c.heal(context.Background(), env, []Container{{ID: "abc", Names: []string{"/ai"}, State: "exited", Status: "Exited (0) 1 hour ago"}}, warn())
	if len(fake.Posted) != 0 {
		t.Fatal("a stopped container was started")
	}
}

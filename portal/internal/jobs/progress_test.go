package jobs

import (
	"testing"

	"nasportal/internal/model"
)

func TestProgress(t *testing.T) {
	var in model.JobInfo
	progress(&in, "$ docker compose -f /volume1/docker/x/compose.yaml --project-directory /volume1/docker/x -p actual-budget --env-file /volume1/docker/x/.env pull --quiet")
	if in.Project != "actual-budget" || in.Phase != "download" || in.Step != 1 || in.Steps != 2 || in.Progress != 25 {
		t.Fatalf("pull: %+v", in)
	}
	progress(&in, "Images werden geladen / pulling images … (40 s)")
	if in.Seconds != 40 {
		t.Errorf("Herzschlag: %+v", in)
	}
	progress(&in, "$ docker compose -p actual-budget up -d")
	if in.Phase != "install" || in.Step != 2 || in.Steps != 2 || in.Progress != 75 || in.Seconds != 0 {
		t.Fatalf("up: %+v", in)
	}
	in.State = "ok"
	ended(&in)
	if in.Progress != 100 || in.Step != 2 {
		t.Errorf("fertig: %+v", in)
	}
	// announced steps win
	var m model.JobInfo
	progress(&m, "##step 2/5: Anmeldung über das Portal einrichten")
	progress(&m, "$ docker exec x something")
	if m.Step != 2 || m.Steps != 5 || m.StepName == "" || m.Progress != 30 {
		t.Errorf("Marke: %+v", m)
	}
	// docker run without compose verb
	var r model.JobInfo
	progress(&r, "$ btrfs subvolume snapshot -r /a /b")
	if r.Phase != "run" || r.Steps != 1 {
		t.Errorf("run: %+v", r)
	}
}

func TestProgressOwnPercent(t *testing.T) {
	var in model.JobInfo
	progress(&in, "##step 1/1: balance")
	progress(&in, "$ btrfs balance start -dconvert=raid1 -mconvert=raid1 /volume1")
	if in.Progress != 50 {
		t.Fatalf("guess: %+v", in)
	}
	progress(&in, "##progress 12.34")
	if in.Progress != 12.3 {
		t.Fatalf("own percent: %+v", in)
	}
	progress(&in, "balance: 3 of about 10 chunks (30 %) … (5 s)")
	if in.Progress != 12.3 {
		t.Errorf("a later line must not change it: %+v", in)
	}
	progress(&in, "##progress 250") // out of range: ignored
	progress(&in, "##progress x")
	if in.Progress != 12.3 {
		t.Errorf("bad values: %+v", in)
	}
	in.State = "ok"
	ended(&in)
	if in.Progress != 100 {
		t.Errorf("done: %+v", in)
	}
}

package jobs

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestJobLifecycle(t *testing.T) {
	m := NewManager(t.TempDir())
	info, err := m.Start("test", "Echo", "lock-a", "alice", Exec("", nil, "sh", "-c", "echo eins; echo zwei >&2"))
	if err != nil {
		t.Fatal(err)
	}
	if !m.Wait(info.ID, 5*time.Second) {
		t.Fatal("job did not finish")
	}
	out, err := m.Get(info.ID, 0)
	if err != nil || out.Job.State != "ok" || len(out.Lines) != 3 || out.Lines[1] != "eins" {
		t.Fatalf("%+v %v", out, err)
	}
	if out2, _ := m.Get(info.ID, 2); len(out2.Lines) != 1 || out2.From != 2 {
		t.Fatalf("from: %+v", out2)
	}
	fail, _ := m.Start("test", "Fail", "", "", Exec("", nil, "sh", "-c", "exit 3"))
	m.Wait(fail.ID, 5*time.Second)
	if o, _ := m.Get(fail.ID, 0); o.Job.State != "failed" || o.Job.Exit != 3 {
		t.Fatalf("fail: %+v", o.Job)
	}
	if _, err := m.Get("nope", 0); model.KindOf(err) != model.KindNotFound {
		t.Fatal("unknown job")
	}
}

func TestLockAndTrim(t *testing.T) {
	m := NewManager("")
	release := make(chan struct{})
	a, _ := m.Start("x", "A", "apt", "", func(ctx context.Context, emit func(string)) error {
		for i := 0; i < maxLines+10; i++ {
			emit(fmt.Sprint(i))
		}
		<-release
		return errors.New("stopped")
	})
	if _, err := m.Start("x", "B", "apt", "", func(context.Context, func(string)) error { return nil }); model.KindOf(err) != model.KindBusy {
		t.Fatalf("second job with same lock: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	o, _ := m.Get(a.ID, 0)
	if o.From != 10 || o.Job.Lines != maxLines+10 {
		t.Fatalf("trim: from %d lines %d", o.From, o.Job.Lines)
	}
	close(release)
	m.Wait(a.ID, time.Second)
	if _, err := m.Start("x", "C", "apt", "", func(context.Context, func(string)) error { return nil }); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	if l := m.List(); len(l) != 2 {
		t.Fatalf("list: %d", len(l))
	}
}

func TestWithProgress(t *testing.T) {
	var mu sync.Mutex
	var lines []string
	emit := func(s string) { mu.Lock(); lines = append(lines, s); mu.Unlock() }
	slow := func(ctx context.Context, emit func(string)) error {
		time.Sleep(230 * time.Millisecond)
		emit("fertig")
		return nil
	}
	if err := WithProgress(slow, 100*time.Millisecond, "Images werden geladen")(context.Background(), emit); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond) // no further ticks after the end
	mu.Lock()
	defer mu.Unlock()
	if len(lines) != 3 || lines[0] != "Images werden geladen … (0 s)" || lines[2] != "fertig" {
		t.Fatalf("lines %q", lines)
	}
}

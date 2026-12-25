package priv

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/snapdiff"
)

func TestSnapdiffOps(t *testing.T) {
	ctx := context.Background()
	for _, op := range []string{"snapdiff.summary", "snapdiff.detail", "snapdiff.compute"} {
		def, ok := adminOps[op]
		if !ok {
			t.Fatalf("operation %s is not registered", op)
		}
		if def.mutating {
			t.Errorf("%s writes to the audit log, but changes nothing", op)
		}
	}
	// no snapshot folder configured: unavailable, nothing is started
	cfg := config.Defaults()
	cfg.Snapshots.Dir = ""
	d := NewDirect(cfg)
	if _, err := d.SnapdiffSummary(ctx, ""); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("no folder: %v", err)
	}

	root := t.TempDir()
	snaps := filepath.Join(root, ".snapshots")
	for _, n := range []string{"share.20261201T0100", "share.20261201T0200"} {
		os.MkdirAll(filepath.Join(snaps, n), 0o755)
	}
	os.WriteFile(filepath.Join(snaps, "share.20261201T0200", "a.txt"), []byte("abc"), 0o644)
	cfg = config.Defaults()
	cfg.Snapshots.Dir = snaps
	cfg.Helper.StateDir = filepath.Join(root, "state")
	d = NewDirect(cfg)
	d.sdiff.tweak = func(s *snapdiff.Service) {
		s.Dump = func(_ context.Context, from, to string, line func(string) bool) error {
			line("mkfile ./" + to + "/o1-1-0")
			line("rename ./" + to + "/o1-1-0 dest=./" + to + "/a.txt")
			return nil
		}
	}
	if _, err := adminOps["snapdiff.summary"].fn(ctx, d, Args{Name: "share"}); err != nil {
		t.Fatal(err)
	}
	d.sdiff.svc.Wait()
	v, err := adminOps["snapdiff.summary"].fn(ctx, d, Args{Name: "share"})
	rep := v.(snapdiff.Report)
	if err != nil || rep.Groups[0].Computed != 1 || rep.Groups[0].Pairs[0].Summary.Counts.Created != 1 {
		t.Fatalf("%v %+v", err, rep)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "snapdiff", "share.20261201T0100__share.20261201T0200.json")); err != nil {
		t.Errorf("not stored below the helper state folder: %v", err)
	}
	v, err = adminOps["snapdiff.detail"].fn(ctx, d, Args{Snapdiff: &SnapdiffArgs{Query: snapdiff.Query{To: "share.20261201T0200"}}})
	if pg := v.(snapdiff.Page); err != nil || pg.Total != 1 || pg.Items[0].Path != "a.txt" {
		t.Fatalf("detail: %v %+v", err, v)
	}
	if _, err := adminOps["snapdiff.detail"].fn(ctx, d, Args{}); model.KindOf(err) != model.KindInvalid {
		t.Errorf("missing query: %v", err)
	}
	if _, err := adminOps["snapdiff.detail"].fn(ctx, d, Args{Snapdiff: &SnapdiffArgs{Query: snapdiff.Query{To: "../../etc/passwd"}}}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("path in name: %v", err)
	}
	if _, err := adminOps["snapdiff.compute"].fn(ctx, d, Args{Name: "../x"}); model.KindOf(err) != model.KindNotFound {
		t.Errorf("compute: %v", err)
	}
}

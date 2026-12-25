package tunnelaccess

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func template(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPatchFirewallBothFormats(t *testing.T) {
	for _, c := range []struct{ file, target string }{{"ds218-alt.nft", "input"}, {"ds213j-alt.conf", "aus_nas1"}} {
		alt := template(t, c.file)
		fresh, changed, err := PatchFirewall(alt, c.target, "zugang")
		if err != nil || !changed {
			t.Fatalf("%s: %v %v", c.file, changed, err)
		}
		// exactly the two additions: removing them gives the old text back
		var rest []string
		skip := 0
		for _, l := range strings.SplitAfter(fresh, "\n") {
			tl := strings.TrimSpace(l)
			switch {
			case skip > 0:
				skip--
			case strings.HasPrefix(tl, `# Kette "zugang"`) || strings.HasPrefix(tl, "# the portal fills it"):
			case tl == "chain zugang {":
				skip = 1
			case tl == "jump zugang":
			default:
				rest = append(rest, l)
			}
		}
		if strings.Join(rest, "") != alt {
			t.Errorf("%s: more than the two additions changed:\n%s", c.file, fresh)
		}
		// jump directly before the first counter drop of the target chain
		lines := strings.Split(fresh, "\n")
		for i, l := range lines {
			if strings.TrimSpace(l) == "jump zugang" {
				if !strings.HasPrefix(strings.TrimSpace(lines[i+1]), "counter drop") {
					t.Errorf("%s: jump not before the drop", c.file)
				}
			}
		}
		if strings.Count(fresh, "jump zugang") != 1 || strings.Count(fresh, "chain zugang {") != 1 {
			t.Errorf("%s: %s", c.file, fresh)
		}
		// the chain stands before the target chain, the forward chain keeps its drops
		if strings.Index(fresh, "chain zugang {") > strings.Index(fresh, "chain "+c.target+" {") {
			t.Errorf("%s: chain after the target", c.file)
		}
		// idempotent
		again, changed2, err := PatchFirewall(fresh, c.target, "zugang")
		if err != nil || changed2 || again != fresh {
			t.Errorf("%s: second run changed something (%v %v)", c.file, changed2, err)
		}
	}
	// the files of new installations already have both
	for _, f := range []string{"../../../hw/ds213j/rootfs/dateien/etc/nftables.conf"} {
		b, err := os.ReadFile(f)
		if os.IsNotExist(err) {
			t.Skip("device file not part of this checkout")
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, ch, err := PatchFirewall(string(b), "aus_nas1", "zugang"); err != nil || ch {
			t.Errorf("new rootfs file: %v %v", ch, err)
		}
	}
	// half prepared: chain there, jump missing
	half := strings.Replace(template(t, "ds213j-alt.conf"), "\tchain aus_nas1 {", "\tchain zugang {\n\t}\n\tchain aus_nas1 {", 1)
	fresh, ch, err := PatchFirewall(half, "aus_nas1", "zugang")
	if err != nil || !ch || strings.Count(fresh, "chain zugang {") != 1 || strings.Count(fresh, "jump zugang") != 1 {
		t.Errorf("half prepared: %v %v\n%s", ch, err, fresh)
	}
	// unexpected files
	for _, bad := range []string{"table inet x {\n}\n", template(t, "ds218-alt.nft")} {
		if _, _, err := PatchFirewall(bad, "gibtsnicht", "zugang"); err == nil {
			t.Error("missing target chain must be an error")
		}
	}
	if _, _, err := PatchFirewall(strings.ReplaceAll(template(t, "ds218-alt.nft"), "counter drop\n\t}\n\tchain forward", "accept\n\t}\n\tchain forward"), "input", "zugang"); err == nil {
		t.Error("no counter drop in the target chain must be an error")
	}
	if _, _, err := PatchFirewall("x", "in put", "zugang"); err == nil {
		t.Error("invalid name")
	}
}

// With nft and the right to use it: the patched files are valid and load into
// an empty network namespace. Skipped without root.
func TestPatchFirewallNft(t *testing.T) {
	nft, err := exec.LookPath("nft")
	if err != nil {
		t.Skip("nft missing")
	}
	dir := t.TempDir()
	for _, c := range []struct{ file, target string }{{"ds218-alt.nft", "input"}, {"ds213j-alt.conf", "aus_nas1"}} {
		fresh, _, _ := PatchFirewall(template(t, c.file), c.target, "zugang")
		f := filepath.Join(dir, c.file)
		os.WriteFile(f, []byte(fresh), 0o644)
		out, err := exec.Command(nft, "-c", "-f", f).CombinedOutput()
		if err != nil {
			if strings.Contains(string(out), "not permitted") || strings.Contains(string(out), "Permission") {
				t.Skip("nft -c needs root")
			}
			t.Errorf("%s: %v\n%s", c.file, err, out)
		}
	}
}

type vfix struct {
	m    *Manager
	f    *fake
	file string
	old  string
}

func newPrep(t *testing.T, templateName, target string) *vfix {
	t.Helper()
	m, f, _ := newMgr(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "fw.nft")
	old := template(t, templateName)
	os.WriteFile(file, []byte(old), 0o640)
	m.Cfg.PreparationFile, m.Cfg.PreparationChain = file, target
	f.chain = false
	m.Run = f.run
	return &vfix{m, f, file, old}
}

func TestPrepare(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ file, target string }{{"ds218-alt.nft", "input"}, {"ds213j-alt.conf", "aus_nas1"}} {
		v := newPrep(t, c.file, c.target)
		if s := v.m.Status(ctx); s.State != "not_prepared" || !s.Preparable || s.Available || s.Technology == "" {
			t.Fatalf("%s status before: %+v", c.file, s)
		}
		// a confirmed level exists: it must be loaded again after the firewall
		os.MkdirAll(filepath.Dir(v.m.Cfg.File), 0o755)
		os.WriteFile(v.m.Cfg.File, []byte("# level: backup_only\n"), 0o644)
		res, err := v.m.Prepare(ctx)
		if err != nil || !res.Changed || !res.Loaded {
			t.Fatalf("%s: %+v %v", c.file, res, err)
		}
		b, _ := os.ReadFile(v.file)
		if !strings.Contains(string(b), "jump zugang") || !strings.Contains(string(b), "chain zugang {") {
			t.Errorf("%s: not patched", c.file)
		}
		if bk, _ := os.ReadFile(v.file + ".vor-zugang"); string(bk) != v.old {
			t.Errorf("%s: backup differs from the old file", c.file)
		}
		if st, _ := os.Stat(v.file); st.Mode().Perm() != 0o640 {
			t.Errorf("%s: mode %v not kept", c.file, st.Mode().Perm())
		}
		// order: check, load, load rules file
		var order []string
		for _, call := range v.f.calls {
			switch {
			case strings.HasPrefix(call, "nft -c -f"):
				order = append(order, "check")
			case call == "nft -f "+v.file:
				order = append(order, "load")
			case call == "nft -f "+v.m.Cfg.File:
				order = append(order, "rules")
			}
		}
		if strings.Join(order, ",") != "check,load,rules" {
			t.Errorf("%s: order %v", c.file, order)
		}
		if _, err := os.Stat(v.file + ".zugang-neu"); err == nil {
			t.Error("temporary file left behind")
		}
		// idempotent: the chain is there now – nothing happens at all
		v.f.chain = true
		v.f.calls = nil
		res, err = v.m.Prepare(ctx)
		if err != nil || res.Changed || res.Loaded || v.f.has("nft -f") {
			t.Errorf("%s: second run %+v %v %v", c.file, res, err, v.f.calls)
		}
		// file patched but firewall not loaded: only load
		v.f.chain = false
		v.f.calls = nil
		res, err = v.m.Prepare(ctx)
		if err != nil || res.Changed || !res.Loaded || !v.f.has("nft -f "+v.file) {
			t.Errorf("%s: load only %+v %v %v", c.file, res, err, v.f.calls)
		}
	}
}

func TestPrepareFailures(t *testing.T) {
	ctx := context.Background()
	// nft -c refuses: nothing replaced, nothing loaded
	v := newPrep(t, "ds218-alt.nft", "input")
	v.f.failNft["-c"] = true
	if _, err := v.m.Prepare(ctx); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(v.file); string(b) != v.old || v.f.has("nft -f") {
		t.Error("the file must stay, nothing may be loaded")
	}
	// loading fails: old file restored and loaded again
	v = newPrep(t, "ds218-alt.nft", "input")
	n := 0
	v.m.Run = func(c context.Context, in, name string, args ...string) (string, error) {
		if name == "nft" && args[0] == "-f" {
			n++
			if n == 1 {
				v.f.calls = append(v.f.calls, "nft -f (failed)")
				return "Error: boom", errors.New("x")
			}
		}
		return v.f.run(c, in, name, args...)
	}
	_, err := v.m.Prepare(ctx)
	if err == nil || !strings.Contains(err.Error(), "old firewall restored") {
		t.Fatalf("%v", err)
	}
	if b, _ := os.ReadFile(v.file); string(b) != v.old {
		t.Error("old file not restored")
	}
	if n != 2 {
		t.Errorf("old firewall must be loaded again (%d loads)", n)
	}
	// reloading the rules file fails: restored as well
	v = newPrep(t, "ds213j-alt.conf", "aus_nas1")
	os.MkdirAll(filepath.Dir(v.m.Cfg.File), 0o755)
	os.WriteFile(v.m.Cfg.File, []byte("x"), 0o644)
	n = 0
	v.m.Run = func(c context.Context, in, name string, args ...string) (string, error) {
		if name == "nft" && args[0] == "-f" {
			n++
			if args[1] == v.m.Cfg.File && n == 2 {
				return "Error", errors.New("x")
			}
		}
		return v.f.run(c, in, name, args...)
	}
	if _, err := v.m.Prepare(ctx); err == nil {
		t.Fatal("must fail")
	}
	if b, _ := os.ReadFile(v.file); string(b) != v.old {
		t.Error("old file not restored after the rules file failed")
	}
	// unexpected file / off / pending change
	v = newPrep(t, "ds218-alt.nft", "gibtsnicht")
	if _, err := v.m.Prepare(ctx); model.KindOf(err) != model.KindConflict {
		t.Errorf("unexpected file: %v", err)
	}
	v = newPrep(t, "ds218-alt.nft", "input")
	v.m.Cfg.PreparationFile = ""
	if _, err := v.m.Prepare(ctx); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("off: %v", err)
	}
	if s := v.m.Status(ctx); s.Preparable {
		t.Error("not preparable without a file")
	}
}

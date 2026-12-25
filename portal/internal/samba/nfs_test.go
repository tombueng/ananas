package samba

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nasportal/internal/model"
)

func TestNormalizeClients(t *testing.T) {
	got, err := NormalizeClients([]string{"192.168.1.7/24", "fd00::5/64", "192.168.1.0/24"})
	if err != nil || strings.Join(got, " ") != "192.168.1.0/24 [fd00::]/64" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range [][]string{nil, {"*"}, {"0.0.0.0/0"}, {"::/0"}, {"192.168.1.1"}, {"host.example"}, {"10.0.0.0/8(rw)"}, {"10.0.0.0/8 10.1.0.0/16"}, {"10.0.0.0/8\n/etc"}} {
		if _, err := NormalizeClients(bad); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%q accepted: %v", bad, err)
		}
	}
}

func TestExportText(t *testing.T) {
	txt, err := ExportText("fotos", "/volume1/fotos", model.NFSSpec{Enabled: true, Clients: []string{"192.168.1.0/24"}})
	if err != nil || !strings.Contains(txt, "\n/volume1/fotos 192.168.1.0/24(rw,sync,no_subtree_check,root_squash)\n") {
		t.Fatalf("%q %v", txt, err)
	}
	n, ok := ParseExport([]byte(txt))
	if !ok || n.ReadOnly || len(n.Clients) != 1 || n.Clients[0] != "192.168.1.0/24" {
		t.Fatalf("%+v", n)
	}
	ro, _ := ExportText("x", "/volume1/x", model.NFSSpec{Enabled: true, Clients: []string{"10.0.0.0/8"}, ReadOnly: true})
	if n, _ := ParseExport([]byte(ro)); !n.ReadOnly || !strings.Contains(ro, "(ro,sync,") {
		t.Fatal(ro)
	}
	for _, p := range []string{"/volume1/a b", "/volume1/../etc", "volume1", "/volume1/a\nb", "/volume1/a(rw)"} {
		if _, err := ExportText("x", p, model.NFSSpec{Enabled: true, Clients: []string{"10.0.0.0/8"}}); err == nil {
			t.Errorf("path %q accepted", p)
		}
	}
}

func TestTimeMachineParams(t *testing.T) {
	c, _ := Parse(mustRead(t, "../mock/smb.conf"), nil)
	var share RawSection
	_, secs, _ := Split(mustRead(t, "../mock/smb.conf"))
	for _, s := range secs {
		if s.Name == "share" {
			share = s
		}
	}
	own := func(text string) map[string]string {
		cc, _ := Parse([]byte(text), nil)
		return cc.Sections[0].Params
	}
	spec := model.ShareSpec{Name: "share", Browseable: true, TimeMachine: true, TimeMachineMaxSize: "2T", Recycle: true}
	out := ApplySpec(share.Text, spec, own(share.Text), c.Global, nil)
	o := own(out)
	if o["vfs objects"] != "catia fruit streams_xattr recycle" || o["fruit:time_machine"] != "yes" || o["fruit:time_machine_max_size"] != "2T" {
		t.Fatalf("%v\n%s", o, out)
	}
	// existing modules are kept and not duplicated
	h := "[x]\n   path = /v/x\n   vfs objects = fruit shadow_copy2 streams_xattr\n"
	o = own(ApplySpec(h, model.ShareSpec{Name: "x", TimeMachine: true, ShadowCopy: true}, own(h), c.Global, nil))
	if o["vfs objects"] != "catia fruit streams_xattr shadow_copy2" || o["fruit:time_machine_max_size"] != "" {
		t.Fatalf("%v", o)
	}
	// switching it off removes the parameters
	off := ApplySpec(out, model.ShareSpec{Name: "share", Browseable: true, Recycle: true}, own(out), c.Global, nil)
	if strings.Contains(off, "time_machine") {
		t.Fatalf("left over:\n%s", off)
	}
	for _, bad := range []string{"2TB", "0G", "-1T", "5", "2T\nvfs objects = x", "1.5T"} {
		if ValidTimeMachine(model.ShareSpec{TimeMachine: true, TimeMachineMaxSize: bad}) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if ValidTimeMachine(model.ShareSpec{TimeMachineMaxSize: "1T"}) == nil {
		t.Error("size without switch accepted")
	}
}

// With every switch off, the round trip is stable and adds no Time Machine or NFS line.
func TestSwitchesOffLeaveSharesAlone(t *testing.T) {
	data := mustRead(t, "../mock/smb.conf")
	c, _ := Parse(data, nil)
	_, secs, _ := Split(data)
	for _, sec := range secs {
		own, _ := Parse([]byte(sec.Text), nil)
		sh := own.Shares()
		if len(sh) == 0 {
			continue
		}
		s := sh[0]
		spec := model.ShareSpec{Name: s.Name, Comment: s.Comment, Browseable: s.Browseable, ReadOnly: s.ReadOnly,
			Recycle: s.Recycle, ShadowCopy: s.ShadowCopy, ValidUsers: s.ValidUsers, TimeMachine: s.TimeMachine}
		a := ApplySpec(sec.Text, spec, own.Sections[0].Params, c.Global, ShadowTemplate(c, s.Name, DefaultLayout()))
		own2, _ := Parse([]byte(a), nil)
		b := ApplySpec(a, spec, own2.Sections[0].Params, c.Global, ShadowTemplate(c, s.Name, DefaultLayout()))
		if a != b {
			t.Errorf("%s: not stable:\n%s\n---\n%s", s.Name, a, b)
		}
		if strings.Contains(a, "time_machine") || strings.Contains(a, "catia") {
			t.Errorf("%s: switch lines appeared:\n%s", s.Name, a)
		}
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpsNFSAndTimeMachine(t *testing.T) {
	e := newOpsEnv(t)
	ctx := context.Background()
	if err := e.m.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e.m.ExportsDir = filepath.Join(filepath.Dir(e.m.Lay.Conf), "../exports.d")
	installed := false
	e.m.NFSInstalled = func() bool { return installed }
	// a managed share inside the fake volume
	if err := e.m.Create(ctx, model.ShareSpec{Name: "fotos", Browseable: true}, nil); err != nil {
		t.Fatal(err)
	}
	file := ExportFileName(e.m.ExportsDir, "fotos")
	before, _ := os.ReadFile(filepath.Join(e.m.Lay.SharesDir, "fotos.conf"))
	nfs := &model.NFSSpec{Enabled: true, Clients: []string{"192.168.1.0/24"}, ConfirmRW: true}

	// package missing: refused, nothing written
	err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, NFS: nfs})
	if model.KindOf(err) != model.KindUnavailable || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("expected unavailable: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("export written without package")
	}
	// clients are required and no wildcard
	installed = true
	for _, bad := range []*model.NFSSpec{{Enabled: true}, {Enabled: true, Clients: []string{"*"}}} {
		if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, NFS: bad}); model.KindOf(err) != model.KindInvalid {
			t.Fatalf("clients %v: %v", bad.Clients, err)
		}
	}
	// no switch touched: no exports, no exportfs call, section unchanged
	e.calls = nil
	if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(e.calls, "\n"), "exportfs") {
		t.Fatalf("exportfs called: %v", e.calls)
	}
	after, _ := os.ReadFile(filepath.Join(e.m.Lay.SharesDir, "fotos.conf"))
	if string(after) != string(before) {
		t.Fatalf("section changed:\n%s\n---\n%s", before, after)
	}

	// enable both switches
	spec := model.ShareSpec{Name: "fotos", Browseable: true, TimeMachine: true, TimeMachineMaxSize: "500G", NFS: nfs}
	pv, err := e.m.Preview(spec)
	if err != nil || !strings.Contains(pv.SMB, "fruit:time_machine = yes") || !strings.Contains(pv.NFS, "192.168.1.0/24(rw,sync,no_subtree_check,root_squash)") {
		t.Fatalf("%+v %v", pv, err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("preview wrote a file")
	}
	e.calls = nil
	if err := e.m.Update(ctx, spec); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), filepath.Join(e.m.Lay.Volume, "fotos")+" 192.168.1.0/24(") {
		t.Fatalf("exports:\n%s", b)
	}
	sec, _ := os.ReadFile(filepath.Join(e.m.Lay.SharesDir, "fotos.conf"))
	if !strings.Contains(string(sec), "vfs objects = catia fruit streams_xattr") || !strings.Contains(string(sec), "fruit:time_machine_max_size = 500G") {
		t.Fatalf("section:\n%s", sec)
	}
	if !strings.Contains(strings.Join(e.calls, "\n"), "exportfs -ra") {
		t.Fatalf("calls: %v", e.calls)
	}

	// Samba refuses: the export goes back to what it was
	e.bad = true
	nfs2 := &model.NFSSpec{Enabled: true, Clients: []string{"10.0.0.0/8"}, ReadOnly: true}
	if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, Comment: "x", NFS: nfs2}); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("%v", err)
	}
	e.bad = false
	if b2, _ := os.ReadFile(file); string(b2) != string(b) {
		t.Fatalf("export not restored:\n%s", b2)
	}

	// exportfs fails: file restored, error reported
	e.m.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
		if name == "exportfs" && args[0] == "-ra" && !e.fixed {
			return "", os.ErrInvalid
		}
		return "", nil
	}
	if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, NFS: nfs2}); err == nil {
		t.Fatal("exportfs failure not reported")
	}
	if b2, _ := os.ReadFile(file); string(b2) != string(b) {
		t.Fatalf("export not restored after exportfs failure:\n%s", b2)
	}
	e.fixed = true

	// switching off removes the file; removing the share removes it too
	if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, NFS: &model.NFSSpec{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("export not removed")
	}
	if err := e.m.Update(ctx, model.ShareSpec{Name: "fotos", Browseable: true, NFS: nfs}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Remove(ctx, "fotos"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("export of removed share left behind")
	}
}

func TestValidNFSPolicy(t *testing.T) {
	ok := model.NFSSpec{Enabled: true, Clients: []string{"192.168.1.0/24"}, ReadOnly: true}
	if err := ValidNFS(ok); err != nil {
		t.Fatal(err)
	}
	rw := ok
	rw.ReadOnly = false
	if model.KindOf(ValidNFS(rw)) != model.KindInvalid {
		t.Error("rw without confirmation accepted")
	}
	rw.ConfirmRW = true
	if err := ValidNFS(rw); err != nil {
		t.Error(err)
	}
	for _, bad := range []string{"8.8.8.0/24", "0.0.0.0/1", "128.0.0.0/1", "10.0.0.0/7", "2001:db8::/32"} {
		if _, err := NormalizeClients([]string{bad}); model.KindOf(err) != model.KindInvalid {
			t.Errorf("%s accepted", bad)
		}
	}
	for _, good := range []string{"10.213.218.0/30", "172.16.0.0/12", "fd00::/8", "fe80::/64", "169.254.1.0/24"} {
		if _, err := NormalizeClients([]string{good}); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
}

func TestExportSquashAndCollision(t *testing.T) {
	n := model.NFSSpec{Enabled: true, Clients: []string{"192.168.1.0/24"}, ReadOnly: true, AllSquash: true, AnonUID: 1001, AnonGID: 100}
	if err := ValidNFS(n); err != nil {
		t.Fatal(err)
	}
	txt, err := ExportText("fotos", "/volume1/fotos", n)
	if err != nil || !strings.Contains(txt, "(ro,sync,no_subtree_check,all_squash,anonuid=1001,anongid=100)") || strings.Contains(txt, "root_squash") {
		t.Fatalf("%q %v", txt, err)
	}
	if p, ok := ParseExport([]byte(txt)); !ok || !p.AllSquash || p.AnonUID != 1001 || p.AnonGID != 100 || !p.ReadOnly {
		t.Fatalf("%+v", p)
	}
	for _, bad := range []model.NFSSpec{
		{Enabled: true, Clients: n.Clients, ReadOnly: true, AllSquash: true, AnonUID: 70000},
		{Enabled: true, Clients: n.Clients, ReadOnly: true, AnonUID: 1001},
	} {
		if model.KindOf(ValidNFS(bad)) != model.KindInvalid {
			t.Errorf("%+v accepted", bad)
		}
	}
	// the default export is unchanged
	plain, _ := ExportText("x", "/volume1/x", model.NFSSpec{Enabled: true, Clients: n.Clients})
	if !strings.Contains(plain, "(rw,sync,no_subtree_check,root_squash)") {
		t.Fatal(plain)
	}
}

func TestApplyNFSKeepsForeignExportFile(t *testing.T) {
	e := newOpsEnv(t)
	e.m.ExportsDir = t.TempDir()
	e.m.NFSInstalled = func() bool { return true }
	ctx := context.Background()
	on := &model.NFSSpec{Enabled: true, Clients: []string{"10.0.0.0/24"}, ReadOnly: true}
	if _, err := e.m.applyNFS(ctx, "a b", "/volume1/a", on); err != nil {
		t.Fatal(err)
	}
	// "a_b" shares the file name of "a b"
	if _, err := e.m.applyNFS(ctx, "a_b", "/volume1/b", on); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("collision accepted: %v", err)
	}
	if _, err := e.m.applyNFS(ctx, "a_b", "", &model.NFSSpec{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(ExportFileName(e.m.ExportsDir, "a b")); err != nil || !strings.Contains(string(b), "/volume1/a ") {
		t.Fatalf("export of the other share lost: %q %v", b, err)
	}
}

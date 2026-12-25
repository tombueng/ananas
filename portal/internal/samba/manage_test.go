package samba

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	"nasportal/internal/model"
)

// effective renders a parsed configuration canonically, like testparm -s.
func effective(t *testing.T, files map[string]string, root string) string {
	t.Helper()
	c, err := Parse([]byte(files[root]), func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, os.ErrNotExist
	})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	dump := func(name string, m map[string]string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(&b, "[%s]\n", name)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s=%s\n", k, m[k])
		}
	}
	dump("global", c.Global)
	for _, s := range c.Sections {
		dump(s.Name, s.Params)
	}
	return b.String()
}

func TestMigrationKeepsEffectiveConfig(t *testing.T) {
	conf, _ := os.ReadFile("../mock/smb.conf")
	lay := DefaultLayout()
	before := effective(t, map[string]string{lay.Conf: string(conf)}, lay.Conf)

	global, secs, err := Split(conf)
	if err != nil {
		t.Fatal(err)
	}
	if len(secs) != 13 || secs[0].Name != "ActiveBackupforBusiness" || secs[0].File != "ActiveBackupforBusiness.conf" {
		t.Fatalf("sections: %+v", secs[0])
	}
	if strings.Contains(global, "[share]") || !strings.Contains(global, "workgroup = WORKGROUP") {
		t.Fatalf("global part: %s", global)
	}
	files := map[string]string{lay.Conf: GlobalWithInclude(global, lay.Index)}
	var names []string
	for _, s := range secs {
		files[lay.SharesDir+"/"+s.File] = s.Text
		names = append(names, s.File)
	}
	files[lay.Index] = IndexText(lay.SharesDir, names)
	after := effective(t, files, lay.Conf)
	if before != after {
		t.Fatalf("effective configuration changed:\n--- before\n%s\n--- after\n%s", before, after)
	}
	if !IsMigrated([]byte(files[lay.Conf]), lay.Index) || IsMigrated(conf, lay.Index) {
		t.Fatal("IsMigrated wrong")
	}
	if got := IndexFiles([]byte(files[lay.Index]), lay.SharesDir); len(got) != 13 || got[12] != "web_packages.conf" {
		t.Fatalf("index files: %v", got)
	}
}

func TestSplitRefusesOddLayouts(t *testing.T) {
	for _, src := range []string{
		"[global]\nworkgroup = X\n[a]\npath = /a\n[global]\nlog level = 1\n",
		"[global]\ninclude = /etc/samba/other.conf\n[a]\npath = /a\n",
	} {
		if _, _, err := Split([]byte(src)); err == nil {
			t.Errorf("accepted:\n%s", src)
		}
	}
	_, secs, _ := Split([]byte("[global]\n[a b]\n[A_B]\n[a_b]\n"))
	if secs[0].File != "a_b.conf" || secs[1].File != "A_B_2.conf" || secs[2].File != "a_b_3.conf" {
		t.Errorf("file names: %+v", secs)
	}
}

func TestApplySpec(t *testing.T) {
	conf, _ := os.ReadFile("../mock/smb.conf")
	c, _ := Parse(conf, nil)
	_, secs, _ := Split(conf)
	var share, surveillance RawSection
	for _, s := range secs {
		switch s.Name {
		case "share":
			share = s
		case "surveillance":
			surveillance = s
		}
	}
	own := func(text string) map[string]string {
		cc, _ := Parse([]byte(text), nil)
		return cc.Sections[0].Params
	}
	// switch off recycle bin and previous versions: modules and their parameters go, fruit stays
	out := ApplySpec(share.Text, model.ShareSpec{Name: "share", Comment: "Gemeinsam", Browseable: true}, own(share.Text), c.Global, nil)
	o := own(out)
	if o["vfs objects"] != "" && o["vfs objects"] != "fruit streams_xattr" {
		t.Errorf("vfs objects: %q", o["vfs objects"])
	}
	if _, has := o["vfs objects"]; has {
		t.Errorf("vfs objects equal to global must be removed: %q\n%s", o["vfs objects"], out)
	}
	for k := range o {
		if strings.HasPrefix(k, "recycle:") || strings.HasPrefix(k, "shadow:") {
			t.Errorf("%s left over", k)
		}
	}
	if o["comment"] != "Gemeinsam" || o["read only"] != "no" || o["path"] != "/volume1/share" {
		t.Errorf("params: %v", o)
	}
	// synonyms are replaced, not duplicated
	out = ApplySpec(surveillance.Text, model.ShareSpec{Name: "surveillance", Browseable: false, ReadOnly: false, Recycle: true}, own(surveillance.Text), c.Global, nil)
	if strings.Contains(out, "writeable") || strings.Count(out, "read only") != 1 {
		t.Errorf("synonym handling:\n%s", out)
	}
	o = own(out)
	if o["vfs objects"] != "fruit streams_xattr recycle" || o["recycle:repository"] != "#recycle" || o["recycle:keeptree"] != "yes" {
		t.Errorf("recycle: %v", o)
	}
	// new share copies shadow parameters from [share]
	tpl := ShadowTemplate(c, "fotos", DefaultLayout())
	if tpl["shadow:format"] != "fotos.%Y%m%dT%H%M" || tpl["shadow:snapdir"] != "/volume1/.snapshots" {
		t.Errorf("template: %v", tpl)
	}
	text := NewSectionText(model.ShareSpec{Name: "fotos", Comment: "Fotos", Browseable: true, ShadowCopy: true,
		ValidUsers: []string{"@familie", "alice"}}, "/volume1/fotos", c.Global, tpl)
	nc, err := Parse([]byte(text), nil)
	if err != nil || len(nc.Sections) != 1 {
		t.Fatalf("%v\n%s", err, text)
	}
	p := nc.Sections[0].Params
	if p["path"] != "/volume1/fotos" || p["valid users"] != "@familie alice" || p["vfs objects"] != "fruit streams_xattr shadow_copy2" ||
		p["shadow:format"] != "fotos.%Y%m%dT%H%M" || p["read only"] != "no" {
		t.Errorf("new section: %v\n%s", p, text)
	}
}

func TestValidation(t *testing.T) {
	for _, ok := range []string{"fotos", "Backup-Remote", "web_packages", "a.b"} {
		if ValidShareName(ok) != nil {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", ".hidden", "global", "HOMES", "a/b", "a b", "a]", "x.", strings.Repeat("a", 64)} {
		if ValidShareName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, bad := range []string{"a\nb", "ende\\", "x\x01"} {
		if ValidValue(bad) == nil {
			t.Errorf("value %q accepted", bad)
		}
	}
	if ValidUserList([]string{"@administrators", "alice", "+familie"}) != nil || ValidUserList([]string{"a b"}) == nil || ValidUserList([]string{"x,y"}) == nil {
		t.Error("user list validation")
	}
}

func TestACL(t *testing.T) {
	out := "# file: /volume1/share\nuser::rwx\nuser:alice:rwx\nuser:gast:---\ngroup::r-x\ngroup:familie:r-x\t#effective:r-x\nmask::rwx\nother::---\ndefault:user::rwx\ndefault:user:alice:rwx\n"
	e, def := ParseGetfacl(out)
	if !def || len(e) != 3 || e[0] != (model.ACLEntry{Type: "user", Name: "alice", Perm: "rw"}) || e[1].Perm != "none" || e[2].Perm != "r" {
		t.Fatalf("%+v %v", e, def)
	}
	want := []model.ACLEntry{{Type: "user", Name: "alice", Perm: "rw"}, {Type: "group", Name: "familie", Perm: "r"}}
	if err := ValidACL(want); err != nil {
		t.Fatal(err)
	}
	if s := ACLSpec(want, false); s != "u:alice:rwX,g:familie:r-X" {
		t.Errorf("spec %q", s)
	}
	if s := ACLSpec(want, true); s != "d:u:alice:rwX,d:g:familie:r-X" {
		t.Errorf("default spec %q", s)
	}
	if s := ACLRemoveSpec(e, want, false); s != "u:gast" {
		t.Errorf("remove %q", s)
	}
	for _, bad := range [][]model.ACLEntry{{{Type: "other", Name: "x", Perm: "r"}}, {{Type: "user", Name: "@x", Perm: "r"}},
		{{Type: "user", Name: "x", Perm: "rwx"}}, {{Type: "user", Name: "x", Perm: "r"}, {Type: "user", Name: "x", Perm: "rw"}}} {
		if ValidACL(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// Every setfacl call of the recursive job walks physically (-P) and never follows symlinks.
func TestN5SetfaclPhysical(t *testing.T) {
	old := []model.ACLEntry{{Type: "user", Name: "anna", Perm: "rw"}}
	cmds := RecursiveACLCommands("/volume1/share", old, []model.ACLEntry{{Type: "group", Name: "familie", Perm: "r"}})
	if len(cmds) != 4 {
		t.Fatalf("commands %v", cmds)
	}
	for _, c := range cmds {
		i := -1
		for j, a := range c {
			if a == "setfacl" {
				i = j
			}
		}
		if i < 0 || c[i+1] != "-P" && !(c[i+1] == "-R" && c[i+2] == "-P") {
			t.Errorf("setfacl without -P: %v", c)
		}
	}
}

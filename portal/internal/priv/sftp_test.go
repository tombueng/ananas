package priv

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/config"
	"nasportal/internal/model"
	"nasportal/internal/sftp"
)

func TestSFTPOffRefusesEverything(t *testing.T) {
	cfg := config.Defaults()
	cfg.Helper.StateDir = t.TempDir()
	d := NewDirect(cfg)
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	st, err := d.SFTPStatus(ctx)
	if err != nil || st.Enabled || len(st.Accounts) != 0 {
		t.Errorf("status: %v %+v", err, st)
	}
	req := sftp.Request{Action: sftp.ActServiceOn}
	unavailable := func(what string, err error) {
		if model.KindOf(err) != model.KindUnavailable {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, err = d.SFTPPlan(ctx, req)
	unavailable("plan", err)
	_, err = d.SFTPTest(ctx, "anna")
	unavailable("test", err)
	_, err = d.SFTPLog(ctx)
	unavailable("log", err)
	_, err = d.SFTPApply(ctx, req, "start SFTP access")
	unavailable("apply", err)
	_, err = d.SFTPAccountSave(ctx, sftp.AccountInput{Name: "anna"}, "x")
	unavailable("save", err)
	_, err = d.SFTPAccountDelete(ctx, "anna", "x")
	unavailable("delete", err)
	_, err = d.SFTPRevert(ctx, "x")
	unavailable("revert", err)
	for op, mut := range map[string]bool{"sftp.status": false, "sftp.plan": false, "sftp.test": false, "sftp.log": false,
		"sftp.apply": true, "sftp.account_save": true, "sftp.account_delete": true, "sftp.revert": true} {
		def, ok := adminOps[op]
		if !ok || def.mutating != mut {
			t.Errorf("operation %s: registered=%v mutating=%v", op, ok, def.mutating)
		}
	}
	// the same through the helper's table: refused as long as the switch is off, and nothing was created
	if _, err := adminOps["sftp.apply"].fn(ctx, d, Args{SFTP: &SFTPArgs{Request: req, Confirm: "x"}}); model.KindOf(err) != model.KindUnavailable {
		t.Errorf("dispatch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Helper.StateDir, "sftp")); err == nil {
		t.Error("the helper wrote state while [sftp] is off")
	}
}

// Keys and passwords are never written to the audit log, whatever the field is called in a form.
func TestSFTPAuditHasNoKeys(t *testing.T) {
	key := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIqI4910CfGV/VLbLTy6XXLKZwm/HZQSG/N0iAG0D29c phone"
	args := Args{SFTP: &SFTPArgs{Account: &sftp.AccountInput{Name: "anna", AddKeys: []string{key}, Grants: []sftp.Grant{{Share: "Fotos"}}}, Confirm: "save SFTP account anna"}}
	b, _ := json.Marshal(args)
	var params map[string]any
	_ = json.Unmarshal(b, &params)
	l := &audit.Log{}
	if err := l.Write(model.Actor{User: "alice"}, "sftp.account_save", params, nil, ""); err != nil {
		t.Fatal(err)
	}
	e, _ := l.Tail(5)
	out, _ := json.Marshal(e)
	if strings.Contains(string(out), "AAAAC3") || strings.Contains(string(out), "ssh-ed25519") {
		t.Errorf("a key reached the audit log: %s", out)
	}
	if !strings.Contains(string(out), "Fotos") {
		t.Errorf("the folders should be audited: %s", out)
	}
}

func TestSFTPApplyRunsAsJob(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Defaults()
	cfg.SFTP.Enabled = true
	cfg.Helper.StateDir = filepath.Join(dir, "state")
	cfg.Admin.JobsDir = filepath.Join(dir, "jobs")
	root := filepath.Join(dir, "root")
	for _, p := range []string{"volume1/Fotos", "etc", "srv"} {
		_ = os.MkdirAll(filepath.Join(root, p), 0o755)
	}
	d := NewDirect(cfg)
	d.sftpSt.tweak = func(s *sftp.Service) {
		s.Root, s.Owner = root, os.Getuid()
		s.Run = func(_ context.Context, _ string, name string, args ...string) (string, error) {
			if name == "systemctl" && len(args) > 0 && args[0] == "show" {
				return "ActiveState=inactive\nUnitFileState=disabled", nil
			}
			if name == "ssh-keygen" {
				_ = os.WriteFile(args[len(args)-1], []byte("k"), 0o600)
			}
			return "", nil
		}
		s.Shares = func() ([]sftp.ShareDef, error) { return []sftp.ShareDef{{Name: "Fotos", Path: "/volume1/Fotos"}}, nil }
		s.Users = func() ([]sftp.UserDef, error) { return []sftp.UserDef{{Name: "anna", UID: 1001, GID: 100}}, nil }
	}
	ctx := WithActor(context.Background(), model.Actor{User: "alice"})
	in := sftp.AccountInput{Name: "anna", Create: true, Active: true, AddKeys: []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIqI4910CfGV/VLbLTy6XXLKZwm/HZQSG/N0iAG0D29c"}, Grants: []sftp.Grant{{Share: "Fotos"}}}
	if _, err := d.SFTPAccountSave(ctx, in, "wrong"); model.KindOf(err) != model.KindInvalid {
		t.Fatalf("wrong confirmation: %v", err)
	}
	ref, err := d.SFTPAccountSave(ctx, in, "save SFTP account anna")
	if err != nil || ref.Job == "" {
		t.Fatalf("%v %+v", err, ref)
	}
	for i := 0; i < 200; i++ {
		if out, err := d.JobGet(ctx, ref.Job, 0); err == nil && out.Job.State != "running" {
			if out.Job.State != "ok" {
				t.Fatalf("job: %+v", out)
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st, _ := d.SFTPStatus(ctx)
	if len(st.Accounts) != 1 || st.Accounts[0].State != "active" || st.Revert == nil {
		t.Errorf("status: %+v", st)
	}
	plan, err := d.SFTPTest(ctx, "anna")
	if err != nil || !plan.OK || len(plan.Mounts) != 1 {
		t.Errorf("test: %v %+v", err, plan)
	}
}

func TestSftpSharesCarrySambaAccessRules(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "smb.conf")
	text := `[global]
   workgroup = WG
   hosts allow = 192.168.1.
   veto files = /@eaDir/

[Fotos]
   path = /volume1/Fotos
   valid users = anna @family
   invalid users = ben
   read list = lena
   write list = @fotografen
   read only = yes

[Offen]
   path = /volume1/Offen
   veto files = /*.tmp/
`
	if err := os.WriteFile(conf, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaults()
	cfg.Samba.Conf = conf
	d := NewDirect(cfg)
	shares, err := d.sftpShares()
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]sftp.ShareDef{}
	for _, s := range shares {
		by[s.Name] = s
	}
	f := by["Fotos"]
	if strings.Join(f.ValidUsers, ",") != "anna,@family" || strings.Join(f.InvalidUsers, ",") != "ben" || strings.Join(f.ReadList, ",") != "lena" ||
		strings.Join(f.WriteList, ",") != "@fotografen" || !f.ReadOnly || strings.Join(f.HostsAllow, ",") != "192.168.1." || strings.Join(f.Veto, ",") != "@eaDir" {
		t.Errorf("rules of Fotos: %+v", f)
	}
	if o := by["Offen"]; strings.Join(o.Veto, ",") != "*.tmp" || len(o.ValidUsers) != 0 {
		t.Errorf("rules of Offen: %+v", o)
	}
}

package priv

// Helper operations for system events (timeline), DMI data, VM consoles (VNC address and
// serial console as a byte stream over the helper socket), nasmelder channels and the catalogue.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"

	catalogFiles "nasportal/catalog"
	"nasportal/internal/auth"
	"nasportal/internal/catalog"
	"nasportal/internal/melder"
	"nasportal/internal/model"
	"nasportal/internal/stacks"
	"nasportal/internal/sysexec"
	"nasportal/internal/sysinfo"
	"nasportal/internal/timeline"
	"nasportal/internal/vms"
)

// OpVMSerial is the only streaming operation: after the JSON answer the
// connection carries the raw bytes of the serial console.
const OpVMSerial = "vm.serial"

// V04Backend are the privileged operations of the timeline, DMI, VM consoles, nasmelder and catalogue.
type V04Backend interface {
	SystemEvents(ctx context.Context, since int64) (model.SystemEvents, error)
	SystemDMI(ctx context.Context) (model.DMI, error)
	VMDisplay(ctx context.Context, name string) (model.VNCTarget, error)
	VMSerial(ctx context.Context, name string) (io.ReadWriteCloser, error)
	MelderSettings(ctx context.Context) (model.MelderSettings, error)
	MelderSave(ctx context.Context, ch model.MelderChannels) error
	MelderTest(ctx context.Context, channel string) (model.MelderTest, error)
	CatalogState(ctx context.Context) (model.Catalog, error)
	CatalogInstall(ctx context.Context, id string, accept bool) (model.JobRef, error)
	CatalogRemove(ctx context.Context, id string, deleteData bool, confirm string, removeImage bool) (model.JobRef, error)
}

func init() {
	ops := map[string]opDef{
		"events.system": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SystemEvents(ctx, a.Since) }},
		"system.dmi":    {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.SystemDMI(ctx) }},
		"vm.display":    {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.VMDisplay(ctx, a.Name) }},

		"melder.settings": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.MelderSettings(ctx) }},
		"melder.save": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			if a.Channels == nil {
				return nil, model.Errorf(model.KindInvalid, "missing channels")
			}
			return none(b.MelderSave(ctx, *a.Channels))
		}},
		"melder.test": {true, func(ctx context.Context, b Backend, a Args) (any, error) { return b.MelderTest(ctx, a.Channel) }},

		"catalog.list": {false, func(ctx context.Context, b Backend, a Args) (any, error) { return b.CatalogState(ctx) }},
		"catalog.install": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.CatalogInstall(ctx, a.Name, a.Accept)
		}},
		"catalog.remove": {true, func(ctx context.Context, b Backend, a Args) (any, error) {
			return b.CatalogRemove(ctx, a.Name, a.DeleteData, a.Confirm, a.RemoveImage)
		}},
	}
	for k, v := range ops {
		adminOps[k] = v
	}
}

// ---------------- login audit ----------------

// cleanUser makes an attacker-supplied user name safe for the log: only
// valid account names are kept, anything else (perhaps a password typed
// into the user field) becomes "<ungültig>".
func cleanUser(s string) string {
	if s == "" || auth.ValidUsername(s) {
		return s
	}
	return "<ungültig>"
}

// auditLogin writes one "login" entry per attempt that reached the helper
// (the web process rate-limits before that). The password is never logged.
func (s *Server) auditLogin(ctx context.Context, raw json.RawMessage, data any, err error) {
	if s.Audit == nil {
		return
	}
	var a authArgs
	_ = json.Unmarshal(raw, &a)
	user := cleanUser(strings.TrimSpace(a.User))
	if err == nil {
		if d, ok := s.Backend.(*Direct); ok {
			if acc, ok := data.(model.Account); ok && !inAny(acc.Groups, d.cfg.Auth.AdminGroups) {
				err = model.Errorf(model.KindDenied, "not in an admin group")
			}
		}
	}
	actor := actorOf(ctx)
	if actor.User == "" {
		actor.User = user
	}
	actor.User = cleanUser(actor.User)
	action := "login"
	if acc, ok := data.(model.Account); ok && err == nil && acc.TOTP {
		action = "login.password" // the login completes with totp.verify
	}
	if aerr := s.Audit.Write(actor, action, map[string]any{"user": user}, err, ""); aerr != nil {
		s.logf("audit log: %v", aerr)
	}
}

func inAny(groups, want []string) bool {
	for _, g := range groups {
		for _, w := range want {
			if g == w {
				return true
			}
		}
	}
	return false
}

// ---------------- serial console stream ----------------

// stream serves OpVMSerial on an accepted helper connection.
func (s *Server) stream(conn net.Conn, buffered io.Reader, req request) {
	ctx := context.Background()
	if req.Actor != nil {
		ctx = WithActor(ctx, *req.Actor)
	}
	var a Args
	_ = json.Unmarshal(req.Args, &a)
	rw, err := s.openSerial(ctx, a.Name)
	if err != nil {
		writeResp(conn, response{Kind: model.KindOf(err), Error: err.Error()})
		return
	}
	defer rw.Close()
	writeResp(conn, response{OK: true})
	_ = conn.SetDeadline(time.Time{})
	pipe(conn, io.MultiReader(buffered, conn), rw)
}

// openSerial validates, audits and opens a serial console.
func (s *Server) openSerial(ctx context.Context, name string) (io.ReadWriteCloser, error) {
	rw, err := s.Backend.VMSerial(ctx, name)
	if s.Audit != nil {
		if aerr := s.Audit.Write(actorOf(ctx), OpVMSerial, map[string]any{"name": name}, err, ""); aerr != nil {
			s.logf("audit log: %v", aerr)
		}
	}
	s.logf("action %s by %q: err=%v", OpVMSerial, actorOf(ctx).User, err)
	return rw, err
}

// pipe copies in both directions until one side ends.
func pipe(conn io.Closer, from io.Reader, rw io.ReadWriteCloser) {
	done := make(chan struct{}, 2)
	go func() { io.Copy(rw, from); done <- struct{}{} }()
	go func() { io.Copy(conn.(io.Writer), rw); done <- struct{}{} }()
	<-done
	rw.Close()
	conn.Close()
}

type streamConn struct {
	io.Reader
	net.Conn
}

func (c streamConn) Read(p []byte) (int, error) { return c.Reader.Read(p) }

// VMSerial opens the serial console of a VM through the helper.
func (c Client) VMSerial(ctx context.Context, name string) (io.ReadWriteCloser, error) {
	if c.local != nil {
		return c.local.openSerial(ctx, name)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "root helper not reachable (%s)", c.Socket)
	}
	conn.SetDeadline(time.Now().Add(40 * time.Second))
	req := request{Op: OpVMSerial}
	if a, ok := ActorFrom(ctx); ok {
		req.Actor = &a
	}
	req.Args, _ = json.Marshal(Args{Name: name})
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		conn.Close()
		return nil, fmt.Errorf("helper: %w", err)
	}
	br := bufio.NewReader(conn)
	dec := json.NewDecoder(br)
	var resp response
	if err := dec.Decode(&resp); err != nil {
		conn.Close()
		return nil, fmt.Errorf("helper: %w", err)
	}
	if !resp.OK {
		conn.Close()
		k := resp.Kind
		if k == "" {
			k = model.KindInternal
		}
		return nil, &model.Error{Kind: k, Msg: resp.Error}
	}
	conn.SetDeadline(time.Time{})
	return streamConn{Reader: io.MultiReader(dec.Buffered(), br), Conn: conn}, nil
}

// ---------------- client ----------------

func (c Client) SystemEvents(ctx context.Context, since int64) (model.SystemEvents, error) {
	return callT[model.SystemEvents](c, ctx, "events.system", Args{Since: since})
}
func (c Client) SystemDMI(ctx context.Context) (model.DMI, error) {
	return callT[model.DMI](c, ctx, "system.dmi", nil)
}
func (c Client) VMDisplay(ctx context.Context, name string) (model.VNCTarget, error) {
	return callT[model.VNCTarget](c, ctx, "vm.display", Args{Name: name})
}
func (c Client) MelderSettings(ctx context.Context) (model.MelderSettings, error) {
	return callT[model.MelderSettings](c, ctx, "melder.settings", nil)
}
func (c Client) MelderSave(ctx context.Context, ch model.MelderChannels) error {
	return c.call(ctx, "melder.save", Args{Channels: &ch}, nil)
}
func (c Client) MelderTest(ctx context.Context, channel string) (model.MelderTest, error) {
	return callT[model.MelderTest](c, ctx, "melder.test", Args{Channel: channel})
}
func (c Client) CatalogState(ctx context.Context) (model.Catalog, error) {
	return callT[model.Catalog](c, ctx, "catalog.list", nil)
}
func (c Client) CatalogInstall(ctx context.Context, id string, accept bool) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "catalog.install", Args{Name: id, Accept: accept})
}
func (c Client) CatalogRemove(ctx context.Context, id string, deleteData bool, confirm string, removeImage bool) (model.JobRef, error) {
	return callT[model.JobRef](c, ctx, "catalog.remove", Args{Name: id, DeleteData: deleteData, Confirm: confirm, RemoveImage: removeImage})
}

// ---------------- direct (runs as root) ----------------

func (d *Direct) SystemEvents(ctx context.Context, since int64) (model.SystemEvents, error) {
	ev := model.SystemEvents{Boots: []model.BootEntry{}, Docker: []model.DockerEvent{}}
	out, stderr, err := sysexec.Stdout(ctx, "journalctl", "--list-boots", "-o", "json", "--no-pager")
	if err != nil {
		ev.Errors = append(ev.Errors, "journal: "+strings.TrimSpace(stderr+" "+err.Error()))
	} else {
		boots := timeline.ParseBoots([]byte(out), time.Local)
		// keep boots that end after since, plus the one before (for the downtime)
		for i, b := range boots {
			if b.Last >= since || (i+1 < len(boots) && boots[i+1].Last >= since) {
				ev.Boots = append(ev.Boots, b)
			}
		}
	}
	if d.cfg.Events.Docker {
		raw, err := d.docker.Events(ctx, since, time.Now().Unix())
		if err != nil {
			ev.Errors = append(ev.Errors, "docker: "+err.Error())
		} else {
			ev.Docker = append(ev.Docker, timeline.ParseDockerEvents(raw)...)
		}
	}
	return ev, nil
}

func (d *Direct) SystemDMI(context.Context) (model.DMI, error) { return sysinfo.ReadDMI("/"), nil }

func (d *Direct) VMDisplay(ctx context.Context, name string) (model.VNCTarget, error) {
	return vms.Display(ctx, d.cfg.VMs.URI, name)
}

func (d *Direct) VMSerial(ctx context.Context, name string) (io.ReadWriteCloser, error) {
	return vms.Console(ctx, d.cfg.VMs.URI, name)
}

func (d *Direct) melderMgr() *melder.Manager {
	return &melder.Manager{Config: d.cfg.Melder.Config, Unit: d.cfg.Melder.Unit, Binary: d.cfg.Melder.Binary,
		BackupDir: d.cfg.Admin.BackupDir, Run: d.run}
}

func (d *Direct) MelderSettings(context.Context) (model.MelderSettings, error) {
	return d.melderMgr().Settings()
}
func (d *Direct) MelderSave(ctx context.Context, ch model.MelderChannels) error {
	return d.melderMgr().Save(ctx, ch)
}
func (d *Direct) MelderTest(ctx context.Context, channel string) (model.MelderTest, error) {
	return d.melderMgr().Test(ctx, channel)
}

func (d *Direct) catalogMgr() *catalog.Manager {
	m := &catalog.Manager{Templates: catalogFiles.Files, AppsDir: d.cfg.Catalog.AppsDir, Reserved: d.cfg.Catalog.ReservedPorts,
		Root: "/", BackupDir: d.cfg.Admin.BackupDir, Host: catalog.DefaultHost("/"), Containers: d.docker.List,
		Compose: stacks.ComposeCmd(), Env: sysexec.Env, RemoveImage: d.docker.RemoveImage, SSO: catalogSSO{d}, Gateway: catalogGateway{d}, PortOffset: d.cfg.Gateway.PortOffset, DockerSocket: d.cfg.Docker.Socket}
	if dir := d.cfg.Catalog.Dir; dir != "" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			m.Templates = os.DirFS(dir)
		}
	}
	return m
}

func (d *Direct) CatalogState(ctx context.Context) (model.Catalog, error) {
	return d.catalogMgr().State(ctx), nil
}

func (d *Direct) CatalogInstall(ctx context.Context, id string, accept bool) (model.JobRef, error) {
	dir, run, creds, err := d.catalogMgr().InstallWithCredentials(ctx, id, accept, actorOf(ctx).User)
	if err != nil {
		return model.JobRef{}, err
	}
	ref, err := d.startJob(ctx, "katalog", "App "+id+": installieren", "katalog:"+id, run, dir)
	ref.Credentials = creds // only in this answer, not in the job log or audit log (N-9)
	return ref, err
}

func (d *Direct) CatalogRemove(ctx context.Context, id string, deleteData bool, confirm string, removeImage bool) (model.JobRef, error) {
	dir, run, err := d.catalogMgr().Remove(ctx, id, deleteData, confirm, removeImage)
	if err != nil {
		return model.JobRef{}, err
	}
	title := "App " + id + ": entfernen"
	if deleteData {
		title += " (mit Daten)"
	}
	return d.startJob(ctx, "katalog", title, "katalog:"+id, run, dir)
}

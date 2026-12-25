package priv

// File explorer: the helper starts one short-lived child process per
// request (`nasportal file`) with the UID, GID and supplementary groups of
// the logged-in user – taken from the account database, never from the web
// process – and hands the web process one end of a socket pair to the child
// (SCM_RIGHTS). The data then flows between web process and child directly;
// the helper only waits for the child and writes the audit log.
//
// The web process names the user; a compromised one could name another user, but never
// root or a system account (refused here).

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nasportal/internal/files"
	"nasportal/internal/model"
	"nasportal/internal/samba"
	"nasportal/internal/tenant"
)

// OpDatei is the streaming file operation.
const OpFile = "file"

// DateiBackend opens a file operation and returns the connection to it.
type FileBackend interface {
	FileOpen(ctx context.Context, a files.Job) (*net.UnixConn, error)
}

var _ FileBackend = Client{}

// dateiProgramm: how the helper starts the child (tests replace it).
var fileProgram = func() (files.Program, error) {
	exe, err := os.Executable()
	if err != nil {
		return files.Program{}, err
	}
	return files.Program{Path: exe, Args: []string{"file"}, Env: []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}}, nil
}

// dateiMounts: the mounted volumes shown to administrators (tests replace it).
var fileMounts = func() ([]byte, error) { return os.ReadFile("/proc/self/mountinfo") }

// dateiKonto: tests run without root and keep their own identity.
var fileAccount = func(k files.Account) *files.Account { return &k }

// dateiStarten validates, finds identity and shares, and starts the child.
func (d *Direct) fileStart(ctx context.Context, a files.Job) (*os.File, <-chan error, error) {
	if err := a.Check(); err != nil {
		return nil, nil, err
	}
	user := actorOf(ctx).User
	if user == "" {
		return nil, nil, model.Errorf(model.KindDenied, "file operations need a logged-in user")
	}
	passwd, err1 := d.files.ReadFile("passwd")
	group, err2 := d.files.ReadFile("group")
	if err1 != nil || err2 != nil {
		return nil, nil, model.Errorf(model.KindUnavailable, "cannot read the account database")
	}
	k, err := files.AccountOff(passwd, group, user)
	if err != nil {
		return nil, nil, err
	}
	// regular accounts only (as in internal/accounts): 1000 ≤ UID < 60000
	if k.UID < 1000 || k.UID >= 60000 {
		return nil, nil, model.Errorf(model.KindDenied, "system accounts cannot use the file explorer")
	}
	admin := files.IsAdmin(group, k, d.cfg.Auth.AdminGroups)
	var roots map[string]files.RootInfo
	if tr, handled, err := d.tenantFileRoots(user, k, group, admin); err != nil {
		return nil, nil, err
	} else if handled {
		// a tenant account sees its own folder and nothing else: no Samba shares, no places
		roots = tr
	} else {
		if d.cfg.Samba.Conf == "" {
			return nil, nil, model.Errorf(model.KindUnavailable, "no Samba configuration – no shared folders")
		}
		data, err := os.ReadFile(d.cfg.Samba.Conf)
		if err != nil {
			return nil, nil, model.Errorf(model.KindUnavailable, "cannot read %s", d.cfg.Samba.Conf)
		}
		conf, err := samba.Parse(data, os.ReadFile)
		if err != nil {
			return nil, nil, model.Errorf(model.KindUnavailable, "Samba configuration: %v", err)
		}
		roots = files.RootsOff(conf, k)
	}
	if admin {
		if mi, err := fileMounts(); err == nil {
			vol := map[string]string{}
			if ms, _ := filepath.Glob("/volume[0-9]*"); len(ms) > 0 {
				for _, m := range ms {
					if z, err := filepath.EvalSymlinks(m); err == nil {
						vol[filepath.Base(m)] = z
					}
				}
			}
			for n, w := range files.PlacesOff(mi, vol, func(n string) bool { _, ok := roots[n]; return ok }) {
				roots[n] = w
			}
			daemon, _ := os.ReadFile("/etc/docker/daemon.json")
			for n, w := range files.DockerPlaces(daemon, func(p string) bool { st, err := os.Stat(p); return err == nil && st.IsDir() }, func(n string) bool { _, ok := roots[n]; return ok }) {
				roots[n] = w
			}
		}
	}
	rq, err := FileRequest(a, roots)
	if err != nil {
		return nil, nil, err
	}
	prog, err := fileProgram()
	if err != nil {
		return nil, nil, err
	}
	return files.Start(rq, fileAccount(k), prog)
}

// tenantFileRoots returns the only root of a tenant account (handled = true). An
// administrator of the device is never handled here, even when a tenant lists the
// name. The folder must be a real directory directly below the tenant base (no
// symbolic link) and the primary group of the account must be the tenant group.
func (d *Direct) tenantFileRoots(user string, k files.Account, group []byte, admin bool) (map[string]files.RootInfo, bool, error) {
	if !d.cfg.Tenants.Enabled || admin {
		return nil, false, nil
	}
	svc, err := d.tenantService()
	if err != nil {
		return nil, false, err
	}
	st, err := svc.State()
	if err != nil {
		return nil, false, err
	}
	id, dir, isTenant, err := tenant.FileRoot(st, d.cfg.Tenants.Base, user)
	if !isTenant {
		return nil, false, nil
	}
	if err != nil {
		return nil, true, err
	}
	if !primaryGroupIs(group, k.GID, tenant.GroupName(id)) {
		return nil, true, model.Errorf(model.KindDenied, "the account is not in the tenant group")
	}
	fi, lerr := os.Lstat(dir)
	if lerr != nil || !fi.IsDir() {
		return nil, true, model.Errorf(model.KindUnavailable, "the tenant folder does not exist")
	}
	// the website files (sites/<id>/{www,data,logs}) can run code with the database access of the site: the explorer
	// does not see them, they are reached through the Websites page and SFTP of the site (right "hosting")
	return map[string]files.RootInfo{tenant.FileShare: {Path: dir, Comment: id, DenyTop: []string{tenant.SitesFolder}}}, true, nil
}

// primaryGroupIs: the group file has a group of this name with this GID.
func primaryGroupIs(group []byte, gid uint32, name string) bool {
	for _, l := range strings.Split(string(group), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 3 && f[0] == name && f[2] == strconv.FormatUint(uint64(gid), 10) {
			return true
		}
	}
	return false
}

// DateiAnfrage adds the roots the operation needs (all for "freigaben").
func FileRequest(a files.Job, all map[string]files.RootInfo) (files.Request, error) {
	rq := files.Request{Job: a, Roots: map[string]files.RootInfo{}}
	if a.Op == files.OpShares {
		rq.Roots = all
		return rq, nil
	}
	for _, n := range a.SharesNeeded() {
		info, ok := all[n]
		if !ok {
			return rq, model.Errorf(model.KindNotFound, "shared folder %q does not exist", n)
		}
		rq.Roots[n] = info
	}
	return rq, nil
}

type fileStarter interface {
	fileStart(ctx context.Context, a files.Job) (*os.File, <-chan error, error)
}

// dateiOeffnen starts the operation and audits changes once the child ended.
func (s *Server) fileOpen(ctx context.Context, a files.Job) (*os.File, error) {
	st, ok := s.Backend.(fileStarter)
	if !ok {
		return nil, model.Errorf(model.KindUnavailable, "the helper cannot run file operations")
	}
	actor := actorOf(ctx)
	f, done, err := st.fileStart(ctx, a)
	if err != nil {
		s.fileAudit(actor, a, err)
		return nil, err
	}
	go func() { s.fileAudit(actor, a, <-done) }()
	return f, nil
}

func (s *Server) fileAudit(actor model.Actor, a files.Job, err error) {
	if !a.Writing() {
		return
	}
	if s.Audit != nil {
		if aerr := s.Audit.Write(actor, "file."+a.Op, a.AuditParams(), err, ""); aerr != nil {
			s.logf("audit log: %v", aerr)
		}
	}
	s.logf("action datei.%s by %q: err=%v", a.Op, actor.User, err)
}

// dateiStream serves OpDatei on a helper connection: answer plus the web
// side of the child's socket as SCM_RIGHTS.
func (s *Server) fileStream(conn net.Conn, req request) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if req.Actor != nil {
		ctx = WithActor(ctx, *req.Actor)
	}
	var a Args
	if len(req.Args) == 0 || json.Unmarshal(req.Args, &a) != nil || a.File == nil {
		writeResp(conn, response{Kind: model.KindInvalid, Error: "bad arguments"})
		return
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		writeResp(conn, response{Kind: model.KindInternal, Error: "not a unix connection"})
		return
	}
	f, err := s.fileOpen(ctx, *a.File)
	if err != nil {
		writeResp(conn, response{Kind: model.KindOf(err), Error: err.Error()})
		return
	}
	defer f.Close()
	b, _ := json.Marshal(response{OK: true})
	if _, _, err := uc.WriteMsgUnix(append(b, '\n'), syscall.UnixRights(int(f.Fd())), nil); err != nil {
		s.logf("datei: passing the connection failed: %v", err)
	}
}

// dateiLokal: single-process mode, no socket to the helper.
func (s *Server) fileLocal(ctx context.Context, a files.Job) (*net.UnixConn, error) {
	f, err := s.fileOpen(ctx, a)
	if err != nil {
		return nil, err
	}
	return files.Connection(f)
}

// DateiOeffnen asks the helper for a file operation.
func (c Client) FileOpen(ctx context.Context, a files.Job) (*net.UnixConn, error) {
	if c.local != nil {
		return c.local.fileLocal(ctx, a)
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return nil, model.Errorf(model.KindUnavailable, "root helper not reachable (%s) – is nasportal-helper running?", c.Socket)
	}
	defer conn.Close()
	uc := conn.(*net.UnixConn)
	uc.SetDeadline(time.Now().Add(30 * time.Second))
	req := request{Op: OpFile}
	if act, ok := ActorFrom(ctx); ok {
		req.Actor = &act
	}
	if req.Args, err = json.Marshal(Args{File: &a}); err != nil {
		return nil, err
	}
	if err := json.NewEncoder(uc).Encode(req); err != nil {
		return nil, fmt.Errorf("helper: %w", err)
	}
	// the answer is one short line; the descriptor travels with it
	buf := make([]byte, 64<<10)
	oob := make([]byte, syscall.CmsgSpace(4))
	n, oobn, _, _, err := uc.ReadMsgUnix(buf, oob)
	if err != nil {
		return nil, fmt.Errorf("helper: %w", err)
	}
	var fds []int
	if msgs, err := syscall.ParseSocketControlMessage(oob[:oobn]); err == nil {
		for _, m := range msgs {
			if r, err := syscall.ParseUnixRights(&m); err == nil {
				fds = append(fds, r...)
			}
		}
	}
	close := func() {
		for _, fd := range fds {
			syscall.Close(fd)
		}
	}
	// the rest of a long error line, if any
	data := buf[:n]
	if len(data) == 0 || data[len(data)-1] != '\n' {
		rest, _ := bufio.NewReader(uc).ReadBytes('\n')
		data = append(data, rest...)
	}
	var resp response
	if err := json.Unmarshal(data, &resp); err != nil {
		close()
		return nil, fmt.Errorf("helper: %w", err)
	}
	if !resp.OK {
		close()
		k := resp.Kind
		if k == "" {
			k = model.KindInternal
		}
		return nil, &model.Error{Kind: k, Msg: resp.Error}
	}
	if len(fds) != 1 {
		close()
		return nil, model.Errorf(model.KindInternal, "helper sent no connection")
	}
	syscall.CloseOnExec(fds[0])
	return files.Connection(os.NewFile(uintptr(fds[0]), "datei"))
}

package priv

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/audit"
	"nasportal/internal/auth"
	"nasportal/internal/model"
)

// One request per connection, one JSON object each way.
type request struct {
	Op    string          `json:"op"`
	Args  json.RawMessage `json:"args,omitempty"`
	Actor *model.Actor    `json:"actor,omitempty"`
}

type response struct {
	OK    bool            `json:"ok"`
	Kind  model.Kind      `json:"kind,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

type authArgs struct {
	User     string `json:"user"`
	Password string `json:"password"`
}
type lineArgs struct {
	Line string `json:"line"`
}
type devArgs struct {
	Device string `json:"device"`
}
type mountArgs struct {
	Mount string `json:"mount"`
}
type journalArgs struct {
	Unit  string `json:"unit"`
	Lines int    `json:"lines"`
}
type actionArgs struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Tail   int    `json:"tail,omitempty"`
}

const maxRequest = 64 << 10

// ---------------- client ----------------

// Client talks to the helper over its socket, or – created by NewLocal –
// to an in-process Server (single-process mode), so validation and audit
// are the same in both setups.
type Client struct {
	Socket string
	local  *Server
}

func (c Client) call(ctx context.Context, op string, args, out any) error {
	if c.local != nil {
		return c.local.callLocal(ctx, op, args, out)
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Socket)
	if err != nil {
		return model.Errorf(model.KindUnavailable, "root helper not reachable (%s) – is nasportal-helper running?", c.Socket)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	req := request{Op: op}
	if a, ok := ActorFrom(ctx); ok {
		req.Actor = &a
	}
	if args != nil {
		if req.Args, err = json.Marshal(args); err != nil {
			return err
		}
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return fmt.Errorf("helper: %w", err)
	}
	var resp response
	if err := json.NewDecoder(io.LimitReader(conn, 16<<20)).Decode(&resp); err != nil {
		return fmt.Errorf("helper: %w", err)
	}
	if !resp.OK {
		k := resp.Kind
		if k == "" {
			k = model.KindInternal
		}
		return &model.Error{Kind: k, Msg: resp.Error}
	}
	if out != nil && len(resp.Data) > 0 {
		return json.Unmarshal(resp.Data, out)
	}
	return nil
}

func (c Client) Authenticate(ctx context.Context, user, password string) (model.Account, error) {
	var a model.Account
	err := c.call(ctx, OpAuth, authArgs{user, password}, &a)
	return a, err
}
func (c Client) HardwareCommand(ctx context.Context, line string) error {
	return c.call(ctx, OpHWCommand, lineArgs{line}, nil)
}
func (c Client) SMART(ctx context.Context, dev string) (model.SMART, error) {
	var s model.SMART
	err := c.call(ctx, OpSMART, devArgs{dev}, &s)
	return s, err
}
func (c Client) BtrfsUsage(ctx context.Context, mount string) (model.Btrfs, error) {
	var b model.Btrfs
	err := c.call(ctx, OpBtrfs, mountArgs{mount}, &b)
	return b, err
}
func (c Client) DockerList(ctx context.Context) ([]model.Container, error) {
	var l []model.Container
	err := c.call(ctx, OpDockerList, nil, &l)
	return l, err
}
func (c Client) DockerAction(ctx context.Context, id, action string) error {
	return c.call(ctx, OpDockerAction, actionArgs{ID: id, Action: action}, nil)
}
func (c Client) DockerLogs(ctx context.Context, id string, tail int) ([]string, error) {
	var l []string
	err := c.call(ctx, OpDockerLogs, actionArgs{ID: id, Tail: tail}, &l)
	return l, err
}
func (c Client) VMList(ctx context.Context) ([]model.VM, error) {
	var l []model.VM
	err := c.call(ctx, OpVMList, nil, &l)
	return l, err
}
func (c Client) VMAction(ctx context.Context, name, action string) error {
	return c.call(ctx, OpVMAction, actionArgs{ID: name, Action: action}, nil)
}
func (c Client) Updates(ctx context.Context) (model.Updates, error) {
	var u model.Updates
	err := c.call(ctx, OpUpdates, nil, &u)
	return u, err
}

func (c Client) SambaStatus(ctx context.Context) (model.SambaStatus, error) {
	var s model.SambaStatus
	err := c.call(ctx, OpSambaStatus, nil, &s)
	return s, err
}
func (c Client) SnapshotList(ctx context.Context) ([]string, error) {
	var l []string
	err := c.call(ctx, OpSnapshotList, nil, &l)
	return l, err
}
func (c Client) Journal(ctx context.Context, unit string, lines int) ([]model.LogLine, error) {
	var l []model.LogLine
	err := c.call(ctx, OpJournal, journalArgs{Unit: unit, Lines: lines}, &l)
	return l, err
}

// ---------------- server ----------------

// Server is the root helper.
type Server struct {
	authOnce sync.Once
	authLim  *auth.Limiter

	Backend  Backend
	AllowGID int // besides root, only processes with this primary group …
	AllowUID int // … and (if ≥ 0) this UID – the web service account
	Log      *log.Logger
	Audit    *audit.Log // change log; nil = none
}

// Listen creates the socket with mode 0660 and group ownership.
func Listen(path, group string) (net.Listener, int, error) {
	gid := -1
	if group != "" {
		g, err := user.LookupGroup(group)
		if err != nil {
			return nil, 0, fmt.Errorf("group %q: %w", group, err)
		}
		gid, _ = strconv.Atoi(g.Gid)
	}
	_ = os.Remove(path)
	old := syscall.Umask(0o117)
	ln, err := net.Listen("unix", path)
	syscall.Umask(old)
	if err != nil {
		return nil, 0, err
	}
	if gid >= 0 {
		if err := os.Chown(path, -1, gid); err != nil {
			ln.Close()
			return nil, 0, err
		}
	}
	return ln, gid, os.Chmod(path, 0o660)
}

// Serve handles connections until ln is closed.
func (s *Server) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.handle(conn)
	}
}

func peerCred(conn net.Conn) (*syscall.Ucred, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return nil, errors.New("not a unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return nil, err
	}
	var cred *syscall.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return nil, err
	}
	return cred, cerr
}

func (s *Server) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(90 * time.Second))
	cred, err := peerCred(conn)
	allowed := err == nil && (cred.Uid == 0 || (s.AllowGID >= 0 && int(cred.Gid) == s.AllowGID &&
		(s.AllowUID <= 0 || int(cred.Uid) == s.AllowUID)))
	// Read the request in every case, so a rejected client gets the answer
	// instead of a broken pipe. Nothing in it is used unless allowed.
	var req request
	dec := json.NewDecoder(bufio.NewReader(io.LimitReader(conn, maxRequest)))
	decErr := dec.Decode(&req)
	if !allowed {
		s.logf("rejected connection (cred %+v, err %v)", cred, err)
		writeResp(conn, response{Kind: model.KindDenied, Error: "not allowed"})
		return
	}
	if decErr != nil {
		writeResp(conn, response{Kind: model.KindInvalid, Error: "malformed request"})
		return
	}
	if req.Op == OpVMSerial {
		s.stream(conn, dec.Buffered(), req)
		return
	}
	if req.Op == OpFile || req.Op == "datei" {
		s.fileStream(conn, req)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	if req.Actor != nil {
		ctx = WithActor(ctx, *req.Actor)
	}
	data, err := s.dispatchAudited(ctx, req, cred.Pid)
	if err != nil {
		writeResp(conn, response{Kind: model.KindOf(err), Error: err.Error()})
		return
	}
	raw, err := json.Marshal(data)
	if err != nil {
		writeResp(conn, response{Kind: model.KindInternal, Error: err.Error()})
		return
	}
	writeResp(conn, response{OK: true, Data: raw})
}

func writeResp(w io.Writer, r response) { _ = json.NewEncoder(w).Encode(r) }

func (s *Server) logf(format string, a ...any) {
	if s.Log != nil {
		s.Log.Printf(format, a...)
	}
}

func decode(raw json.RawMessage, v any) error {
	if len(raw) == 0 {
		return model.Errorf(model.KindInvalid, "missing arguments")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return model.Errorf(model.KindInvalid, "bad arguments")
	}
	return nil
}

// dispatch is the whitelist. Anything not listed here is refused.
func (s *Server) dispatch(ctx context.Context, req request, pid int32) (any, error) {
	b := s.Backend
	if op, ok := adminOps[req.Op]; ok {
		var a Args
		if len(req.Args) > 0 {
			if err := json.Unmarshal(req.Args, &a); err != nil {
				return nil, model.Errorf(model.KindInvalid, "bad arguments")
			}
		}
		if op.fn == nil {
			return s.special(ctx, req.Op, a)
		}
		return op.fn(ctx, b, a)
	}
	switch req.Op {
	case OpAuth:
		var a authArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		// the helper limits password checks per user by itself, also
		// against a web process that skips its own limits
		key := strings.ToLower(a.User)
		if ok, _ := s.authLimiter().Attempt(key); !ok {
			s.logf("auth user=%q refused: too many failures", safeUser(a.User))
			return nil, model.Errorf(model.KindBusy, "too many failed logins – try again later")
		}
		acc, err := b.Authenticate(ctx, a.User, a.Password)
		if err == nil {
			s.authLimiter().Reset(key)
		}
		s.logf("auth user=%q ok=%v pid=%d", safeUser(a.User), err == nil, pid)
		return acc, err
	case OpHWCommand:
		var a lineArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		err := b.HardwareCommand(ctx, a.Line)
		s.logf("hardware command %q err=%v pid=%d", a.Line, err, pid)
		return nil, err
	case OpSMART:
		var a devArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		return b.SMART(ctx, a.Device)
	case OpBtrfs:
		var a mountArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		return b.BtrfsUsage(ctx, a.Mount)
	case OpDockerList:
		return b.DockerList(ctx)
	case OpDockerAction:
		var a actionArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		err := b.DockerAction(ctx, a.ID, a.Action)
		s.logf("docker %s %q err=%v pid=%d", a.Action, a.ID, err, pid)
		return nil, err
	case OpDockerLogs:
		var a actionArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		return b.DockerLogs(ctx, a.ID, a.Tail)
	case OpVMList:
		return b.VMList(ctx)
	case OpVMAction:
		var a actionArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		err := b.VMAction(ctx, a.ID, a.Action)
		s.logf("vm %s %q err=%v pid=%d", a.Action, a.ID, err, pid)
		return nil, err
	case OpUpdates:
		return b.Updates(ctx)
	case OpSambaStatus:
		return b.SambaStatus(ctx)
	case OpSnapshotList:
		return b.SnapshotList(ctx)
	case OpJournal:
		var a journalArgs
		if err := decode(req.Args, &a); err != nil {
			return nil, err
		}
		return b.Journal(ctx, a.Unit, a.Lines)
	}
	return nil, model.Errorf(model.KindInvalid, "unknown operation %q", req.Op)
}

// authLimiter: 20 failed password checks per user within 10 minutes.
func (s *Server) authLimiter() *auth.Limiter {
	s.authOnce.Do(func() { s.authLim = auth.NewLimiter(20, 10*time.Minute) })
	return s.authLim
}

// safeUser keeps typed passwords out of logs: only valid user names (N-9).
func safeUser(u string) string {
	if auth.ValidUsername(u) {
		return u
	}
	return "<ungültig>"
}

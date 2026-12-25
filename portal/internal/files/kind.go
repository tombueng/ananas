package files

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"nasportal/internal/model"
)

// KindMain is `nasportal file`: carry out one request from stdin as the
// calling user. The root helper starts it with the user's identity.
func KindMain() int {
	if os.Geteuid() == 0 || os.Getuid() == 0 {
		fmt.Fprintln(os.Stderr, "nasportal file: refusing to run as root")
		return 2
	}
	debug.SetGCPercent(50)
	debug.SetMemoryLimit(32 << 20)
	signal.Ignore(syscall.SIGPIPE) // a closed connection is an error, not a signal
	// in the background of the NAS: lower CPU (and with it I/O) priority
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 10)
	syscall.Umask(0o022)
	err := Execute(bufio.NewReaderSize(os.Stdin, 64<<10), os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// Konto is the identity a child runs with (from /etc/passwd and /etc/group).
type Account struct {
	Name   string
	UID    uint32
	GID    uint32
	Groups []uint32
	Home   string
}

// KontoAus looks a user up in passwd/group data. Supplementary groups come
// from the group file, never from the client.
func AccountOff(passwd, group []byte, user string) (Account, error) {
	k := Account{Name: user}
	found := false
	for _, l := range strings.Split(string(passwd), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 7 || f[0] != user {
			continue
		}
		uid, err1 := strconv.ParseUint(f[2], 10, 32)
		gid, err2 := strconv.ParseUint(f[3], 10, 32)
		if err1 != nil || err2 != nil {
			return k, model.Errorf(model.KindInternal, "broken passwd entry for %q", user)
		}
		k.UID, k.GID, k.Home = uint32(uid), uint32(gid), f[5]
		found = true
		break
	}
	if !found {
		return k, model.Errorf(model.KindDenied, "user %q not found", user)
	}
	k.Groups = []uint32{k.GID}
	for _, l := range strings.Split(string(group), "\n") {
		f := strings.Split(l, ":")
		if len(f) < 4 {
			continue
		}
		for _, m := range strings.Split(f[3], ",") {
			if strings.TrimSpace(m) == user {
				if gid, err := strconv.ParseUint(f[2], 10, 32); err == nil && uint32(gid) != k.GID {
					k.Groups = append(k.Groups, uint32(gid))
				}
				break
			}
		}
	}
	return k, nil
}

// Programm is the command line of a child process.
type Program struct {
	Path string
	Args []string
	Env  []string
}

// Frist: hard time limits per operation (copy and delete of big trees may
// take a while; transfers are watched for idleness by the web process).
func Deadline(a Job) time.Duration {
	switch {
	case a.Stream():
		return 24 * time.Hour
	case a.Lang():
		return 4 * time.Hour
	}
	return 2 * time.Minute
}

var running = struct {
	sync.Mutex
	n int
}{}

// MaxKinder: child processes at the same time (helper side).
const MaxKinder = 24

// Starte starts the child for anf and returns the web side of its socket.
// With konto == nil the child keeps the caller's identity (tests). fertig
// delivers the result once the child has exited.
func Start(rq Request, account *Account, prog Program) (web *os.File, done <-chan error, err error) {
	running.Lock()
	if running.n >= MaxKinder {
		running.Unlock()
		return nil, nil, model.Errorf(model.KindBusy, "too many file operations at once – try again in a moment")
	}
	running.n++
	running.Unlock()
	free := func() {
		running.Lock()
		running.n--
		running.Unlock()
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		free()
		return nil, nil, err
	}
	kind := os.NewFile(uintptr(fds[0]), "datei-kind")
	web = os.NewFile(uintptr(fds[1]), "datei-web")
	cmd := exec.Command(prog.Path, prog.Args...)
	cmd.Env = prog.Env
	cmd.Dir = "/"
	cmd.Stdin = kind
	cmd.Stdout = kind
	stderr := &limited{max: 2048}
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGKILL}
	if account != nil {
		if account.UID == 0 {
			kind.Close()
			web.Close()
			free()
			return nil, nil, model.Errorf(model.KindDenied, "file operations never run as root")
		}
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: account.UID, Gid: account.GID, Groups: account.Groups}
	}
	if err := cmd.Start(); err != nil {
		kind.Close()
		web.Close()
		free()
		return nil, nil, model.Errorf(model.KindUnavailable, "cannot start file process: %v", err)
	}
	kind.Close()
	if err := writeLine(web, rq); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		web.Close()
		free()
		return nil, nil, err
	}
	ch := make(chan error, 1)
	go func() {
		defer free()
		t := time.AfterFunc(Deadline(rq.Job), func() { cmd.Process.Kill() })
		err := cmd.Wait()
		t.Stop()
		if err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				err = errors.New(msg)
			}
		}
		ch <- err
	}()
	return web, ch, nil
}

// InProzess runs the request in a goroutine of this process (demo mode):
// the same code path, without changing identity.
func InProcess(rq Request) (*net.UnixConn, <-chan error, error) {
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	kindF := os.NewFile(uintptr(fds[0]), "datei-kind")
	webF := os.NewFile(uintptr(fds[1]), "datei-web")
	kind, err1 := net.FileConn(kindF)
	web, err2 := Connection(webF)
	kindF.Close()
	if err1 != nil || err2 != nil {
		if kind != nil {
			kind.Close()
		}
		if web != nil {
			web.Close()
		}
		return nil, nil, errors.Join(err1, err2)
	}
	if err := writeLine(web, rq); err != nil {
		kind.Close()
		web.Close()
		return nil, nil, err
	}
	ch := make(chan error, 1)
	go func() {
		err := Execute(bufio.NewReaderSize(kind, 64<<10), kind)
		kind.Close()
		ch <- err
	}()
	return web, ch, nil
}

// Verbindung turns the web side of the socket into a connection with
// deadlines (the file itself is closed).
func Connection(f *os.File) (*net.UnixConn, error) {
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	uc, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("not a unix socket")
	}
	return uc, nil
}

type limited struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (b *limited) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if rest := b.max - b.buf.Len(); rest > 0 {
		b.buf.Write(p[:min(rest, len(p))])
	}
	return len(p), nil
}

func (b *limited) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

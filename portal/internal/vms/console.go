package vms

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"nasportal/internal/model"
)

// ---------------- VNC ----------------

type domXML struct {
	Devices struct {
		Graphics []struct {
			Type    string `xml:"type,attr"`
			Port    string `xml:"port,attr"`
			Listen  string `xml:"listen,attr"`
			Listens []struct {
				Type    string `xml:"type,attr"`
				Address string `xml:"address,attr"`
				Socket  string `xml:"socket,attr"`
			} `xml:"listen"`
		} `xml:"graphics"`
	} `xml:"devices"`
}

func loopback(addr string) bool {
	if addr == "localhost" {
		return true
	}
	ip := net.ParseIP(addr)
	return ip != nil && ip.IsLoopback()
}

// ParseVNC finds the VNC server of a running domain in its live XML. Only a
// server bound to the loopback interface is accepted: the portal is then the
// only way in, behind its login.
func ParseVNC(data []byte) (model.VNCTarget, error) {
	var d domXML
	if err := xml.Unmarshal(data, &d); err != nil {
		return model.VNCTarget{}, model.Errorf(model.KindInternal, "domain XML: %v", err)
	}
	for _, g := range d.Devices.Graphics {
		if g.Type != "vnc" {
			continue
		}
		addr := g.Listen
		for _, l := range g.Listens {
			switch l.Type {
			case "socket":
				return model.VNCTarget{}, model.Errorf(model.KindUnavailable, "VNC listens on a Unix socket – not supported")
			case "address":
				if l.Address != "" {
					addr = l.Address
				}
			}
		}
		if addr == "" {
			addr = "127.0.0.1" // libvirt default (vnc_listen in qemu.conf)
		}
		if !loopback(addr) {
			return model.VNCTarget{}, model.Errorf(model.KindDenied,
				"VNC of this VM listens on %s; the portal only connects to VNC bound to 127.0.0.1 (listen='127.0.0.1' in the domain XML)", addr)
		}
		port, err := strconv.Atoi(g.Port)
		if err != nil || port <= 0 || port > 65535 {
			return model.VNCTarget{}, model.Errorf(model.KindBusy, "VNC port not assigned – is the VM running?")
		}
		host := "127.0.0.1"
		if ip := net.ParseIP(addr); ip != nil {
			host = ip.String()
		}
		return model.VNCTarget{Host: host, Port: port}, nil
	}
	return model.VNCTarget{}, model.Errorf(model.KindUnavailable, "this VM has no VNC display")
}

func requireRunning(ctx context.Context, uri, name string) error {
	if !ValidName(name) {
		return model.Errorf(model.KindInvalid, "invalid VM name")
	}
	st, err := virsh(ctx, uri, "domstate", name)
	if err != nil {
		return err
	}
	if s := strings.TrimSpace(st); s != "running" && s != "paused" {
		return model.Errorf(model.KindBusy, "VM %s is not running (%s)", name, s)
	}
	return nil
}

// Display returns the loopback VNC address of a running domain.
func Display(ctx context.Context, uri, name string) (model.VNCTarget, error) {
	if err := requireRunning(ctx, uri, name); err != nil {
		return model.VNCTarget{}, err
	}
	out, err := virsh(ctx, uri, "dumpxml", name)
	if err != nil {
		return model.VNCTarget{}, err
	}
	return ParseVNC([]byte(out))
}

// ---------------- serial console ----------------

const (
	ioctlTIOCSPTLCK = 0x40045431
	ioctlTIOCGPTN   = 0x80045430
	ioctlTIOCSWINSZ = 0x5414
)

func ioctl(fd, req, arg uintptr) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, fd, req, arg); e != 0 {
		return e
	}
	return nil
}

// OpenPTY returns a new pseudo terminal (master, slave) with 80×24 cells.
func OpenPTY() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	var unlock int32
	if err := ioctl(master.Fd(), ioctlTIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); err != nil {
		master.Close()
		return nil, nil, err
	}
	var n uint32
	if err := ioctl(master.Fd(), ioctlTIOCGPTN, uintptr(unsafe.Pointer(&n))); err != nil {
		master.Close()
		return nil, nil, err
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(n), 10), os.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	ws := [4]uint16{24, 80, 0, 0} // rows, cols, xpixel, ypixel
	_ = ioctl(slave.Fd(), ioctlTIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
	return master, slave, nil
}

// ptyProc is a program on a pty; Close ends it.
type ptyProc struct {
	master *os.File
	cmd    *exec.Cmd
	once   sync.Once
	done   chan struct{}
}

func (p *ptyProc) Read(b []byte) (int, error) {
	n, err := p.master.Read(b)
	if err != nil && errors.Is(err, syscall.EIO) {
		err = io.EOF // the program has exited
	}
	return n, err
}

func (p *ptyProc) Write(b []byte) (int, error) { return p.master.Write(b) }

func (p *ptyProc) Close() error {
	p.once.Do(func() {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-p.done:
			case <-time.After(2 * time.Second):
				_ = p.cmd.Process.Kill()
				<-p.done
			}
		}
		p.master.Close()
	})
	return nil
}

// StartOnPTY runs argv with a new pty as controlling terminal.
func StartOnPTY(env []string, argv ...string) (io.ReadWriteCloser, error) {
	master, slave, err := OpenPTY()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		master.Close()
		slave.Close()
		return nil, err
	}
	slave.Close()
	p := &ptyProc{master: master, cmd: cmd, done: make(chan struct{})}
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}

// Console attaches to the serial console of a running domain
// (`virsh console --force`, which takes over an existing session).
// The guest needs a getty on ttyS0 for a login prompt.
func Console(ctx context.Context, uri, name string) (io.ReadWriteCloser, error) {
	if err := requireRunning(ctx, uri, name); err != nil {
		return nil, err
	}
	return StartOnPTY([]string{"LC_ALL=C", "TERM=xterm-256color", "PATH=/usr/bin:/bin:/usr/sbin:/sbin"},
		"virsh", "-c", uri, "console", "--force", name)
}

package vms

import (
	"io"
	"strings"
	"testing"
	"time"

	"nasportal/internal/model"
)

func TestParseVNC(t *testing.T) {
	ok := `<domain type='kvm'><name>ha</name><devices>
<graphics type='spice' port='5901' listen='0.0.0.0'/>
<graphics type='vnc' port='5900' autoport='yes' listen='127.0.0.1'><listen type='address' address='127.0.0.1'/></graphics>
</devices></domain>`
	v, err := ParseVNC([]byte(ok))
	if err != nil || v.Host != "127.0.0.1" || v.Port != 5900 {
		t.Fatalf("%+v %v", v, err)
	}
	cases := map[string]model.Kind{
		`<domain><devices><graphics type='vnc' port='5900' listen='0.0.0.0'/></devices></domain>`:                                         model.KindDenied,
		`<domain><devices><graphics type='vnc' port='5900'><listen type='address' address='192.168.1.52'/></graphics></devices></domain>`: model.KindDenied,
		`<domain><devices><graphics type='vnc' port='-1' listen='127.0.0.1'/></devices></domain>`:                                         model.KindBusy,
		`<domain><devices><graphics type='vnc'><listen type='socket' socket='/run/x.sock'/></graphics></devices></domain>`:                model.KindUnavailable,
		`<domain><devices></devices></domain>`: model.KindUnavailable,
	}
	for x, want := range cases {
		if _, err := ParseVNC([]byte(x)); model.KindOf(err) != want {
			t.Errorf("%s: %v, want %s", x, err, want)
		}
	}
	if v, err := ParseVNC([]byte(`<domain><devices><graphics type='vnc' port='5902'><listen type='address' address='::1'/></graphics></devices></domain>`)); err != nil || v.Host != "::1" {
		t.Errorf("ipv6 loopback: %+v %v", v, err)
	}
}

func TestStartOnPTY(t *testing.T) {
	p, err := StartOnPTY([]string{"PATH=/usr/bin:/bin"}, "sh", "-c", "tty >/dev/null && echo is-a-tty; read x; echo got:$x")
	if err != nil {
		t.Skipf("no pty available: %v", err)
	}
	defer p.Close()
	p.Write([]byte("hello\n"))
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(p)
		done <- string(b)
	}()
	select {
	case out := <-done:
		if !strings.Contains(out, "is-a-tty") || !strings.Contains(out, "got:hello") {
			t.Fatalf("output %q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
}

func TestDomiflist(t *testing.T) {
	out := " vnet0   bridge   br0   virtio   52:54:00:12:34:56\n vnet1   network  default  virtio  52:54:00:aa:bb:cc\n"
	if !ParseDomiflistHasBridge(out, "br0") || ParseDomiflistHasBridge(out, "br1") {
		t.Fatal("domiflist")
	}
}

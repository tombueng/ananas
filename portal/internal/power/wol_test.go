package power

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"
)

func TestMagicPacket(t *testing.T) {
	mac, err := ParseMAC("00:11:32:AA:bb:cc")
	if err != nil {
		t.Fatal(err)
	}
	p := MagicPacket(mac)
	if len(p) != 102 || !bytes.Equal(p[:6], bytes.Repeat([]byte{0xff}, 6)) {
		t.Fatalf("%x", p)
	}
	for i := 0; i < 16; i++ {
		if !bytes.Equal(p[6+i*6:12+i*6], mac) {
			t.Fatalf("repeat %d", i)
		}
	}
	if m, err := ParseMAC("00-11-32-aa-bb-cc"); err != nil || !bytes.Equal(m, mac) {
		t.Fatal(m, err)
	}
	for _, bad := range []string{"", "00:11:32:aa:bb", "zz:11:32:aa:bb:cc", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "0011.3200.aabb.ccdd.eeff.0011"} {
		if _, err := ParseMAC(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestSendWOLLoopback(t *testing.T) {
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	mac, _ := ParseMAC("00:11:32:aa:bb:cc")
	got := make(chan []byte, 1)
	go func() {
		b := make([]byte, 200)
		pc.SetReadDeadline(time.Now().Add(3 * time.Second))
		n, _, _ := pc.ReadFrom(b)
		got <- b[:n]
	}()
	if err := sendTo(context.Background(), mac, pc.LocalAddr().String()); err != nil {
		t.Fatal(err)
	}
	if p := <-got; !bytes.Equal(p, MagicPacket(mac)) {
		t.Fatalf("received %x", p)
	}
	if err := SendWOL(context.Background(), mac, "not-an-ip"); err == nil {
		t.Fatal("bad broadcast")
	}
}

func TestReachable(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	if !Reachable(context.Background(), "127.0.0.1", port) {
		t.Fatal("listening port")
	}
	if Reachable(context.Background(), "", 22) {
		t.Fatal("no host")
	}
}

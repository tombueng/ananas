package wsock

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// client is a tiny test client that masks its frames.
type client struct {
	conn net.Conn
	br   *bufio.Reader
}

func dial(t *testing.T, url string, proto string) (*client, string) {
	c, err := net.Dial("tcp", strings.TrimPrefix(url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	req := "GET /ws HTTP/1.1\r\nHost: x\r\nUpgrade: websocket\r\nConnection: keep-alive, Upgrade\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n"
	if proto != "" {
		req += "Sec-WebSocket-Protocol: " + proto + "\r\n"
	}
	c.Write([]byte(req + "\r\n"))
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 101 || resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("handshake: %d %v", resp.StatusCode, resp.Header)
	}
	return &client{c, br}, resp.Header.Get("Sec-WebSocket-Protocol")
}

func (c *client) send(fin bool, op byte, p []byte) {
	b0 := op
	if fin {
		b0 |= 0x80
	}
	hdr := []byte{b0}
	switch n := len(p); {
	case n <= 125:
		hdr = append(hdr, 0x80|byte(n))
	case n <= 0xffff:
		hdr = append(hdr, 0x80|126)
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := make([]byte, 4)
	rand.Read(mask)
	m := make([]byte, len(p))
	for i := range p {
		m[i] = p[i] ^ mask[i%4]
	}
	c.conn.Write(append(append(hdr, mask...), m...))
}

func (c *client) recv(t *testing.T) (byte, []byte) {
	c.conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var h [2]byte
	if _, err := io.ReadFull(c.br, h[:]); err != nil {
		t.Fatal(err)
	}
	n := int(h[1] & 0x7f)
	if n == 126 {
		var b [2]byte
		io.ReadFull(c.br, b[:])
		n = int(binary.BigEndian.Uint16(b[:]))
	} else if n == 127 {
		var b [8]byte
		io.ReadFull(c.br, b[:])
		n = int(binary.BigEndian.Uint64(b[:]))
	}
	p := make([]byte, n)
	io.ReadFull(c.br, p)
	return h[0] & 0x0f, p
}

// echo is an io.ReadWriteCloser that upper-cases what is written.
type echo struct {
	pr *io.PipeReader
	pw *io.PipeWriter
}

func (e *echo) Read(b []byte) (int, error)  { return e.pr.Read(b) }
func (e *echo) Write(b []byte) (int, error) { return e.pw.Write(bytes.ToUpper(b)) }
func (e *echo) Close() error                { e.pw.Close(); return e.pr.Close() }

func TestEchoBridge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r, []string{"binary"})
		if err != nil {
			return
		}
		pr, pw := io.Pipe()
		Bridge(r.Context(), c, &echo{pr, pw}, nil)
	}))
	defer srv.Close()
	c, proto := dial(t, srv.URL, "base64, binary")
	if proto != "binary" {
		t.Fatalf("subprotocol %q", proto)
	}
	c.send(true, OpText, []byte("hello"))
	if op, p := c.recv(t); op != OpBinary || string(p) != "HELLO" {
		t.Fatalf("got %d %q", op, p)
	}
	// fragmented message with a ping in between
	c.send(false, OpBinary, []byte("ab"))
	c.send(true, OpPing, []byte("p"))
	if op, p := c.recv(t); op != OpPong || string(p) != "p" {
		t.Fatalf("pong: %d %q", op, p)
	}
	c.send(true, OpContinuation, []byte("cd"))
	if _, p := c.recv(t); string(p) != "ABCD" {
		t.Fatalf("fragments: %q", p)
	}
	big := bytes.Repeat([]byte("x"), 70000)
	c.send(true, OpBinary, big)
	got := 0
	for got < len(big) {
		_, p := c.recv(t)
		got += len(p)
	}
	c.send(true, OpClose, []byte{0x03, 0xe8})
	if op, _ := c.recv(t); op != OpClose {
		t.Fatalf("close answer: %d", op)
	}
}

func TestRejectsUnmasked(t *testing.T) {
	done := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := Upgrade(w, r, nil)
		if err != nil {
			return
		}
		_, _, err = c.ReadMessage()
		done <- err
	}))
	defer srv.Close()
	c, _ := dial(t, srv.URL, "")
	c.conn.Write([]byte{0x81, 0x02, 'h', 'i'}) // no mask bit
	if op, p := c.recv(t); op != OpClose || binary.BigEndian.Uint16(p) != 1002 {
		t.Fatalf("expected close 1002, got %d %v", op, p)
	}
	if err := <-done; err == nil {
		t.Fatal("unmasked frame accepted")
	}
}

func TestHandshakeChecks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { Upgrade(w, r, nil) }))
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("plain GET: %v %v", resp, err)
	}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "8")
	resp, _ = http.DefaultClient.Do(req)
	if resp.StatusCode != http.StatusUpgradeRequired {
		t.Fatalf("old version: %d", resp.StatusCode)
	}
}

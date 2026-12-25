// Package wsock is a minimal WebSocket server (RFC 6455) on top of
// net/http: handshake, masked client frames, fragmentation, ping/pong and
// close. It is enough to tunnel the VNC (noVNC, subprotocol "binary") and
// serial consoles; it has no extensions (no compression).
package wsock

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Opcodes.
const (
	OpContinuation = 0x0
	OpText         = 0x1
	OpBinary       = 0x2
	OpClose        = 0x8
	OpPing         = 0x9
	OpPong         = 0xA
)

// MaxMessage limits incoming messages.
const MaxMessage = 1 << 20

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

// Conn is an established WebSocket connection.
type Conn struct {
	Subprotocol string
	conn        net.Conn
	br          *bufio.Reader
	wmu         sync.Mutex
	closed      bool
}

func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// AcceptKey computes Sec-WebSocket-Accept.
func AcceptKey(key string) string {
	h := sha1.Sum([]byte(key + guid))
	return base64.StdEncoding.EncodeToString(h[:])
}

// IsUpgrade reports whether r asks for a WebSocket.
func IsUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet && headerHas(r.Header, "Connection", "upgrade") && headerHas(r.Header, "Upgrade", "websocket")
}

// Upgrade completes the handshake. protocols are the supported
// subprotocols; the first one the client offers is selected.
func Upgrade(w http.ResponseWriter, r *http.Request, protocols []string) (*Conn, error) {
	if !IsUpgrade(r) {
		http.Error(w, "WebSocket upgrade expected", http.StatusBadRequest)
		return nil, errors.New("not a websocket request")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		http.Error(w, "unsupported WebSocket version", http.StatusUpgradeRequired)
		return nil, errors.New("unsupported version")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 16 {
		http.Error(w, "bad Sec-WebSocket-Key", http.StatusBadRequest)
		return nil, errors.New("bad key")
	}
	proto := ""
	for _, v := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(v, ",") {
			p = strings.TrimSpace(p)
			for _, s := range protocols {
				if proto == "" && p == s {
					proto = s
				}
			}
		}
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "upgrade not possible", http.StatusInternalServerError)
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{}) // the server's read/write timeouts no longer apply
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + AcceptKey(key) + "\r\n"
	if proto != "" {
		resp += "Sec-WebSocket-Protocol: " + proto + "\r\n"
	}
	if _, err := conn.Write([]byte(resp + "\r\n")); err != nil {
		conn.Close()
		return nil, err
	}
	return &Conn{Subprotocol: proto, conn: conn, br: brw.Reader}, nil
}

// errors for protocol violations; the connection is closed with 1002
var errProtocol = errors.New("websocket protocol error")

func (c *Conn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(c.br, h[:]); err != nil {
		return
	}
	fin, op = h[0]&0x80 != 0, h[0]&0x0f
	if h[0]&0x70 != 0 || h[1]&0x80 == 0 { // reserved bits or unmasked client frame
		return false, 0, nil, errProtocol
	}
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if op >= 0x8 && (n > 125 || !fin) {
		return false, 0, nil, errProtocol
	}
	if n > MaxMessage {
		return false, 0, nil, fmt.Errorf("frame too large (%d bytes)", n)
	}
	var mask [4]byte
	if _, err = io.ReadFull(c.br, mask[:]); err != nil {
		return
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return fin, op, payload, nil
}

// ReadMessage returns the next text or binary message. Pings are answered,
// a close frame is answered and reported as io.EOF.
func (c *Conn) ReadMessage() (int, []byte, error) {
	var msgOp byte
	var msg []byte
	for {
		fin, op, p, err := c.readFrame()
		if err != nil {
			if errors.Is(err, errProtocol) {
				c.CloseWith(1002, "protocol error")
			}
			return 0, nil, err
		}
		switch op {
		case OpPing:
			if err := c.write(OpPong, p); err != nil {
				return 0, nil, err
			}
			continue
		case OpPong:
			continue
		case OpClose:
			code := 1000
			if len(p) >= 2 {
				code = int(binary.BigEndian.Uint16(p))
			}
			c.CloseWith(code, "")
			return 0, nil, io.EOF
		case OpText, OpBinary:
			if msgOp != 0 {
				c.CloseWith(1002, "unfinished message")
				return 0, nil, errProtocol
			}
			msgOp, msg = op, p
		case OpContinuation:
			if msgOp == 0 {
				c.CloseWith(1002, "unexpected continuation")
				return 0, nil, errProtocol
			}
			if len(msg)+len(p) > MaxMessage {
				c.CloseWith(1009, "message too large")
				return 0, nil, errors.New("message too large")
			}
			msg = append(msg, p...)
		default:
			c.CloseWith(1002, "unknown opcode")
			return 0, nil, errProtocol
		}
		if fin {
			return int(msgOp), msg, nil
		}
	}
}

func (c *Conn) write(op byte, p []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return net.ErrClosed
	}
	hdr := []byte{0x80 | op, 0}
	switch n := len(p); {
	case n <= 125:
		hdr[1] = byte(n)
	case n <= 0xffff:
		hdr[1] = 126
		hdr = binary.BigEndian.AppendUint16(hdr, uint16(n))
	default:
		hdr[1] = 127
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
	if _, err := c.conn.Write(append(hdr, p...)); err != nil {
		return err
	}
	if op == OpClose {
		c.closed = true
	}
	return nil
}

// WriteMessage sends one unfragmented message.
func (c *Conn) WriteMessage(op int, p []byte) error { return c.write(byte(op), p) }

// Ping sends a ping (keeps proxies from closing idle connections).
func (c *Conn) Ping() error { return c.write(OpPing, nil) }

// CloseWith sends a close frame (once) and closes the connection.
func (c *Conn) CloseWith(code int, reason string) error {
	if len(reason) > 120 {
		reason = reason[:120]
	}
	p := binary.BigEndian.AppendUint16(nil, uint16(code))
	_ = c.write(OpClose, append(p, reason...))
	return c.conn.Close()
}

// Close closes normally (1000).
func (c *Conn) Close() error { return c.CloseWith(1000, "") }

// Bridge copies messages from the WebSocket to rw and data from rw to the
// WebSocket (as binary messages) until either side ends or ctx is done.
// It closes both. check runs every 15 s; returning false ends the session
// (e.g. logout) with the given close code.
func Bridge(ctx context.Context, c *Conn, rw io.ReadWriteCloser, check func() bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { // websocket -> rw
		defer cancel()
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			if _, err := rw.Write(msg); err != nil {
				return
			}
		}
	}()
	go func() { // rw -> websocket
		defer cancel()
		buf := make([]byte, 32<<10)
		for {
			n, err := rw.Read(buf)
			if n > 0 {
				if werr := c.WriteMessage(OpBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			rw.Close()
			c.Close()
			return
		case <-t.C:
			if check != nil && !check() {
				rw.Close()
				c.CloseWith(4001, "session ended")
				return
			}
			_ = c.Ping()
		}
	}
}

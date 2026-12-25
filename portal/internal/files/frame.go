package files

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
)

// Payloads travel in frames, so the reader can tell a complete answer from
// one that broke off (the child died, the disk failed): only a zero-length
// frame ends a payload cleanly.

// RahmenSchreiber buffers up to 64 KiB and writes each buffer as one frame.
type FrameWriter struct {
	w   io.Writer
	buf []byte
}

func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{w: w, buf: make([]byte, 4, 4+frameSize)}
}

func (r *FrameWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		free := cap(r.buf) - len(r.buf)
		k := min(free, len(p))
		r.buf = append(r.buf, p[:k]...)
		p = p[k:]
		n += k
		if len(r.buf) == cap(r.buf) {
			if err := r.Flush(); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// WriteString lets json and fmt write without extra copies.
func (r *FrameWriter) WriteString(s string) (int, error) { return r.Write([]byte(s)) }

// Flush sends the buffered bytes as one frame.
func (r *FrameWriter) Flush() error {
	if len(r.buf) == 4 {
		return nil
	}
	binary.BigEndian.PutUint32(r.buf[:4], uint32(len(r.buf)-4))
	_, err := r.w.Write(r.buf)
	r.buf = r.buf[:4]
	return err
}

// Close flushes and writes the end frame.
func (r *FrameWriter) Close() error {
	if err := r.Flush(); err != nil {
		return err
	}
	_, err := r.w.Write([]byte{0, 0, 0, 0})
	return err
}

// ErrAbgebrochen: the payload ended without its end frame.
var ErrAborted = errors.New("file operation broke off")

// RahmenLeser reads a framed payload; io.EOF only after the end frame.
type FrameReader struct {
	r    io.Reader
	rest int
	end  bool
}

func NewFrameReader(r io.Reader) *FrameReader { return &FrameReader{r: r} }

func (r *FrameReader) Read(p []byte) (int, error) {
	if r.end {
		return 0, io.EOF
	}
	if r.rest == 0 {
		var h [4]byte
		if _, err := io.ReadFull(r.r, h[:]); err != nil {
			return 0, ErrAborted
		}
		n := binary.BigEndian.Uint32(h[:])
		if n == 0 {
			r.end = true
			return 0, io.EOF
		}
		if n > frameSize {
			return 0, ErrAborted
		}
		r.rest = int(n)
	}
	if len(p) > r.rest {
		p = p[:r.rest]
	}
	n, err := r.r.Read(p)
	r.rest -= n
	if err != nil && (err != io.EOF || r.rest > 0) {
		return n, ErrAborted
	}
	return n, nil
}

// LeseKopf reads one answer line.
func ReadHeader(br *bufio.Reader) (Header, error) {
	line, err := readLine(br, maxHeaderLine)
	if err != nil {
		return Header{}, ErrAborted
	}
	var k Header
	if err := json.Unmarshal(line, &k); err != nil {
		return Header{}, ErrAborted
	}
	return k, nil
}

// leseZeile reads up to '\n' (at most max bytes).
func readLine(br *bufio.Reader, max int) ([]byte, error) {
	var out []byte
	for {
		chunk, err := br.ReadSlice('\n')
		out = append(out, chunk...)
		if len(out) > max {
			return nil, errors.New("line too long")
		}
		if err == nil {
			return out, nil
		}
		if err != bufio.ErrBufferFull {
			return nil, err
		}
	}
}

func writeLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

package webauthn

// A minimal CBOR (RFC 8949) decoder, just enough for attestation objects and
// COSE keys: definite lengths only, no floats, no tags. Maps keep integer and
// text keys. Input is untrusted, so depth, item counts and sizes are capped.

import (
	"encoding/binary"
	"errors"
)

const (
	cborMaxDepth = 8
	cborMaxItems = 64
)

var errCBOR = errors.New("malformed CBOR")

// cborDecode decodes the first item of b and returns it with the number of
// bytes it used. Values: int64, []byte, string, []any, map[any]any, bool, nil.
func cborDecode(b []byte) (any, int, error) {
	d := cborDec{b: b}
	v, err := d.item(0)
	if err != nil {
		return nil, 0, err
	}
	return v, d.pos, nil
}

type cborDec struct {
	b   []byte
	pos int
}

func (d *cborDec) take(n int) ([]byte, error) {
	if n < 0 || d.pos+n > len(d.b) {
		return nil, errCBOR
	}
	s := d.b[d.pos : d.pos+n]
	d.pos += n
	return s, nil
}

// head reads the initial byte and the argument.
func (d *cborDec) head() (major byte, arg uint64, err error) {
	hb, err := d.take(1)
	if err != nil {
		return 0, 0, err
	}
	major, info := hb[0]>>5, hb[0]&0x1f
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info == 24:
		s, err := d.take(1)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(s[0]), nil
	case info == 25:
		s, err := d.take(2)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(binary.BigEndian.Uint16(s)), nil
	case info == 26:
		s, err := d.take(4)
		if err != nil {
			return 0, 0, err
		}
		return major, uint64(binary.BigEndian.Uint32(s)), nil
	case info == 27:
		s, err := d.take(8)
		if err != nil {
			return 0, 0, err
		}
		return major, binary.BigEndian.Uint64(s), nil
	}
	return 0, 0, errCBOR // indefinite lengths and reserved values
}

func (d *cborDec) item(depth int) (any, error) {
	if depth > cborMaxDepth {
		return nil, errCBOR
	}
	// simple values (major 7) have no length argument
	if d.pos < len(d.b) && d.b[d.pos]>>5 == 7 {
		switch d.b[d.pos] {
		case 0xf4:
			d.pos++
			return false, nil
		case 0xf5:
			d.pos++
			return true, nil
		case 0xf6:
			d.pos++
			return nil, nil
		}
		return nil, errCBOR
	}
	major, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > 1<<62 {
			return nil, errCBOR
		}
		return int64(arg), nil
	case 1:
		if arg > 1<<62 {
			return nil, errCBOR
		}
		return -1 - int64(arg), nil
	case 2, 3:
		if arg > uint64(len(d.b)) {
			return nil, errCBOR
		}
		s, err := d.take(int(arg))
		if err != nil {
			return nil, err
		}
		if major == 2 {
			return append([]byte(nil), s...), nil
		}
		return string(s), nil
	case 4:
		if arg > cborMaxItems {
			return nil, errCBOR
		}
		out := make([]any, 0, arg)
		for i := uint64(0); i < arg; i++ {
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		if arg > cborMaxItems {
			return nil, errCBOR
		}
		out := make(map[any]any, arg)
		for i := uint64(0); i < arg; i++ {
			k, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, errCBOR
			}
			if _, dup := out[k]; dup {
				return nil, errCBOR
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out[k] = v
		}
		return out, nil
	}
	return nil, errCBOR // tags (6) and the rest of major 7
}

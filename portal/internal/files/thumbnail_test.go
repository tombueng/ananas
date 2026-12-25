package files

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// zweifarbig: left half red, right half blue
func testImage(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				m.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				m.Set(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	return m
}

func jpegMitSituation(t *testing.T, m image.Image, situation int) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	if situation == 0 {
		return b.Bytes()
	}
	// APP1 with a little-endian TIFF block holding one entry (orientation)
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 0x01, 3, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(tiff[18:], uint16(situation))
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app := append([]byte{0xff, 0xe1, byte((len(seg) + 2) >> 8), byte(len(seg) + 2)}, seg...)
	d := b.Bytes()
	return append(append(append([]byte{}, d[:2]...), app...), d[2:]...)
}

func decode(t *testing.T, d []byte) image.Image {
	m, err := jpeg.Decode(bytes.NewReader(d))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func isRot(c color.Color) bool  { r, _, b, _ := c.RGBA(); return r > 0xc000 && b < 0x4000 }
func isBlue(c color.Color) bool { r, _, b, _ := c.RGBA(); return b > 0xc000 && r < 0x4000 }

func TestThumbnailSizeAndSituation(t *testing.T) {
	// landscape 800×400 → 256×128
	d, err := Thumbnail(jpegMitSituation(t, testImage(800, 400), 0))
	if err != nil {
		t.Fatal(err)
	}
	m := decode(t, d)
	if b := m.Bounds(); b.Dx() != 256 || b.Dy() != 128 {
		t.Fatalf("size %v", b)
	}
	if !isRot(m.At(20, 64)) || !isBlue(m.At(230, 64)) {
		t.Error("colours of the halves")
	}
	// orientation 6: turn 90° clockwise → portrait 128×256, red on top
	d, err = Thumbnail(jpegMitSituation(t, testImage(800, 400), 6))
	if err != nil {
		t.Fatal(err)
	}
	m = decode(t, d)
	if b := m.Bounds(); b.Dx() != 128 || b.Dy() != 256 {
		t.Fatalf("size after turning %v", b)
	}
	if !isRot(m.At(64, 20)) || !isBlue(m.At(64, 230)) {
		t.Error("orientation 6 not applied")
	}
	// small pictures are not scaled up
	d, _ = Thumbnail(jpegMitSituation(t, testImage(40, 30), 0))
	if b := decode(t, d).Bounds(); b.Dx() != 40 || b.Dy() != 30 {
		t.Errorf("small picture %v", b)
	}
}

func TestThumbnailFormats(t *testing.T) {
	var b bytes.Buffer
	png.Encode(&b, testImage(600, 300))
	if _, err := Thumbnail(b.Bytes()); err != nil {
		t.Errorf("png: %v", err)
	}
	b.Reset()
	gif.Encode(&b, testImage(300, 600), nil)
	if d, err := Thumbnail(b.Bytes()); err != nil {
		t.Errorf("gif: %v", err)
	} else if bb := decode(t, d).Bounds(); bb.Dy() != 256 {
		t.Errorf("gif size %v", bb)
	}
	for _, x := range [][]byte{nil, []byte("kein Bild"), []byte("\xff\xd8\xff\xe0 abgeschnitten"), []byte("RIFF\x00\x00\x00\x00WEBP")} {
		if _, err := Thumbnail(x); !errors.Is(err, ErrMiniFormat) {
			t.Errorf("%q: %v", x, err)
		}
	}
	// truncated JPEG
	j := jpegMitSituation(t, testImage(400, 400), 0)
	if _, err := Thumbnail(j[:len(j)/2]); err == nil {
		t.Error("truncated jpeg accepted")
	}
}

func TestThumbnailZuGross(t *testing.T) {
	// a PNG header claiming 20000×20000 pixels: refused before decoding
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 4, 4)))
	d := b.Bytes()
	binary.BigEndian.PutUint32(d[16:], 20000)
	binary.BigEndian.PutUint32(d[20:], 20000)
	binary.BigEndian.PutUint32(d[29:], crc32.ChecksumIEEE(d[12:29]))
	if _, err := Thumbnail(d); !errors.Is(err, ErrMiniGross) {
		t.Errorf("large png: %v", err)
	}
}

func TestMiniFormat(t *testing.T) {
	for e, w := range map[string]bool{".jpg": true, ".png": true, ".webp": true, ".heic": false, ".avif": false, ".svg": false, "": false} {
		if MiniFormat(e) != w {
			t.Errorf("%q", e)
		}
	}
}

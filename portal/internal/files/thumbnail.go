package files

// Thumbnails for the explorer: decodes a picture (JPEG, PNG, GIF, WebP,
// BMP – pure Go, no cgo), turns it upright by its EXIF orientation and
// scales it down to a small JPEG. Decoding is the memory-hungry part, so
// the size is read from the header first and big pictures are refused
// instead of decoded (small devices have little RAM).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// Limits of the source picture, sized for small devices (about 96 MB for the portal):
// JPEG decodes to about 1.5 bytes per pixel, the other formats to 4 to 8.
// GrosseGeraete raises them for machines with plenty of RAM.
var (
	MiniSourceMax      int64 = 12 << 20
	miniPixelJPEG      int64 = 16_000_000
	miniPixelOtherwise int64 = 3_000_000
)

// GrosseGeraete: limits for a machine with several GB of RAM (and a portal
// allowed to use a few hundred MB): JPEG up to 64 MP, other formats 16 MP,
// source files up to 64 MB.
func LargeDevices() {
	MiniSourceMax, miniPixelJPEG, miniPixelOtherwise = 64<<20, 64_000_000, 16_000_000
}

const (
	// MiniSeite is the longer side of a thumbnail in pixels.
	MiniPage    = 256
	miniQuality = 78
)

// Errors of Miniatur: the picture is fine but not shown as a thumbnail.
var (
	ErrMiniFormat = errors.New("picture format not supported")
	ErrMiniGross  = errors.New("picture too large for a thumbnail")
)

// MiniFormat reports whether a file name has an extension Miniatur can read.
func MiniFormat(suffix string) bool {
	switch suffix {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp", ".bmp":
		return true
	}
	return false
}

// Miniatur returns a JPEG of at most MiniSeite pixels on the longer side.
func Thumbnail(data []byte) ([]byte, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMiniFormat, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, ErrMiniFormat
	}
	limit := int64(miniPixelOtherwise)
	if format == "jpeg" {
		limit = miniPixelJPEG
	}
	if int64(cfg.Width)*int64(cfg.Height) > limit {
		return nil, ErrMiniGross
	}
	var img image.Image
	switch format {
	case "jpeg":
		img, err = jpeg.Decode(bytes.NewReader(data))
	case "png":
		img, err = png.Decode(bytes.NewReader(data))
	case "gif":
		// first frame only
		var g *gif.GIF
		if g, err = gif.DecodeAll(bytes.NewReader(data)); err == nil && len(g.Image) > 0 {
			img = g.Image[0]
		} else if err == nil {
			err = ErrMiniFormat
		}
	default:
		img, _, err = image.Decode(bytes.NewReader(data))
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMiniFormat, err)
	}
	klein := shrink(img, MiniPage)
	if format == "jpeg" {
		klein = rotate(klein, exifSituation(data))
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, klein, &jpeg.Options{Quality: miniQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// verkleinere scales img down so that the longer side is at most max (never
// up). Every target pixel is the mean of up to 4×4 evenly spread source
// pixels of its box; transparency is laid over white.
func shrink(src image.Image, max int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if w > max || h > max {
		if w >= h {
			dw, dh = max, (h*max+w/2)/w
		} else {
			dw, dh = (w*max+h/2)/h, max
		}
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		y0, y1 := b.Min.Y+y*h/dh, b.Min.Y+(y+1)*h/dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		ny := min(4, y1-y0)
		for x := 0; x < dw; x++ {
			x0, x1 := b.Min.X+x*w/dw, b.Min.X+(x+1)*w/dw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			nx := min(4, x1-x0)
			var r, g, bl, n uint32
			for j := 0; j < ny; j++ {
				sy := y0 + (2*j+1)*(y1-y0)/(2*ny)
				for i := 0; i < nx; i++ {
					sx := x0 + (2*i+1)*(x1-x0)/(2*nx)
					cr, cg, cb, ca := src.At(sx, sy).RGBA()
					// over white
					r += cr + (0xffff - ca)
					g += cg + (0xffff - ca)
					bl += cb + (0xffff - ca)
					n++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{uint8(r / n >> 8), uint8(g / n >> 8), uint8(bl / n >> 8), 255})
		}
	}
	return dst
}

// exifLage returns the EXIF orientation (1..8) of a JPEG, 1 if absent.
func exifSituation(d []byte) int {
	if len(d) < 4 || d[0] != 0xff || d[1] != 0xd8 {
		return 1
	}
	p := 2
	for p+4 <= len(d) && p < 1<<20 {
		if d[p] != 0xff {
			return 1
		}
		m := d[p+1]
		if m == 0xff {
			p++
			continue
		}
		if m == 0xda || m == 0xd9 { // image data starts
			return 1
		}
		l := int(binary.BigEndian.Uint16(d[p+2:]))
		if l < 2 || p+2+l > len(d) {
			return 1
		}
		if m == 0xe1 && l >= 2+6+8 && string(d[p+4:p+10]) == "Exif\x00\x00" {
			return tiffSituation(d[p+10 : p+2+l])
		}
		p += 2 + l
	}
	return 1
}

func tiffSituation(t []byte) int {
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 1
	}
	n := int(bo.Uint16(t[off:]))
	for i := 0; i < n; i++ {
		e := off + 2 + 12*i
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:]) == 0x0112 {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// drehe applies an EXIF orientation (1 = as is) to a small picture.
func rotate(src *image.RGBA, situation int) *image.RGBA {
	if situation <= 1 || situation > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if situation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var nx, ny int
			switch situation {
			case 2: // mirrored horizontally
				nx, ny = w-1-x, y
			case 3: // 180°
				nx, ny = w-1-x, h-1-y
			case 4: // mirrored vertically
				nx, ny = x, h-1-y
			case 5: // transposed
				nx, ny = y, x
			case 6: // 90° clockwise
				nx, ny = h-1-y, x
			case 7: // transverse
				nx, ny = h-1-y, w-1-x
			case 8: // 90° counter-clockwise
				nx, ny = y, w-1-x
			}
			dst.Set(nx, ny, src.At(x, y))
		}
	}
	return dst
}

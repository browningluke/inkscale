package core

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"os"
)

// isGray reports whether the page at path has no colour at all: stored as
// greyscale, or stored as colour with every pixel exactly neutral (common in
// scans). Such a page is stored 1-channel without losing anything. A single
// off-neutral pixel makes it colour. Formats Go can't read (WebP) count as
// colour.
func isGray(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return false
	}
	return neutral(img)
}

func neutral(img image.Image) bool {
	switch m := img.(type) {
	case *image.Gray, *image.Gray16:
		return true
	case *image.YCbCr: // JPEG: grey iff chroma is exactly 128 everywhere
		for _, c := range [][]uint8{m.Cb, m.Cr} {
			for _, v := range c {
				if v != 128 {
					return false
				}
			}
		}
		return true
	case *image.RGBA:
		return rgb8(m.Pix, m.Rect.Dx(), m.Rect.Dy(), m.Stride)
	case *image.NRGBA:
		return rgb8(m.Pix, m.Rect.Dx(), m.Rect.Dy(), m.Stride)
	case *image.Paletted: // only the colours in use matter, but checking all is close enough
		for _, c := range m.Palette {
			if !neutralColor(c) {
				return false
			}
		}
		return true
	}
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if !neutralColor(img.At(x, y)) {
				return false
			}
		}
	}
	return true
}

// rgb8 checks R == G == B for every pixel of 4-byte RGBA rows.
func rgb8(pix []uint8, w, h, stride int) bool {
	for y := range h {
		row := pix[y*stride : y*stride+4*w]
		for i := 0; i < len(row); i += 4 {
			if row[i] != row[i+1] || row[i+1] != row[i+2] {
				return false
			}
		}
	}
	return true
}

func neutralColor(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return r == g && g == b
}

// lumaOnlyDQT drops the chroma quantization table that Go's encoder writes even
// into a greyscale JPEG. Nothing uses it, but libjxl refuses such files for
// lossless JPEG recompression (cjxl --lossless_jpeg=1, as mangathr convert
// runs it). The scan data is untouched, so the pixels are identical.
func lumaOnlyDQT(b []byte) ([]byte, error) {
	bad := errors.New("unexpected JPEG layout")
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return nil, bad
	}
	out := append([]byte(nil), b[:2]...)
	for i := 2; ; {
		if i+4 > len(b) || b[i] != 0xFF {
			return nil, bad
		}
		marker := b[i+1]
		if marker == 0xDA { // start of scan: the rest is copied as-is
			return append(out, b[i:]...), nil
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			return nil, bad
		}
		seg := b[i+4 : i+2+n]
		if marker == 0xDB {
			var keep []byte
			for j := 0; j < len(seg); {
				size := 1 + 64*(1+int(seg[j]>>4)) // 8- or 16-bit entries
				if j+size > len(seg) {
					return nil, bad
				}
				if seg[j]&0x0F == 0 { // table 0: luma
					keep = append(keep, seg[j:j+size]...)
				}
				j += size
			}
			seg = keep
		}
		out = append(out, 0xFF, marker)
		out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
		out = append(out, seg...)
		i += 2 + n
	}
}

package core

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestNeutral(t *testing.T) {
	ycc := func(off bool) image.Image {
		m := image.NewYCbCr(image.Rect(0, 0, 4, 4), image.YCbCrSubsampleRatio420)
		for i := range m.Cb {
			m.Cb[i], m.Cr[i] = 128, 128
		}
		if off {
			m.Cr[len(m.Cr)-1] = 129
		}
		return m
	}
	rgba := func(c color.RGBA) image.Image {
		m := image.NewRGBA(image.Rect(0, 0, 4, 4))
		for i := range m.Pix {
			m.Pix[i] = 90
		}
		m.SetRGBA(3, 3, c)
		return m
	}
	for name, c := range map[string]struct {
		img  image.Image
		want bool
	}{
		"gray":              {image.NewGray(image.Rect(0, 0, 2, 2)), true},
		"ycbcr neutral":     {ycc(false), true},
		"ycbcr one off":     {ycc(true), false}, // a single chroma step is colour: nothing may be lost
		"rgba neutral":      {rgba(color.RGBA{7, 7, 7, 255}), true},
		"rgba one pixel":    {rgba(color.RGBA{7, 7, 8, 255}), false},
		"rgba sub-image":    {rgba(color.RGBA{1, 2, 3, 255}).(*image.RGBA).SubImage(image.Rect(0, 0, 2, 2)), true}, // stride ≠ width
		"paletted colour":   {image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black, color.RGBA{255, 0, 0, 255}}), false},
		"generic (CMYK) ok": {image.NewCMYK(image.Rect(0, 0, 2, 2)), true},
	} {
		if got := neutral(c.img); got != c.want {
			t.Errorf("%s: neutral = %v, want %v", name, got, c.want)
		}
	}
}

// A greyscale page keeps exactly its pixels and loses the unused chroma table.
func TestLumaOnlyDQT(t *testing.T) {
	src := image.NewGray(image.Rect(0, 0, 33, 17))
	for i := range src.Pix {
		src.Pix[i] = uint8(i * 7)
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, src, &jpeg.Options{Quality: 80})
	out, err := lumaOnlyDQT(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(buf.Bytes(), []byte{0xFF, 0xDB, 0x00, 0x84}) != 1 || !bytes.Contains(out, []byte{0xFF, 0xDB, 0x00, 0x43, 0x00}) {
		t.Fatalf("DQT not reduced to one table")
	}
	a, _ := jpeg.Decode(bytes.NewReader(buf.Bytes()))
	b, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.(*image.Gray).Pix, b.(*image.Gray).Pix) {
		t.Fatal("pixels changed")
	}
	if _, err := lumaOnlyDQT([]byte("not a jpeg")); err == nil {
		t.Fatal("garbage accepted")
	}
}

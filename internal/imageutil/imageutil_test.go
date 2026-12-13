package imageutil

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func pngOf(w, h int, fill func(x, y int) color.NRGBA) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, fill(x, y))
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func TestFitAndEncode(t *testing.T) {
	// A wide logo with a transparent background and a red mark in the middle.
	data := pngOf(2000, 1000, func(x, y int) color.NRGBA {
		if x > 900 && x < 1100 && y > 400 && y < 600 {
			return color.NRGBA{200, 0, 0, 255}
		}
		return color.NRGBA{}
	})
	img, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	small := Fit(img, 400, 400)
	if b := small.Bounds(); b.Dx() != 400 || b.Dy() != 200 {
		t.Fatalf("fitted to %v", b)
	}
	if Opaque(small) {
		t.Fatal("transparency was lost")
	}
	if c := small.RGBAAt(200, 100); c.R < 190 || c.A != 255 {
		t.Fatalf("the middle should stay red: %v", c)
	}
	if c := small.RGBAAt(5, 5); c.A != 0 {
		t.Fatalf("the corner should stay clear: %v", c)
	}
	// Tall pictures fit the height; small ones are never enlarged.
	if b := Fit(img, 400, 100).Bounds(); b.Dx() != 200 || b.Dy() != 100 {
		t.Fatalf("fit to height: %v", b)
	}
	if b := Fit(Fit(img, 50, 50), 400, 400).Bounds(); b.Dx() != 50 {
		t.Fatalf("enlarged: %v", b)
	}
	if out, err := Decode(PNG(small)); err != nil || out.Bounds().Dx() != 400 {
		t.Fatalf("PNG round trip: %v", err)
	}
	if out, err := Decode(JPEG(small, 85)); err != nil || out.Bounds().Dx() != 400 {
		t.Fatalf("JPEG round trip: %v", err)
	}
}

func TestDecodeRefusesBadAndHugeFiles(t *testing.T) {
	if _, err := Decode([]byte("<svg/>")); err != ErrNotImage {
		t.Fatalf("not an image: %v", err)
	}
	// A tiny PNG whose header claims 60000 × 60000 pixels: refused before
	// anything is decoded.
	data := pngOf(1, 1, func(x, y int) color.NRGBA { return color.NRGBA{A: 255} })
	binary.BigEndian.PutUint32(data[16:], 60000)
	binary.BigEndian.PutUint32(data[20:], 60000)
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	if _, err := Decode(data); err != ErrTooLarge {
		t.Fatalf("huge picture: %v", err)
	}
}

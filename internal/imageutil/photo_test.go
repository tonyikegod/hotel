package imageutil

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// corners is a 4×2 picture: red top-left, green top-right, blue bottom-left,
// white bottom-right.
func corners() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 4, 2))
	for y := 0; y < 2; y++ {
		for x := 0; x < 4; x++ {
			c := map[[2]int]color.RGBA{{0, 0}: {255, 0, 0, 255}, {1, 0}: {255, 0, 0, 255}, {2, 0}: {0, 255, 0, 255}, {3, 0}: {0, 255, 0, 255},
				{0, 1}: {0, 0, 255, 255}, {1, 1}: {0, 0, 255, 255}, {2, 1}: {255, 255, 255, 255}, {3, 1}: {255, 255, 255, 255}}[[2]int{x, y}]
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func TestOrient(t *testing.T) {
	red, green, blue, white := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}, color.RGBA{0, 0, 255, 255}, color.RGBA{255, 255, 255, 255}
	for _, c := range []struct {
		o          int
		w, h       int
		tl, tr, bl color.RGBA
	}{
		{1, 4, 2, red, green, blue},
		{3, 4, 2, white, blue, green},
		{6, 2, 4, blue, red, white}, // stored turned left: turn right to fix
		{8, 2, 4, green, white, red},
		{2, 4, 2, green, red, white},
	} {
		img := Orient(corners(), c.o)
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		if w != c.w || h != c.h || img.RGBAAt(0, 0) != c.tl || img.RGBAAt(w-1, 0) != c.tr || img.RGBAAt(0, h-1) != c.bl {
			t.Errorf("orientation %d: %dx%d tl %v tr %v bl %v", c.o, w, h, img.RGBAAt(0, 0), img.RGBAAt(w-1, 0), img.RGBAAt(0, h-1))
		}
	}
}

// withOrientation adds an EXIF block saying "turned" to a JPEG.
func withOrientation(jpg []byte, o uint16) []byte {
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(o), 0, 0, 0, 0, 0, 0, 0, 0}
	seg := append([]byte("Exif\x00\x00"), tiff...)
	app1 := []byte{0xFF, 0xE1, 0, 0}
	binary.BigEndian.PutUint16(app1[2:], uint16(len(seg)+2))
	out := append([]byte{0xFF, 0xD8}, app1...)
	out = append(out, seg...)
	return append(out, jpg[2:]...)
}

func TestPhotoIsUprightAndSmall(t *testing.T) {
	// A phone photo stored landscape (4000×3000) with "turn right" in EXIF.
	img := image.NewRGBA(image.Rect(0, 0, 4000, 3000))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70})
	data := withOrientation(buf.Bytes(), 6)
	if o := Orientation(data); o != 6 {
		t.Fatalf("orientation read as %d", o)
	}
	p, err := Photo(data, 1600, 800, 400)
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 3 || p[0].Width != 1200 || p[0].Height != 1600 || p[1].Width != 600 || p[1].Height != 800 || p[2].Width != 300 || p[2].Height != 400 {
		t.Fatalf("sizes %+v", p)
	}
	for _, s := range p {
		if Orientation(s.JPEG) != 1 || bytes.Contains(s.JPEG, []byte("Exif")) {
			t.Fatal("camera data kept in the saved photo")
		}
	}
	if len(p[2].JPEG) > 60<<10 || len(p[0].JPEG) > 600<<10 {
		t.Fatalf("too big: %d and %d bytes", len(p[0].JPEG), len(p[2].JPEG))
	}
	if Orientation([]byte("not a jpeg")) != 1 || Orientation([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0xFF, 0xFF}) != 1 {
		t.Fatal("bad data should read as upright")
	}
}

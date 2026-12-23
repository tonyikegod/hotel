package imageutil

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

// scene draws a picture with soft shapes, enough like a photo for the
// fingerprint; kind picks one of several different scenes.
func scene(w, h, kind int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)/float64(w), float64(y)/float64(h)
			v := 128 + 100*math.Sin(fx*float64(3+kind)*2.1+float64(kind))*math.Cos(fy*float64(2+kind*2)+float64(kind)*0.7)
			img.Set(x, y, color.RGBA{uint8(v), uint8(255 - v), uint8(fx * 255), 255})
		}
	}
	return img
}

func jpg(img image.Image, q int) []byte {
	var b bytes.Buffer
	jpeg.Encode(&b, img, &jpeg.Options{Quality: q})
	return b.Bytes()
}

func TestSamePicture(t *testing.T) {
	print := func(data []byte) uint64 {
		t.Helper()
		s, err := Photo(data, 1600, 400)
		if err != nil {
			t.Fatal(err)
		}
		if s[0].Print == 0 {
			t.Fatal("no fingerprint")
		}
		return s[0].Print
	}
	orig := print(jpg(scene(2400, 1600, 1), 92))
	var p bytes.Buffer
	png.Encode(&p, scene(900, 600, 1))
	for name, copy := range map[string][]byte{
		"smaller, lower quality": jpg(scene(1200, 800, 1), 55),
		"as PNG":                 p.Bytes(),
		"tiny":                   jpg(scene(300, 200, 1), 40),
	} {
		if !SamePicture(orig, print(copy)) {
			t.Errorf("%s: not seen as the same picture", name)
		}
	}
	for k := 2; k < 6; k++ {
		if other := print(jpg(scene(2400, 1600, k), 92)); SamePicture(orig, other) {
			t.Errorf("scene %d taken for scene 1", k)
		}
	}
	if SamePicture(0, 0) || SamePicture(orig, 0) {
		t.Error("an unknown fingerprint matches nothing")
	}
}

package imageutil

import (
	"image"
	"image/color"
	"math/bits"
	"testing"
)

func TestSeen(t *testing.T) {
	big := image.NewRGBA(image.Rect(0, 0, 400, 300)) // blocks of light and shade, with grain
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			v := uint8(40 + (x/45*37+y/38*71)%170 + (x*y)%23)
			big.SetRGBA(x, y, color.RGBA{v, uint8(int(v) * 3 / 4), uint8(255 - int(v)/2), 255})
		}
	}
	print, graphic := Seen(big)
	if print == 0 || graphic {
		t.Errorf("a photo: %x %v", print, graphic)
	}
	// Smaller and at another quality, it is still the same picture.
	again, err := Decode(JPEG(Fit(big, 300, 225), 60))
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := Seen(again); bits.OnesCount64(p^print) > 4 {
		t.Errorf("the copy looks different: %x and %x", p, print)
	}
	logo := image.NewRGBA(image.Rect(0, 0, 400, 300))
	for y := 0; y < 300; y++ {
		for x := 0; x < 400; x++ {
			c := color.RGBA{255, 255, 255, 255}
			if x > 120 && x < 260 && y > 90 && y < 200 {
				c = color.RGBA{20, 60, 180, 255}
			}
			logo.SetRGBA(x, y, c)
		}
	}
	if _, graphic := Seen(logo); !graphic {
		t.Error("a logo on white must be noticed")
	}
	if p, g := Seen(image.NewRGBA(image.Rect(0, 0, 3, 3))); p != 0 || g {
		t.Error("too small to say anything")
	}
}

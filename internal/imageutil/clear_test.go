package imageutil

import (
	"image"
	"image/color"
	"testing"
)

func TestLook(t *testing.T) {
	plain, sharp, soft := image.NewRGBA(image.Rect(0, 0, 200, 150)), image.NewRGBA(image.Rect(0, 0, 200, 150)), image.NewRGBA(image.Rect(0, 0, 200, 150))
	for y := range 150 {
		for x := range 200 {
			plain.Set(x, y, color.Gray{200})
			v := uint8(40)
			if (x/10+y/10)%2 == 0 {
				v = 210
			}
			sharp.Set(x, y, color.Gray{v})
			soft.Set(x, y, color.Gray{uint8(x + y/3)}) // a slow fade, nothing to make out
		}
	}
	for name, c := range map[string]struct {
		img          image.Image
		blank, clear bool
	}{"plain": {plain, true, false}, "sharp": {sharp, false, true}, "soft": {soft, false, false}} {
		if b, k := Look(c.img); b != c.blank || k != c.clear {
			t.Errorf("%s: blank %v, clear %v", name, b, k)
		}
	}
}

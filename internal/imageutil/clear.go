package imageutil

import "image"

// Look says two things about a picture, for people deciding whether to show
// it. blank: one colour all over, as "no photo" pictures often are. clear:
// edges sharp enough to make out a room. Best judged at about 400 pixels.
func Look(img image.Image) (blank, clear bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 3 || h < 3 {
		return true, false
	}
	grey := make([]float64, w*h)
	var sum, squares float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			v := (.299*float64(r) + .587*float64(g) + .114*float64(bl)) / 257
			grey[y*w+x] = v
			sum += v
			squares += v * v
		}
	}
	n := float64(w * h)
	if squares/n-(sum/n)*(sum/n) < 9 { // under 3 grey levels of variation
		return true, false
	}
	var ls, lq, m float64
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			v := grey[i-1] + grey[i+1] + grey[i-w] + grey[i+w] - 4*grey[i]
			ls += v
			lq += v * v
			m++
		}
	}
	return false, lq/m-(ls/m)*(ls/m) >= 40
}

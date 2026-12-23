package imageutil

import (
	"image"
	"math/bits"
)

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

// Seen is what a machine can tell about a picture without knowing what it is
// of. print is, nearly always, the same for two copies of one picture, also
// when one was saved smaller or at another quality; 0 says nothing. graphic:
// most of it is a few flat colours, as in a logo, a notice or a drawing; photos
// of real places hardly ever are.
func Seen(img image.Image) (print uint64, graphic bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 9 || h < 8 {
		return 0, false
	}
	// The mean of each of 9 by 8 fields; a bit says whether a field is
	// brighter than the one to its right.
	var sum [72]float64
	var n [72]float64
	flat := map[uint32]int{}
	total := 0
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*8/h)*9 + x*9/w
			sum[i] += .299*float64(r) + .587*float64(g) + .114*float64(bl)
			n[i]++
			flat[r>>12<<8|g>>12<<4|bl>>12]++
			total++
		}
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			i := y*9 + x
			print <<= 1
			if sum[i]/n[i] > sum[i+1]/n[i+1]+1000 { // not for a difference nobody sees
				print |= 1
			}
		}
	}
	var top [4]int
	for _, c := range flat {
		for i := range top {
			if c > top[i] {
				copy(top[i+1:], top[i:])
				top[i] = c
				break
			}
		}
	}
	return print, (top[0]+top[1]+top[2]+top[3])*100 >= total*82
}

// SamePicture says whether two fingerprints from Seen are of one picture:
// the same photo sent twice, also when one copy was made smaller, saved
// again at another quality or sent as PNG (T123). Two different photos,
// even of the same room, differ in far more of the 64 bits.
func SamePicture(a, b uint64) bool {
	return a != 0 && b != 0 && bits.OnesCount64(a^b) <= 5
}

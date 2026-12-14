package imageutil

import (
	"bytes"
	"image"
	"image/jpeg"
)

// Picking the JPEG quality for each photo.
//
// One fixed quality wastes bytes: a plain wall or a sky looks perfect at a
// low quality, while a patterned bedspread needs a higher one. So each size
// of each photo is encoded at a few qualities, decoded again and compared
// with the picture it came from using SSIM (structural similarity, the
// usual measure of how alike two pictures look to people). The smallest
// file that still scores at least the target is kept. This is the method
// used by tools such as jpeg-recompress, done with the standard library.

// MinQuality is the lowest quality tried: below it, JPEG blocks start to
// show on any photo.
const MinQuality = 55

// BestJPEG encodes img at the lowest quality in [MinQuality, maxQ] whose
// result scores at least target, found by binary search (about 5 encodes).
// If even maxQ falls short, maxQ is used, so a photo is never bigger than
// one saved at maxQ. It also returns the quality chosen.
func BestJPEG(img *image.RGBA, target float64, maxQ int) ([]byte, int) {
	img = onWhite(img) // compare with what is saved, not with see-through pixels
	ref := luma(img)
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	lo, hi := MinQuality, maxQ
	var best []byte
	bestQ := 0
	for lo <= hi {
		q := (lo + hi) / 2
		data := JPEG(img, q)
		if ssimJPEG(ref, w, h, data) >= target {
			best, bestQ = data, q
			hi = q - 1
		} else {
			lo = q + 1
		}
	}
	if best == nil {
		return JPEG(img, maxQ), maxQ
	}
	return best, bestQ
}

// luma is the brightness of each pixel, the same formula the JPEG encoder
// uses, so a perfect encode would score exactly 1.
func luma(img *image.RGBA) []uint8 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	y := make([]uint8, w*h)
	for row := 0; row < h; row++ {
		p := img.Pix[row*img.Stride : row*img.Stride+w*4]
		for x := 0; x < w; x++ {
			r, g, bl := int32(p[x*4]), int32(p[x*4+1]), int32(p[x*4+2])
			y[row*w+x] = uint8((19595*r + 38470*g + 7471*bl + 1<<15) >> 16)
		}
	}
	return y
}

func ssimJPEG(ref []uint8, w, h int, data []byte) float64 {
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	var got []uint8
	switch m := img.(type) {
	case *image.YCbCr:
		got = make([]uint8, w*h)
		for row := 0; row < h; row++ {
			copy(got[row*w:(row+1)*w], m.Y[row*m.YStride:row*m.YStride+w])
		}
	case *image.Gray:
		got = make([]uint8, w*h)
		for row := 0; row < h; row++ {
			copy(got[row*w:(row+1)*w], m.Pix[row*m.Stride:row*m.Stride+w])
		}
	default:
		return 0
	}
	return SSIM(ref, got, w, h)
}

// SSIM compares two brightness planes of the same size in 8×8 windows
// that overlap by half, and returns the mean score (1 means identical).
func SSIM(a, b []uint8, w, h int) float64 {
	const win, step = 8, 4
	const c1, c2 = (0.01 * 255) * (0.01 * 255), (0.03 * 255) * (0.03 * 255)
	if w < win || h < win {
		same := 0
		for i := range a {
			if a[i] == b[i] {
				same++
			}
		}
		return float64(same) / float64(max(1, len(a)))
	}
	var sum float64
	n := 0
	for y0 := 0; y0+win <= h; y0 += step {
		for x0 := 0; x0+win <= w; x0 += step {
			var sa, sb, saa, sbb, sab float64
			for y := y0; y < y0+win; y++ {
				ra, rb := a[y*w+x0:y*w+x0+win], b[y*w+x0:y*w+x0+win]
				for i := 0; i < win; i++ {
					va, vb := float64(ra[i]), float64(rb[i])
					sa += va
					sb += vb
					saa += va * va
					sbb += vb * vb
					sab += va * vb
				}
			}
			const k = win * win
			ma, mb := sa/k, sb/k
			va, vb, cov := saa/k-ma*ma, sbb/k-mb*mb, sab/k-ma*mb
			sum += ((2*ma*mb + c1) * (2*cov + c2)) / ((ma*ma + mb*mb + c1) * (va + vb + c2))
			n++
		}
	}
	return sum / float64(n)
}

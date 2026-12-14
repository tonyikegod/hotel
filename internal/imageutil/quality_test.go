package imageutil

import (
	"image"
	"math/rand"
	"testing"
)

// photoLike is a picture with smooth areas (a wall, a sky) and a busy,
// noisy patch (a patterned bedspread), like a real room photo.
func photoLike(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(1))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			o := y*img.Stride + x*4
			v := uint8(80 + 100*x/w)
			if x > w/2 && y > h/2 {
				v = uint8(r.Intn(256))
			}
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = v, uint8(60+y*120/h), 200-v/2, 255
		}
	}
	return img
}

func TestSSIM(t *testing.T) {
	img := photoLike(64, 48)
	a := luma(img)
	if s := SSIM(a, a, 64, 48); s < 0.99999 {
		t.Fatalf("a picture compared with itself scores %v, want 1", s)
	}
	b := append([]uint8(nil), a...)
	for i := range b {
		b[i] = 255 - b[i]
	}
	if s := SSIM(a, b, 64, 48); s > 0.5 {
		t.Fatalf("a picture and its negative score %v, want low", s)
	}
}

func TestBestJPEGPicksTheSmallestThatLooksTheSame(t *testing.T) {
	img := photoLike(400, 300)
	ref := luma(img)
	data, q := BestJPEG(img, 0.98, 80)
	if q < MinQuality || q > 80 {
		t.Fatalf("quality %d outside %d–80", q, MinQuality)
	}
	if s := ssimJPEG(ref, 400, 300, data); q < 80 && s < 0.98 {
		t.Fatalf("chose quality %d scoring %.4f, below the 0.98 target", q, s)
	}
	if q > MinQuality {
		if s := ssimJPEG(ref, 400, 300, JPEG(img, q-1)); s >= 0.98 {
			t.Fatalf("quality %d also meets the target (%.4f), so %d isn't the smallest", q-1, s, q)
		}
	}
	if len(data) > len(JPEG(img, 80)) {
		t.Fatal("never bigger than the highest quality allowed")
	}

	// A plain picture needs little: the lowest quality is enough.
	flat := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for i := range flat.Pix {
		flat.Pix[i] = 200
	}
	if _, q := BestJPEG(flat, 0.985, 80); q != MinQuality {
		t.Fatalf("a plain wall got quality %d, want %d", q, MinQuality)
	}
	// An impossible target falls back to the highest quality allowed.
	if _, q := BestJPEG(img, 1.1, 80); q != 80 {
		t.Fatalf("unreachable target gave quality %d, want 80", q)
	}
}

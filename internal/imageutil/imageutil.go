// Package imageutil checks and shrinks uploaded images (logos, photos) using
// only the standard library (rule 12).
package imageutil

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // decoders: GIF, JPEG and PNG uploads are accepted
	"image/jpeg"
	"image/png"
)

// Limits on what is decoded at all, so a small file that claims to be a huge
// image can't use up the server's memory.
const (
	MaxSide   = 12000
	MaxPixels = 50_000_000
)

var (
	ErrNotImage = errors.New("that file isn't a JPEG, PNG or GIF picture")
	ErrTooLarge = errors.New("that picture is too large; use one under 50 megapixels")
)

// Decode reads an image after checking its size from the header alone.
func Decode(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrNotImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxSide || cfg.Height > MaxSide || cfg.Width*cfg.Height > MaxPixels {
		return nil, ErrTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrNotImage
	}
	return img, nil
}

// Fit shrinks img to fit within maxW × maxH, keeping its shape. It never
// enlarges. Each new pixel is the average of the pixels it covers, done on
// premultiplied colour so transparent edges don't darken.
func Fit(img image.Image, maxW, maxH int) *image.RGBA {
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if dw > maxW {
		dw, dh = maxW, max(1, sh*maxW/sw)
	}
	if dh > maxH {
		dw, dh = max(1, dw*maxH/dh), maxH
	}
	src := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)
	if dw == sw && dh == sh {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for dy := 0; dy < dh; dy++ {
		y0, y1 := dy*sh/dh, max((dy+1)*sh/dh, dy*sh/dh+1)
		for dx := 0; dx < dw; dx++ {
			x0, x1 := dx*sw/dw, max((dx+1)*sw/dw, dx*sw/dw+1)
			var r, g, bl, a, n uint64
			for y := y0; y < y1; y++ {
				row := src.Pix[y*src.Stride+x0*4 : y*src.Stride+x1*4]
				for i := 0; i < len(row); i += 4 {
					r += uint64(row[i])
					g += uint64(row[i+1])
					bl += uint64(row[i+2])
					a += uint64(row[i+3])
					n++
				}
			}
			o := dy*dst.Stride + dx*4
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = uint8(r/n), uint8(g/n), uint8(bl/n), uint8(a/n)
		}
	}
	return dst
}

// Opaque reports whether every pixel is fully opaque.
func Opaque(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0xff {
			return false
		}
	}
	return true
}

// JPEG encodes an opaque image. Any transparency is laid on white first.
func JPEG(img *image.RGBA, quality int) []byte {
	var buf bytes.Buffer
	jpeg.Encode(&buf, onWhite(img), &jpeg.Options{Quality: quality})
	return buf.Bytes()
}

// onWhite lays any transparency on white; an opaque image comes back as is.
func onWhite(img *image.RGBA) *image.RGBA {
	if Opaque(img) {
		return img
	}
	white := image.NewRGBA(img.Bounds())
	draw.Draw(white, white.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(white, white.Bounds(), img, img.Bounds().Min, draw.Over)
	return white
}

// PNG encodes an image, keeping transparency, as small as the standard
// encoder can.
func PNG(img *image.RGBA) []byte {
	var buf bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&buf, img)
	return buf.Bytes()
}

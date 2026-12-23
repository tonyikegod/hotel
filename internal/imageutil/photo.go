package imageutil

import (
	"encoding/binary"
	"image"
)

// Orientation reads the EXIF orientation of a JPEG: 1 means upright, 2–8
// mean the camera stored it flipped or turned (phones do this all the time).
// Anything unreadable counts as 1.
func Orientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xD9 || marker == 0xDA { // end of image, start of scan
			return 1
		}
		size := int(binary.BigEndian.Uint16(data[i+2:]))
		if size < 2 || i+2+size > len(data) {
			return 1
		}
		if seg := data[i+4 : i+2+size]; marker == 0xE1 && len(seg) > 14 && string(seg[:6]) == "Exif\x00\x00" {
			return exifOrientation(seg[6:])
		}
		i += 2 + size
	}
	return 1
}

func exifOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	off := int(bo.Uint32(t[4:]))
	if off < 8 || off+2 > len(t) {
		return 1
	}
	n := int(bo.Uint16(t[off:]))
	for k := 0; k < n; k++ {
		e := off + 2 + k*12
		if e+12 > len(t) {
			return 1
		}
		if bo.Uint16(t[e:]) == 0x0112 { // Orientation
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// Orient turns an image upright for its EXIF orientation.
func Orient(src *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return src
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch o {
			case 2:
				sx, sy = w-1-x, y
			case 3:
				sx, sy = w-1-x, h-1-y
			case 4:
				sx, sy = x, h-1-y
			case 5:
				sx, sy = y, x
			case 6: // turn 90° clockwise
				sx, sy = y, h-1-x
			case 7:
				sx, sy = w-1-y, h-1-x
			case 8: // turn 90° anticlockwise
				sx, sy = w-1-y, x
			}
			copy(dst.Pix[y*dst.Stride+x*4:y*dst.Stride+x*4+4], src.Pix[sy*src.Stride+sx*4:sy*src.Stride+sx*4+4])
		}
	}
	return dst
}

// Sized is one saved size of a photo.
type Sized struct {
	JPEG          []byte
	Quality       int // the JPEG quality BestJPEG chose
	Width, Height int
	Print         uint64 // the picture's fingerprint (Seen), on the first size only
}

// sizeLook gives, for a size, how alike (SSIM) the saved photo must be to
// the resized picture, and the highest quality allowed. Smaller sizes pack
// more detail into each pixel, so the same quality scores lower on them
// without looking worse. The highest quality is what every photo used
// before (80, and 72 for thumbnails), so no photo comes out bigger than it
// used to; most come out a quarter to a third smaller.
func sizeLook(box int) (float64, int) {
	switch {
	case box > 800:
		return 0.985, 80
	case box > 400:
		return 0.98, 80
	default:
		return 0.97, 72
	}
}

// Photo prepares an uploaded photo: upright, then shrunk to fit each of the
// given boxes (largest first) and saved as JPEG at the smallest quality
// that still looks the same (BestJPEG). Re-encoding drops all camera
// data, including any GPS position.
func Photo(data []byte, boxes ...int) ([]Sized, error) {
	img, err := Decode(data)
	if err != nil {
		return nil, err
	}
	o := Orientation(data)
	var out []Sized
	var prev *image.RGBA
	for i, box := range boxes {
		var cur *image.RGBA
		if i == 0 {
			cur = Orient(Fit(img, box, box), o)
			img = nil // let the full-size picture go before the smaller sizes
		} else {
			cur = Fit(prev, box, box)
		}
		look, maxQ := sizeLook(box)
		data, q := BestJPEG(cur, look, maxQ)
		out = append(out, Sized{JPEG: data, Quality: q, Width: cur.Bounds().Dx(), Height: cur.Bounds().Dy()})
		prev = cur
	}
	if prev != nil { // from the smallest size: quick, and the same for any size
		out[0].Print, _ = Seen(prev)
	}
	return out, nil
}

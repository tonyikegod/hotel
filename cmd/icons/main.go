// Command icons draws the ghms.ng logo in every size the pages use.
// Run go run ./cmd/icons from the project root after changing it here.
//
// The mark is a G with a lit doorway inside it, on a 512 × 512 square: a ring
// open at the upper right, and a bar from the ring's right side to the door.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

const (
	mid    = 256.0 // the centre of the square and the ring
	ring   = 144.0 // from there to the middle of the G's line
	half   = 28.0  // half the width of that line
	mouth  = 36.5  // degrees above the bar where the G begins
	door   = 44.0  // half the door's width
	floor  = 330.0
	corner = 116.0 // of the square
)

type rgb [3]float64

var (
	night = rgb{18, 39, 90}
	brass = rgb{240, 182, 74}
	white = rgb{255, 255, 255}
)

func (c rgb) hex() string { return fmt.Sprintf("#%02x%02x%02x", int(c[0]), int(c[1]), int(c[2])) }

// tip is where the G's line begins.
func tip() (x, y float64) {
	a := mouth * math.Pi / 180
	return mid + ring*math.Cos(a), mid - ring*math.Sin(a)
}

// inG says whether a point is on the G.
func inG(x, y float64) bool {
	tx, ty := tip()
	if math.Hypot(x-tx, y-ty) <= half || math.Hypot(x-mid-ring, y-mid) <= half {
		return true // its round ends
	}
	if math.Abs(y-mid) <= half && x >= mid+door && x <= mid+ring {
		return true // the bar
	}
	up := math.Atan2(mid-y, x-mid) * 180 / math.Pi
	return math.Abs(math.Hypot(x-mid, y-mid)-ring) <= half && (up <= 0 || up >= mouth)
}

// inDoor says whether a point is in the arched door.
func inDoor(x, y float64) bool {
	return y <= floor && math.Abs(x-mid) <= door && (y >= mid || math.Hypot(x-mid, y-mid) <= door)
}

// rounded says whether a point is in the square with round corners.
func rounded(x, y float64) bool {
	dx, dy := max(math.Abs(x-mid)-(mid-corner), 0), max(math.Abs(y-mid)-(mid-corner), 0)
	return math.Hypot(dx, dy) <= corner
}

// at is the colour of a point. bleed fills the whole square, for phones that
// cut their own shape, and draws the mark smaller so that none of it is cut.
func at(x, y float64, bleed bool) (rgb, bool) {
	if bleed {
		x, y = mid+(x-mid)/.9, mid+(y-mid)/.9
	} else if !rounded(x, y) {
		return night, false
	}
	switch {
	case inDoor(x, y):
		return brass, true
	case inG(x, y):
		return white, true
	}
	return night, true
}

func draw(size int, bleed bool) []byte {
	const n = 8 // samples a side for each pixel
	im := image.NewNRGBA(image.Rect(0, 0, size, size))
	step := 512 / float64(size*n)
	for py := range size {
		for px := range size {
			var sum rgb
			in := 0.0
			for i := range n * n {
				c, ok := at((float64(px*n+i%n)+.5)*step, (float64(py*n+i/n)+.5)*step, bleed)
				if ok {
					in++
					for k := range sum {
						sum[k] += c[k]
					}
				}
			}
			if in > 0 {
				im.SetNRGBA(px, py, color.NRGBA{uint8(sum[0]/in + .5), uint8(sum[1]/in + .5), uint8(sum[2]/in + .5), uint8(255*in/(n*n) + .5)})
			}
		}
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, im); err != nil {
		panic(err)
	}
	return b.Bytes()
}

// svg is the same drawing in lines, sharp at any size.
func svg() []byte {
	x, y := tip()
	return []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" rx="%g" fill="%s"/>`+
		`<path d="M%.1f %.1fA%g %g 0 1 0 %g %gH%g" fill="none" stroke="#fff" stroke-width="%g" stroke-linecap="round" stroke-linejoin="round"/>`+
		`<path d="M%g %gV%ga%g %g 0 0 1 %g 0V%gz" fill="%s"/></svg>`+"\n",
		corner, night.hex(), x, y, ring, ring, mid+ring, mid, mid+door, 2*half, mid-door, floor, mid, door, door, 2*door, floor, brass.hex()))
}

// ico is a Windows icon: the drawing in the sizes Windows asks for, each as
// plain points, so that the file is the same whichever Go draws it.
func ico(sizes ...int) []byte {
	var head, body bytes.Buffer
	put := func(b *bytes.Buffer, v ...any) {
		for _, x := range v {
			binary.Write(b, binary.LittleEndian, x)
		}
	}
	put(&head, uint16(0), uint16(1), uint16(len(sizes)))
	for _, n := range sizes {
		im, err := png.Decode(bytes.NewReader(draw(n, false)))
		if err != nil {
			panic(err)
		}
		mask := (n + 31) / 32 * 4 * n
		put(&head, uint8(n), uint8(n), uint16(0), uint16(1), uint16(32), uint32(40+4*n*n+mask), uint32(6+16*len(sizes)+body.Len())) // 256 is written 0
		put(&body, uint32(40), int32(n), int32(2*n), uint16(1), uint16(32), uint32(0), uint32(0), int32(0), int32(0), uint32(0), uint32(0))
		for y := n - 1; y >= 0; y-- {
			for x := range n {
				c := color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA)
				body.Write([]byte{c.B, c.G, c.R, c.A})
			}
		}
		body.Write(make([]byte, mask))
	}
	return append(head.Bytes(), body.Bytes()...)
}

// bmp is a picture for the Windows setup program: the mark, side wide, with
// its middle at (x, y) on a plain ground.
func bmp(wide, high, side int, x, y int, ground rgb, bleed bool) []byte {
	mark, err := png.Decode(bytes.NewReader(draw(side, bleed)))
	if err != nil {
		panic(err)
	}
	row := (wide*3 + 3) / 4 * 4
	var b bytes.Buffer
	b.WriteString("BM")
	for _, v := range []any{uint32(54 + row*high), uint32(0), uint32(54), uint32(40), int32(wide), int32(high), uint16(1), uint16(24), uint32(0), uint32(row * high), int32(3780), int32(3780), uint32(0), uint32(0)} {
		binary.Write(&b, binary.LittleEndian, v)
	}
	for py := high - 1; py >= 0; py-- {
		line := make([]byte, row)
		for px := range wide {
			c := color.NRGBAModel.Convert(mark.At(px-x+side/2, py-y+side/2)).(color.NRGBA)
			a := float64(c.A) / 255
			for k, v := range []uint8{c.B, c.G, c.R} {
				line[px*3+k] = uint8(float64(v)*a + ground[2-k]*(1-a) + .5)
			}
		}
		b.Write(line)
	}
	return b.Bytes()
}

// files is every logo file, by its path from the project root.
func files() map[string][]byte {
	const cloud, staff = "internal/cloud/platform_web/", "internal/staffapi/web/"
	out := map[string][]byte{cloud + "favicon.png": draw(48, false), cloud + "mask-192.png": draw(192, true)}
	mark, small, big, apple, mask := svg(), draw(192, false), draw(512, false), draw(180, true), draw(512, true)
	for _, dir := range []string{cloud, staff} {
		out[dir+"logo.svg"], out[dir+"192.png"], out[dir+"512.png"], out[dir+"apple.png"] = mark, small, big, apple
		out[dir+"mask-512.png"] = mask
	}
	const setup = "deploy/windows/"
	out[setup+"ghms.ico"] = ico(16, 24, 32, 48, 64, 256)
	out[setup+"side.bmp"] = bmp(328, 628, 260, 164, 250, night, true)
	out[setup+"top.bmp"] = bmp(110, 116, 104, 55, 58, white, false)
	return out
}

func main() {
	for name, b := range files() {
		if err := os.WriteFile(name, b, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
}

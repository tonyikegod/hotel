// Package qr renders small QR codes without a network or external assets.
// Fixed profile: version 4, byte mode, error correction M, mask 0.
package qr

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
)

const size = 33

type modules [size][size]bool

// mul multiplies two Reed-Solomon coefficients in GF(256).
func mul(a, b byte) byte {
	var out byte
	for b != 0 {
		if b&1 != 0 {
			out ^= a
		}
		high := a&128 != 0
		a <<= 1
		if high {
			a ^= 0x1d
		}
		b >>= 1
	}
	return out
}

func parity(data []byte) [18]byte {
	// g(x) has roots 1, 2, 4, ... 2^17 in GF(256).
	gen := [19]byte{1}
	root := byte(1)
	for i := 1; i <= 18; i++ {
		for j := i; j > 0; j-- {
			gen[j] ^= mul(gen[j-1], root)
		}
		root = mul(root, 2)
	}
	var p [18]byte
	for _, v := range data {
		v ^= p[0]
		copy(p[:], p[1:])
		p[17] = 0
		for i := range p {
			p[i] ^= mul(v, gen[i+1])
		}
	}
	return p
}

func encode(value string) (modules, error) {
	var m, used modules
	if len(value) > 62 {
		return m, errors.New("QR payload exceeds 62 bytes")
	}
	// Mode, length, bytes and a four-bit terminator, then alternating pads.
	data := [64]byte{0x40 | byte(len(value)>>4), byte(len(value) << 4)}
	for i := 0; i < len(value); i++ {
		data[i+1] |= value[i] >> 4
		data[i+2] = value[i] << 4
	}
	pad := byte(0xec)
	for i := len(value) + 2; i < len(data); i++ {
		data[i] = pad
		pad ^= 0xec ^ 0x11
	}
	// Two blocks of 32 data + 18 parity bytes, interleaved.
	var words [100]byte
	for b := 0; b < 2; b++ {
		block := data[32*b : 32*b+32]
		for i, v := range block {
			words[2*i+b] = v
		}
		for i, v := range parity(block) {
			words[64+2*i+b] = v
		}
	}
	put := func(x, y int, dark bool) {
		if x >= 0 && y >= 0 && x < size && y < size {
			m[y][x] = dark
			used[y][x] = true
		}
	}
	for i := range size {
		put(6, i, i%2 == 0)
		put(i, 6, i%2 == 0)
	}
	for _, center := range [][2]int{{3, 3}, {29, 3}, {3, 29}, {26, 26}} {
		radius := 4
		if center[0] == 26 {
			radius = 2
		}
		for y := -radius; y <= radius; y++ {
			for x := -radius; x <= radius; x++ {
				d := max(x, -x, y, -y)
				put(center[0]+x, center[1]+y, (radius == 4 && (d == 3 || d <= 1)) || (radius == 2 && d != 1))
			}
		}
	}
	// M/0 has format bits 0x5412 after BCH and XOR.
	for i := range 15 {
		dark := 0x5412&(1<<i) != 0
		switch {
		case i < 6:
			put(8, i, dark)
		case i < 8:
			put(8, i+1, dark)
		case i == 8:
			put(7, 8, dark)
		default:
			put(14-i, 8, dark)
		}
		if i < 8 {
			put(size-1-i, 8, dark)
		} else {
			put(8, size-15+i, dark)
		}
	}
	put(8, size-8, true)
	bit, up := 0, true
	for right := size - 1; right > 0; right -= 2 {
		if right == 6 {
			right--
		}
		for step := range size {
			y := step
			if up {
				y = size - 1 - step
			}
			for x := right; x >= right-1; x-- {
				if used[y][x] {
					continue
				}
				dark := bit < 800 && words[bit/8]&(128>>(bit%8)) != 0
				m[y][x] = dark != ((x+y)%2 == 0)
				bit++
			}
		}
		up = !up
	}
	return m, nil
}

// SVG renders only fixed markup and numeric coordinates.
func SVG(value string) (string, error) {
	m, err := encode(value)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 41 41" width="205" height="205" shape-rendering="crispEdges"><rect width="41" height="41" fill="white"/><path d="`)
	for y, row := range m {
		for x, v := range row {
			if v {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String(), nil
}

// PNG is for email clients that strip SVG.
func PNG(w io.Writer, value string) error {
	m, err := encode(value)
	if err != nil {
		return err
	}
	im := image.NewPaletted(image.Rect(0, 0, 205, 205), color.Palette{color.White, color.Black})
	for y, row := range m {
		for x, v := range row {
			if v {
				for dy := range 5 {
					for dx := range 5 {
						im.SetColorIndex((x+4)*5+dx, (y+4)*5+dy, 1)
					}
				}
			}
		}
	}
	return png.Encode(w, im)
}

// Matrix is the code's dark modules, row by row (33 by 33, with no quiet
// zone), for drawing it some other way, such as in a PDF (T132).
func Matrix(value string) ([][]bool, error) {
	m, err := encode(value)
	if err != nil {
		return nil, err
	}
	out := make([][]bool, size)
	for y := range m {
		out[y] = append([]bool(nil), m[y][:]...)
	}
	return out, nil
}

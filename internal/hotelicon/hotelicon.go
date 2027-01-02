// Package hotelicon makes the picture and the name of a hotel's icon on its
// own computer (T253): the hotel's initials on the colours of GHMS, so that
// the front desk looks for their hotel and not for a program.
package hotelicon

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"sync"
	"unicode"
)

// letters.png has A to Z and 0 to 9 in Outfit SemiBold, the font of the apps
// (SIL Open Font License), twelve in a row, each in a cell of its own.
//
//go:embed letters.png
var lettersPNG []byte

const (
	inRow, cellW, cellH = 12, 200, 176
	order               = "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	master              = 1024 // drawn at this size, then made smaller
)

var letters = sync.OnceValue(func() image.Image {
	m, err := png.Decode(bytes.NewReader(lettersPNG))
	if err != nil {
		panic(err)
	}
	return m
})

// plain writes the letters of Nigeria's languages without their marks.
var plain = strings.NewReplacer(
	"À", "A", "Á", "A", "Â", "A", "Ã", "A", "Ä", "A", "Å", "A", "Ā", "A", "Ẹ", "E", "È", "E", "É", "E", "Ê", "E", "Ë", "E", "Ǝ", "E",
	"Ị", "I", "Ì", "I", "Í", "I", "Î", "I", "Ï", "I", "Ọ", "O", "Ò", "O", "Ó", "O", "Ô", "O", "Õ", "O", "Ö", "O",
	"Ụ", "U", "Ù", "U", "Ú", "U", "Û", "U", "Ü", "U", "Ṣ", "S", "Š", "S", "Ś", "S", "Ç", "C", "Ñ", "N", "Ṅ", "N", "Ń", "N", "Ɓ", "B", "Ɗ", "D", "Ƙ", "K", "Ƴ", "Y")

// Initials are one or two letters for a hotel: "Eko Hotels & Suites" is EH.
// "" means that its name has no letter that can be drawn.
func Initials(name string) string {
	var out string
	for _, w := range strings.FieldsFunc(plain.Replace(strings.ToUpper(name)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && r != '\'' && r != '’'
	}) {
		switch w {
		case "THE", "AND", "OF", "DE", "LTD", "LIMITED":
			continue
		}
		if w = strings.TrimLeft(w, "'’"); w == "" || !strings.Contains(order, w[:1]) {
			continue
		}
		if out += w[:1]; len(out) == 2 {
			break
		}
	}
	return out
}

// Label is the hotel's name as Windows accepts it for a file, or the name of
// the program when nothing is left of it.
func Label(name string) string {
	s := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // also marks that turn the direction of text
			return -1
		}
		return r
	}, name)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	s = strings.Trim(s, " .")
	base, _, _ := strings.Cut(strings.ToUpper(s), ".")
	switch {
	case s == "":
		return "GHMS hotel system"
	case base == "CON", base == "PRN", base == "AUX", base == "NUL",
		len(base) == 4 && (base[:3] == "COM" || base[:3] == "LPT") && base[3] >= '0' && base[3] <= '9': // Windows keeps these for itself
		return s + " hotel"
	}
	return s
}

// WriteICO writes a Windows icon with the hotel's initials, in every size
// that Windows shows.
func WriteICO(w io.Writer, name string) error {
	in := Initials(name)
	if in == "" {
		return errors.New("the hotel's name has no letter to draw")
	}
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 128, 256}
	var bodies [][]byte
	big := draw(in, true)
	small := draw(in, false)
	for _, n := range sizes {
		from := big
		if n < 40 {
			from = small
		}
		body, err := picture(shrink(from, n))
		if err != nil {
			return err
		}
		bodies = append(bodies, body)
	}
	var out bytes.Buffer
	put := func(v ...any) {
		for _, x := range v {
			binary.Write(&out, binary.LittleEndian, x)
		}
	}
	put(uint16(0), uint16(1), uint16(len(sizes)))
	at := 6 + 16*len(sizes)
	for i, n := range sizes {
		put(uint8(n), uint8(n), uint8(0), uint8(0), uint16(1), uint16(32), uint32(len(bodies[i])), uint32(at)) // 256 is written as 0
		at += len(bodies[i])
	}
	for _, b := range bodies {
		out.Write(b)
	}
	_, err := out.WriteTo(w)
	return err
}

// picture is one size inside the file: a PNG when large, and the older form
// when small, which every part of Windows can read.
func picture(m *image.NRGBA) ([]byte, error) {
	n := m.Bounds().Dx()
	var b bytes.Buffer
	if n > 64 {
		err := png.Encode(&b, m)
		return b.Bytes(), err
	}
	binary.Write(&b, binary.LittleEndian, struct {
		Size         uint32
		W, H         int32
		Planes, Bits uint16
		Kind, Bytes  uint32
		X, Y         int32
		Used, Matter uint32
	}{Size: 40, W: int32(n), H: int32(2 * n), Planes: 1, Bits: 32, Bytes: uint32(4 * n * n)})
	for y := n - 1; y >= 0; y-- {
		for x := range n {
			c := m.NRGBAAt(x, y)
			b.Write([]byte{c.B, c.G, c.R, c.A})
		}
	}
	b.Write(make([]byte, (n+31)/32*4*n)) // the old mask: the transparency above is used
	return b.Bytes(), nil
}

// draw makes the tile. Without room, in a small size, the letters are larger
// and the gold line is left out.
func draw(in string, room bool) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, master, master))
	const r = master * 116 / 512
	for y := range master {
		t := float64(y) / master
		c := color.NRGBA{mix(0x24, 0x0c, t), mix(0x49, 0x1a, t), mix(0x9a, 0x3c, t), 255}
		for x := range master {
			dx, dy := max(r-x, x-(master-1-r), 0), max(r-y, y-(master-1-r), 0)
			if dx*dx+dy*dy <= r*r {
				m.SetNRGBA(x, y, c)
			}
		}
	}
	type piece struct{ x0, x1, y0 int }
	var ps []piece
	const gap = 14 // between the letters, in the picture of letters
	total := 0
	for i := range len(in) {
		k := strings.IndexByte(order, in[i])
		x0, y0 := k%inRow*cellW, k/inRow*cellH
		a, b := cellW, 0
		for x := range cellW {
			for y := range cellH {
				if at(x0+x, y0+y) > 40 {
					a, b = min(a, x), max(b, x+1)
				}
			}
		}
		ps = append(ps, piece{x0 + a, x0 + b, y0})
		total += b - a
	}
	total += gap * (len(in) - 1)
	wide, high := .72, .50
	if !room {
		wide, high = .84, .62
	}
	scale := min(wide*master/float64(total), high*master/140) // capitals are 140 high in their cell
	x := (master - float64(total)*scale) / 2
	top := (master-140*scale)/2 - 16*scale
	if room {
		top -= .045 * master
	}
	for _, p := range ps {
		w := float64(p.x1-p.x0) * scale
		for py := max(0, int(top)); py < min(master, int(top+cellH*scale)); py++ {
			for px := int(x); px <= int(x+w); px++ {
				u, v := (float64(px)-x)/scale, (float64(py)-top)/scale
				if a := soft(p.x0, p.y0, u, v, p.x1-p.x0); a > 0 {
					c := m.NRGBAAt(px, py)
					m.SetNRGBA(px, py, color.NRGBA{mix(c.R, 255, a), mix(c.G, 255, a), mix(c.B, 255, a), 255})
				}
			}
		}
		x += w + gap*scale
	}
	if room {
		for y := master * 79 / 100; y < master*84/100; y++ {
			for x := master * 36 / 100; x < master*64/100; x++ {
				m.SetNRGBA(x, y, color.NRGBA{0xf0, 0xb6, 0x4a, 255})
			}
		}
	}
	return m
}

func mix(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + .5) }

func at(x, y int) uint8 { return color.GrayModel.Convert(letters().At(x, y)).(color.Gray).Y }

// soft is how much of a letter is at a point between the dots of its picture.
func soft(x0, y0 int, u, v float64, w int) float64 {
	i, j := int(u), int(v)
	get := func(i, j int) float64 {
		if i < 0 || j < 0 || i >= w || j >= cellH {
			return 0
		}
		return float64(at(x0+i, y0+j)) / 255
	}
	fu, fv := u-float64(i), v-float64(j)
	return (get(i, j)*(1-fu)+get(i+1, j)*fu)*(1-fv) + (get(i, j+1)*(1-fu)+get(i+1, j+1)*fu)*fv
}

// shrink makes the tile n dots wide, each the average of what it covers.
func shrink(m *image.NRGBA, n int) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, n, n))
	for y := range n {
		for x := range n {
			var r, g, b, a, k int
			for j := y * master / n; j < (y+1)*master/n; j++ {
				for i := x * master / n; i < (x+1)*master/n; i++ {
					c := m.NRGBAAt(i, j)
					r, g, b, a, k = r+int(c.R)*int(c.A), g+int(c.G)*int(c.A), b+int(c.B)*int(c.A), a+int(c.A), k+1
				}
			}
			if a > 0 {
				out.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(a / k)})
			}
		}
	}
	return out
}

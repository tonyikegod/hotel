package hotelicon

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"os"
	"testing"
	"time"
)

func TestInitials(t *testing.T) {
	for name, want := range map[string]string{
		"Grand Hotel": "GH", "Eko Hotels & Suites": "EH", "The Palms": "P", "Ọlá's Lodge": "OL", "ẸKỌ ILE": "EI", "7th Heaven Hotel": "7H",
		"de lux suites": "LS", "House of Ada": "HA", "": "", "酒店": "", "'Ade Inn": "AI", "St. Regis": "SR",
	} {
		if got := Initials(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestLabel(t *testing.T) {
	for name, want := range map[string]string{
		"Grand Hotel": "Grand Hotel", "A/C: \"Inn\" <1>": "A C Inn 1", "  Two   spaces ": "Two spaces", "Dots...": "Dots", "..\\..\\x": "x", "": "GHMS hotel system",
		"///": "GHMS hotel system", "con": "con hotel", "COM1.x": "COM1.x hotel", "Ọlá Lodge": "Ọlá Lodge", "a\u202egnp.exe": "agnp.exe", "one\nline": "oneline",
	} {
		if got := Label(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	if got := Label(string(bytes.Repeat([]byte("é"), 90))); len([]rune(got)) != 60 {
		t.Errorf("a long name: %d letters", len([]rune(got)))
	}
}

func TestWriteICO(t *testing.T) {
	began := time.Now()
	var b bytes.Buffer
	if err := WriteICO(&b, "Grand Hotel"); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes in %v", b.Len(), time.Since(began).Round(time.Millisecond))
	d := b.Bytes()
	n := int(binary.LittleEndian.Uint16(d[4:]))
	if n != 9 || b.Len() > 80<<10 {
		t.Fatalf("%d sizes in %d bytes", n, b.Len())
	}
	for i := range n {
		e := d[6+16*i:]
		size, at := int(binary.LittleEndian.Uint32(e[8:])), int(binary.LittleEndian.Uint32(e[12:]))
		if at+size > len(d) {
			t.Fatalf("size %d goes past the end", i)
		}
		if w := int(e[0]); w == 0 || w > 64 {
			m, err := png.Decode(bytes.NewReader(d[at : at+size]))
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, a := m.At(0, 0).RGBA(); a != 0 {
				t.Error("the corners aren't see-through")
			}
		} else if binary.LittleEndian.Uint32(d[at:]) != 40 || size != 40+4*w*w+(w+31)/32*4*w {
			t.Errorf("%d: not a picture Windows reads", w)
		}
	}
	if err := WriteICO(&b, "酒店"); err == nil {
		t.Error("a name without a letter we can draw made an icon")
	}
	if f := os.Getenv("HMS_ICON"); f != "" {
		for name, file := range map[string]string{"Grand Hotel": "a", "Eko Suites": "b", "Palms": "c", "Water World": "d", "1st Inn": "e"} {
			var b bytes.Buffer
			WriteICO(&b, name)
			os.WriteFile(f+"/"+file+".ico", b.Bytes(), 0o600)
		}
	}
}

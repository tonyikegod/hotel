package pdfdoc

import (
	"bytes"
	"regexp"
	"strconv"
	"testing"
)

func TestWidthAndWrap(t *testing.T) {
	if w := Width("Hello", 10, false); w < 22.7 || w > 22.9 { // 722+556+222+222+556 = 2278
		t.Fatalf("Hello at 10pt: %v", w)
	}
	if Width("W", 10, true) <= Width("i", 10, true) {
		t.Fatal("bold widths")
	}
	ls := Wrap("Plot 5, Nkpokiti Road, Achara Layout, Enugu", 80, 8, false)
	if len(ls) < 2 {
		t.Fatalf("not wrapped: %q", ls)
	}
	for _, l := range ls {
		if Width(l, 8, false) > 80 {
			t.Fatalf("%q is wider than 80", l)
		}
	}
	if ls := Wrap("ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", 40, 8, false); len(ls) < 3 {
		t.Fatalf("a long word should be cut: %q", ls)
	}
	if got := string(encode("₦5,000 → Ọ (é)")); got != "N5,000 -> ? (\xe9)" {
		t.Fatalf("encode: %q", got)
	}
}

// Every object the cross-reference table points at starts where it says.
func TestBytesIsAWellFormedPDF(t *testing.T) {
	d := New(A4H, A4W)
	d.Title = "Test (one)"
	for i := 0; i < 3; i++ {
		p := d.AddPage()
		p.Text(36, 50, 12, true, Hex("#0c1a36"), "Page (with brackets) \\ "+strconv.Itoa(i))
		p.Rect(36, 60, 100, 20, Hex("#f4f6fa"))
		p.Line(36, 90, 200, 90, 1, Hex("#000000"))
	}
	b := d.Bytes()
	if !bytes.HasPrefix(b, []byte("%PDF-1.4")) || !bytes.HasSuffix(b, []byte("%%EOF\n")) || !bytes.Contains(b, []byte("/Count 3")) {
		t.Fatal("not a PDF of 3 pages")
	}
	m := regexp.MustCompile(`startxref\n(\d+)`).FindSubmatch(b)
	start, _ := strconv.Atoi(string(m[1]))
	if !bytes.HasPrefix(b[start:], []byte("xref")) {
		t.Fatal("startxref is wrong")
	}
	for i, o := range regexp.MustCompile(`(\d{10}) 00000 n`).FindAllSubmatch(b[start:], -1) {
		off, _ := strconv.Atoi(string(o[1]))
		if !bytes.HasPrefix(b[off:], []byte(strconv.Itoa(i+1)+" 0 obj")) {
			t.Fatalf("object %d is not at %d", i+1, off)
		}
	}
}

// The fonts inside a branded document have what hotels here write, digits of
// one width, and text that can be copied out again.
func TestBrandFonts(t *testing.T) {
	fonts := brand()
	for _, f := range fonts[:2] {
		for _, r := range "₦0123456789ẹọṣẸỌṢńǹịụṅéà–’“”•→−()%,." {
			if f.glyph[r] == 0 {
				t.Errorf("%s has no %c", f.name, r)
			}
		}
		for _, r := range "0123456789" {
			if f.width[f.at(r)] != f.width[f.at('0')] {
				t.Errorf("%s: %c is not as wide as 0", f.name, r)
			}
		}
	}
	d := New(A4W, A4H)
	d.Brand()
	d.AddPage().Write(50, 50, 12, Regular, Hex("#000000"), "Ọláyẹmí ₦5")
	d.AddPage().Round(10, 10, 50, 20, 6, Hex("#ffffff"))
	b := d.Bytes()
	for _, want := range []string{"/Identity-H", "/FontFile2", "/ToUnicode", "/Count 2"} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("no %s", want)
		}
	}
	if len(b) > 150<<10 {
		t.Errorf("%d KB for two pages", len(b)>>10)
	}
}

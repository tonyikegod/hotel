// Package geoindex turns an OpenStreetMap extract into a small searchable
// file of the places a hotel's position can be found by (T109): places to
// stay, named streets, addresses, towns and areas, LGAs and landmarks. It is
// built once, on whichever server has the memory, and copied to the VPS. The
// big file is never read again for each hotel.
//
// Map data © OpenStreetMap contributors, ODbL 1.0.
package geoindex

import (
	"math"
	"strings"
	"unicode"
)

var fold = map[rune]rune{
	'à': 'a', 'á': 'a', 'â': 'a', 'ä': 'a', 'ã': 'a', 'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e', 'ẹ': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i', 'ò': 'o', 'ó': 'o', 'ô': 'o', 'ö': 'o', 'õ': 'o', 'ọ': 'o',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u', 'ṣ': 's', 'ñ': 'n', 'ń': 'n', 'ǹ': 'n', 'ç': 'c',
}

// Words splits a name into plain lower-case words: accents and marks gone,
// "&" read as "and".
func Words(s string) []string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if f, ok := fold[r]; ok {
			r = f
		}
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '\'' || r == '’' || unicode.Is(unicode.Mn, r):
			// "Mama's" is "mamas"; a tone mark is nothing
		case r == '&':
			b.WriteString(" and ")
		default:
			b.WriteByte(' ')
		}
	}
	return strings.Fields(b.String())
}

// common are words most names of places to stay share. They never decide a
// match alone.
var common = map[string]bool{
	"hotel": true, "hotels": true, "suites": true, "suite": true, "guest": true, "house": true, "guesthouse": true,
	"lodge": true, "lodges": true, "inn": true, "motel": true, "resort": true, "resorts": true, "apartment": true,
	"apartments": true, "apartmemts": true, "limited": true, "ltd": true, "nig": true, "nigeria": true, "the": true,
	"and": true, "of": true, "international": true, "intl": true, "int": true, "ventures": true, "enterprises": true,
	"hostel": true, "hostels": true, "place": true, "homes": true, "home": true,
	"annex": true, "annexe": true, "villa": true, "villas": true, "luxury": true, "executive": true,
	"by": true, "a": true, "co": true, "company": true, "services": true, "service": true, "shortlet": true, "shortlets": true,
}

var filler = map[string]bool{"the": true, "and": true, "of": true, "a": true, "by": true, "at": true}

// Telling returns the words of a name that tell it apart. When every word is
// common, all are returned.
func Telling(name string) []string {
	all := Words(name)
	var out []string
	seen := map[string]bool{}
	for _, w := range all {
		if !common[w] && !seen[w] && (len(w) > 1 || w >= "0" && w <= "9") {
			out = append(out, w)
			seen[w] = true
		}
	}
	if len(out) == 0 {
		for _, w := range all {
			if !seen[w] && !filler[w] {
				out = append(out, w)
				seen[w] = true
			}
		}
	}
	return out
}

// NameKey is a name without its common words, for "the same name".
func NameKey(name string) string { return strings.Join(Telling(name), " ") }

var streetWords = map[string]string{
	"st": "street", "str": "street", "rd": "road", "ave": "avenue", "av": "avenue", "avn": "avenue",
	"cres": "crescent", "cresc": "crescent", "cl": "close", "dr": "drive", "ln": "lane", "blvd": "boulevard",
	"expy": "expressway", "exp": "expressway", "hwy": "highway", "est": "estate", "jn": "junction", "jct": "junction",
}

// Streets are the words that end a street's name.
var Streets = map[string]bool{
	"street": true, "road": true, "avenue": true, "crescent": true, "close": true, "drive": true, "lane": true,
	"boulevard": true, "expressway": true, "highway": true, "way": true, "link": true, "bypass": true,
}

// StreetKey is how a street's name is compared: "12 Okumagba Ave." and
// "Okumagba Avenue" have the same key.
func StreetKey(s string) string {
	ws := Words(s)
	out := ws[:0]
	for i, w := range ws {
		if long, ok := streetWords[w]; ok {
			w = long
		}
		if len(out) == 0 && (w == "no" || w == "plot" || w == "km" || w == "number" || isNumber(w) || i == 0 && w == "off") {
			continue // "No 5", "Plot 12": the house, not the street
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

func isNumber(w string) bool {
	if w == "" {
		return false
	}
	digits := 0
	for _, r := range w {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits > 0 && digits >= len(w)-1 // "12", "12b"
}

func cos(deg float64) float64 { return math.Cos(deg * math.Pi / 180) }

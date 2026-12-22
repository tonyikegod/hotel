package cloud

import (
	"fmt"
	"testing"
)

func slides(n int) []slide {
	var out []slide
	for i := 0; i < n; i++ {
		out = append(out, slide{Key: fmt.Sprintf("p%d", i), Caption: fmt.Sprintf("Room %d", i)})
	}
	return out
}

func TestGalleryLoops(t *testing.T) {
	if makeGallery("g", nil) != nil {
		t.Fatal("no photos, no gallery")
	}
	one := makeGallery("g", slides(1))
	if one.Secs != 0 || len(one.Track) != 1 || one.Track[0].Copy {
		t.Fatalf("one photo should stand still: %+v", one)
	}
	for _, n := range []int{2, 3, 5, 8, 13, 24, 30} {
		g := makeGallery("g", slides(n))
		want := min(n, maxSlides)
		if g.Total != want || len(g.Slides) != want {
			t.Fatalf("%d photos: %d slides, want %d", n, len(g.Slides), want)
		}
		half := len(g.Track) / 2
		if len(g.Track)%2 != 0 || half < minInLoop || half%want != 0 {
			t.Fatalf("%d photos: track of %d doesn't loop evenly", n, len(g.Track))
		}
		real := 0
		for i, it := range g.Track {
			if it.Key != g.Slides[i%want].Key {
				t.Fatalf("%d photos: item %d is %s, out of order", n, i, it.Key)
			}
			if !it.Copy {
				real++
			}
		}
		if real != want {
			t.Fatalf("%d photos: %d thumbnails reachable by screen readers, want %d", n, real, want)
		}
		if g.Slides[0].Prev != g.Slides[want-1].Key || g.Slides[want-1].Next != g.Slides[0].Key {
			t.Fatalf("%d photos: previous and next should wrap round", n)
		}
		if g.Secs != half*secsPerItem {
			t.Fatalf("%d photos: loop takes %ds", n, g.Secs)
		}
	}
}

func TestGalleryHas(t *testing.T) {
	var none *gallery
	if none.Has(Photo{File: "a"}) {
		t.Fatal("a nil gallery has nothing")
	}
	g := makeGallery("g", []slide{{Key: "x", Photo: Photo{File: "a"}}, {Key: "y", Photo: Photo{File: "b"}}})
	if !g.Has(Photo{File: "b"}) || g.Has(Photo{File: "c"}) {
		t.Fatal("Has should find photos in the gallery only")
	}
}

func TestHotelGalleryTakesRoomTypesInTurn(t *testing.T) {
	rooms := []galleryRoom{{ID: 1, Name: "Standard"}, {ID: 2, Name: "Suite"}, {ID: 3, Name: "Not sold online"}}
	photos := map[int64][]Photo{1: {{File: "s1"}, {File: "s2"}, {File: "s3"}}, 2: {{File: "u1"}}, 9: {{File: "x1"}}}
	g := hotelGallery("/h/a/", "Hotel A", nil, rooms, photos)
	var got []string
	for _, s := range g.Slides {
		got = append(got, s.Photo.File)
	}
	if fmt.Sprint(got) != "[s1 u1 s2 s3]" {
		t.Fatalf("order %v, want one of each room type in turn, and none of rooms not shown", got)
	}
	if g.Slides[1].Link != "#room-2" || g.Slides[1].Base != "/h/a/media/" {
		t.Fatalf("slide links to %q", g.Slides[1].Link)
	}
}

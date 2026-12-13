package cloud

import (
	"context"
	"hms/internal/hotel"
	"math"
	"net/url"
	"strings"
	"testing"
)

func TestNearby(t *testing.T) {
	if math.Abs(haversine(0, 0, 1, 0)-111.195) > .01 {
		t.Fatal("distance")
	}
	s := &Server{}
	s.directory.list = []listing{{Slug: "far", Lat: 6.2}, {Slug: "near", Lat: 6.01}, {Slug: "out", Lat: 7}}
	out, e := s.search(url.Values{"lat": {"6"}, "lng": {"0"}})
	if e != nil || len(out) != 2 || out[0].Slug != "near" || out[0].Distance != 1.1 {
		t.Fatal(out, e)
	}
}
func BenchmarkNearby400(b *testing.B) {
	s := &Server{}
	for i := 400; i > 0; i-- {
		s.directory.list = append(s.directory.list, listing{Lat: 6 + float64(i)/2000, Lng: 3, Name: "Inn", enabled: true})
	}
	q := url.Values{"lat": {"6"}, "lng": {"3"}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.search(q)
	}
}
func TestDirectorySetup(t *testing.T) {
	s, e := New(Config{DataDir: t.TempDir(), Secret: strings.Repeat("x", 40)})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	ctx := context.Background()
	tn, e := s.control.CreateTenant(ctx, SignupInput{Name: "Inn", Slug: "inn", Email: "i@inn.ng", Password: "long-password", Mode: "cloud"})
	if e != nil {
		t.Fatal(e)
	}
	db := s.control.db
	exec := func(q string) {
		if _, e := db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
	exec("INSERT INTO listings(tenant_id) VALUES(1)")
	check := func(want string) {
		if e := s.refreshDirectory(ctx, false); e != nil {
			t.Fatal(e)
		}
		var why string
		if e := db.QueryRow("SELECT why_not FROM listings").Scan(&why); e != nil || !strings.HasPrefix(why, want) || want == "" && len(s.directory.list) != 1 {
			t.Fatal(why, want, e)
		}
	}
	check("Pin")
	exec("UPDATE tenants SET lat_e6=6500000,lng_e6=3400000")
	check("Add an active")
	h, _ := s.hotelDB(tn)
	rt, e := h.SaveRoomType(ctx, hotel.RoomType{Name: "King", RateKobo: 500000, SellOnline: true})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = h.SaveRoom(ctx, hotel.Room{Number: "1", Active: true, RoomTypeID: rt.ID}); e != nil {
		t.Fatal(e)
	}
	s.markListing(tn.ID)
	check("Add a booking")
	exec("INSERT INTO photos(tenant_id,kind,file,width,height,bytes,created_at) VALUES(1,'cover','one',10,10,10,'')")
	check("")
	exec("UPDATE tenants SET suspended=1")
	check("Suspended")
}

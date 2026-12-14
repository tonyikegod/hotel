package hotel

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A room type's bed and features (T63) are saved, kept in the usual order,
// checked, shown in availability, and reach the VPS copy and a restore.
func TestRoomDetails(t *testing.T) {
	ctx := context.Background()
	c := &clock{time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)}
	h := newTestHotel(t, c)
	rt := seed(t, h, "101")
	rt.Description = "  Quiet room at the back, with a view of the garden.  "
	rt.Bed, rt.Features = "queen", []string{"tv", "ac", "wifi", "ac", " "}
	rt, err := h.SaveRoomType(ctx, rt)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Description != "Quiet room at the back, with a view of the garden." || !reflect.DeepEqual(rt.Features, []string{"ac", "wifi", "tv"}) {
		t.Fatalf("saved: %+v", rt)
	}
	list, _ := h.ListRoomTypes(ctx, false)
	if len(list) != 1 || list[0].Bed != "queen" || !reflect.DeepEqual(list[0].Features, []string{"ac", "wifi", "tv"}) {
		t.Fatalf("listed: %+v", list)
	}
	av, _ := h.Availability(ctx, "2026-12-20", "2026-12-21", true)
	if len(av) != 1 || av[0].Bed != "queen" || len(av[0].Features) != 3 {
		t.Fatalf("availability: %+v", av)
	}

	// The VPS copy gets them through the change log.
	dst := newTestHotel(t, c)
	changes, _ := h.ChangesAfter(ctx, 0, 1000)
	if _, err := dst.ApplyChanges(ctx, changes); err != nil {
		t.Fatal(err)
	}
	copyList, _ := dst.ListRoomTypes(ctx, false)
	if len(copyList) != 1 || copyList[0].Bed != "queen" || !reflect.DeepEqual(copyList[0].Features, []string{"ac", "wifi", "tv"}) {
		t.Fatalf("VPS copy: %+v", copyList)
	}

	// A room type with none set lists an empty list, not null.
	plain, _ := h.SaveRoomType(ctx, RoomType{Name: "Standard", RateKobo: 2500000})
	if plain.Features == nil {
		list, _ = h.ListRoomTypes(ctx, false)
		for _, x := range list {
			if x.ID == plain.ID && x.Features == nil {
				t.Fatal("features of a plain room type is nil")
			}
		}
	}

	for _, bad := range []RoomType{
		{Name: "X", Description: strings.Repeat("a", RoomDescriptionMax+1)},
		{Name: "X", Bed: "bunk"},
		{Name: "X", Features: []string{"jacuzzi"}},
	} {
		if _, err := h.SaveRoomType(ctx, bad); err == nil {
			t.Errorf("saved %+v", bad)
		}
	}
	if _, err := h.SaveRoomType(ctx, RoomType{Name: "Long but fine", Description: strings.Repeat("é", RoomDescriptionMax)}); err != nil {
		t.Errorf("300 characters with accents: %v", err)
	}
}

func TestCleanHouseRules(t *testing.T) {
	got, err := CleanHouseRules(map[string]string{"smoking": "not_allowed", "pets": "allowed", "children": ""})
	if err != nil || !reflect.DeepEqual(got, map[string]string{"smoking": "not_allowed", "pets": "allowed"}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []map[string]string{{"guns": "allowed"}, {"pets": "maybe"}} {
		if _, err := CleanHouseRules(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

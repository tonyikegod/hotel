package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	"hms/internal/hotel"
)

// Search by the guest's dates (T162). Each listed hotel's hotel.OpenNights is
// kept in memory and read again only after a change at that hotel, or when
// one of its holds runs out. So a search opens no hotel's database, and a
// hotel where nothing happens costs nothing.
//
// It is advice for choosing. The hotel's own system still decides when a guest
// books (rule 2), and a hotel we can't reach now is never said to have a room.

type freeRooms struct {
	mu    sync.RWMutex
	all   map[int64]hotel.OpenNights
	stale map[int64]bool
}

// mark is called after every change in a hotel's database, by the one making
// it: it only notes the hotel down.
func (f *freeRooms) mark(id int64) {
	f.mu.Lock()
	f.stale[id] = true
	f.mu.Unlock()
}

func (f *freeRooms) get(id int64) (hotel.OpenNights, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	o, ok := f.all[id]
	return o, ok
}

// freeRoomsFor is the most of each round spent reading: after a restart every
// hotel has to be read once, and guests come first.
const freeRoomsFor = 200 * time.Millisecond

// refreshFreeRooms reads the listed hotels that changed, then those not read
// yet. The directory's own loop calls it every two seconds.
func (s *Server) refreshFreeRooms(ctx context.Context) {
	s.directory.RLock()
	list := s.directory.list
	s.directory.RUnlock()
	f, now := &s.freeRooms, s.now()
	var first, later []int64
	listed := make(map[int64]bool, len(list))
	f.mu.RLock()
	for _, h := range list {
		listed[h.ID] = true
		o, known := f.all[h.ID]
		switch {
		case !known:
			later = append(later, h.ID)
		case f.stale[h.ID] || !o.Due.IsZero() && !now.Before(o.Due):
			first = append(first, h.ID)
		}
	}
	tidy := len(f.all) > len(list) || len(f.stale) > len(first)
	f.mu.RUnlock()
	if tidy { // hotels that left the list
		f.mu.Lock()
		for id := range f.all {
			if !listed[id] {
				delete(f.all, id)
			}
		}
		for id := range f.stale {
			if !listed[id] {
				delete(f.stale, id)
			}
		}
		f.mu.Unlock()
	}
	began := time.Now()
	for _, id := range append(first, later...) {
		if ctx.Err() != nil || time.Since(began) > freeRoomsFor {
			return
		}
		f.mu.Lock()
		delete(f.stale, id) // before reading: a change meanwhile marks it again
		f.mu.Unlock()
		h, err := s.hotels.get(id)
		var o hotel.OpenNights
		if err == nil {
			o, err = h.OpenNights(ctx)
		}
		if err != nil {
			f.mark(id)
			if ctx.Err() == nil {
				s.log.Error("free rooms", "tenant", id, "err", err)
			}
			continue
		}
		f.mu.Lock()
		f.all[id] = o
		f.mu.Unlock()
	}
}

// stayWanted reads the dates and party of a search; false when it has none
// that can be stayed on, such as a link shared last month.
func (s *Server) stayWanted(q url.Values) (hotel.StayWanted, bool) {
	w := hotel.StayWanted{CheckIn: q.Get("check_in"), CheckOut: q.Get("check_out"), Adults: 1, Rooms: 1}
	in, e1 := time.Parse("2006-01-02", w.CheckIn)
	out, e2 := time.Parse("2006-01-02", w.CheckOut)
	if e1 != nil || e2 != nil || w.CheckIn < lagosDate(s.now()) || !out.After(in) || out.Sub(in) > 365*24*time.Hour {
		return w, false
	}
	for _, x := range []struct {
		key       string
		low, high int
		to        *int
	}{{"adults", 1, 20, &w.Adults}, {"children", 0, 20, &w.Children}, {"rooms", 1, hotel.MaxOnlineRooms, &w.Rooms}} {
		if v := q.Get(x.key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < x.low || n > x.high {
				return w, false
			}
			*x.to = n
		}
	}
	return w, true
}

// fitOf is what a hotel has for a stay; no State when we can't say: it was
// not read yet, or it isn't taking bookings now.
func (s *Server) fitOf(h listing, w hotel.StayWanted) hotel.StayFit {
	if !h.Open {
		return hotel.StayFit{}
	}
	o, ok := s.freeRooms.get(h.ID)
	if !ok {
		return hotel.StayFit{}
	}
	return o.Fit(w)
}

// freeFirst puts hotels with a room before those we can't say about, and the
// sold out ones last, each in the order they came.
func freeFirst(list []listing) []listing {
	out := make([]listing, 0, len(list))
	for _, state := range []string{hotel.StayFree, "", hotel.StayFull} {
		for _, h := range list {
			if h.Fit.State == state {
				out = append(out, h)
			}
		}
	}
	return out
}

// staySays fills in what the results page says about the guest's dates, and
// when each sold out hotel on this page has a room again.
func (s *Server) staySays(d map[string]any, w hotel.StayWanted, all, shown []listing) {
	free := 0
	for _, h := range all {
		if h.Fit.State == hotel.StayFree {
			free++
		}
	}
	for i := range shown {
		if shown[i].Fit.State == hotel.StayFull {
			if o, ok := s.freeRooms.get(shown[i].ID); ok {
				shown[i].Fit.Next, shown[i].Fit.NextOut = o.Next(w)
			}
		}
	}
	guests := fmt.Sprintf("%d adult", w.Adults)
	if w.Adults != 1 {
		guests += "s"
	}
	if w.Children == 1 {
		guests += ", 1 child"
	} else if w.Children > 1 {
		guests += fmt.Sprintf(", %d children", w.Children)
	}
	if w.Rooms > 1 {
		guests += fmt.Sprintf(", %d rooms", w.Rooms)
	}
	d["Stay"] = map[string]any{"Free": free, "When": shortDay(w.CheckIn) + " to " + shortDay(w.CheckOut), "Who": guests}
}

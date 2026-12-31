package cloud

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/guide"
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
	upTo  map[int64]int64 // the change each was read at, for a hotel with its own PC
	stale map[int64]bool  // present blocks reads. true means a change still needs reading
}

// mark is called after every change in a hotel's database, by the one making
// it: it only notes the hotel down.
func (f *freeRooms) mark(id int64) {
	f.mu.Lock()
	f.stale[id] = true
	f.mu.Unlock()
}

// snapshot is what is known of a hotel's rooms. A hotel that changed since it
// was last read, or whose last read failed, is not known: until it is read
// again a room it has just sold could still look free (T166).
func (f *freeRooms) snapshot(id int64) (hotel.OpenNights, int64, bool) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	if _, pending := f.stale[id]; pending {
		return hotel.OpenNights{}, 0, false
	}
	o, ok := f.all[id]
	return o, f.upTo[id], ok
}

// openNights is what may be said of a hotel's rooms now. A hotel whose own PC
// has changes we haven't got yet is not known: the last room may just have been
// sold at the desk (T187).
func (s *Server) openNights(id int64) (hotel.OpenNights, bool) {
	o, seq, ok := s.freeRooms.snapshot(id)
	if !ok {
		return o, false
	}

	if s.hub != nil && s.hub.Behind(id, seq) {
		return hotel.OpenNights{}, false
	}
	return o, true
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
				delete(f.upTo, id)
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
		// Keep the old snapshot hidden until the whole replacement is ready.
		// A change during I/O sets this back to true and survives publication.
		f.stale[id] = false
		f.mu.Unlock()
		h, err := s.hotels.get(id)
		var o hotel.OpenNights
		var seq int64
		if err == nil {
			seq, err = h.ReplicaSeq(ctx) // before reading, so never too late
		}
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
		f.all[id], f.upTo[id] = o, seq
		if !f.stale[id] {
			delete(f.stale, id)
		}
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
	o, ok := s.openNights(h.ID)
	if !ok {
		return hotel.StayFit{}
	}
	return o.Fit(w)
}

// freeUntil is until when a stay at a hotel can be cancelled for nothing.
func (s *Server) freeUntil(id int64, checkIn string) (time.Time, bool) {
	o, ok := s.openNights(id)
	if !ok {
		return time.Time{}, false
	}
	t := o.FreeCancelUntil(checkIn)
	return t, s.now().Before(t)
}

// dayChoice is the same stay starting on another day.
type dayChoice struct {
	Date, URL string
	Free      int   // hotels with a room
	From      int64 // the least it costs, taxes included
	Here      bool
	Best      bool // the cheapest of the days shown
}

// nearbyDays is the stay up to three days earlier and later, over the hotels
// this search found: a guest who can move a day sees what that saves.
func (s *Server) nearbyDays(path string, asked url.Values, w hotel.StayWanted, list []listing) []dayChoice {
	in, err := time.Parse("2006-01-02", w.CheckIn)
	out, err2 := time.Parse("2006-01-02", w.CheckOut)
	if err != nil || err2 != nil {
		return nil
	}
	var days []dayChoice
	best, some := int64(0), false
	for d := -3; d <= 3; d++ {
		v := w
		v.CheckIn, v.CheckOut = in.AddDate(0, 0, d).Format("2006-01-02"), out.AddDate(0, 0, d).Format("2006-01-02")
		if v.CheckIn < lagosDate(s.now()) {
			continue
		}
		c := dayChoice{Date: v.CheckIn, Here: d == 0}
		for _, h := range list {
			if !h.Open {
				continue
			}
			o, ok := s.openNights(h.ID)
			if !ok {
				continue
			}
			if f := o.Fit(v); f.State == hotel.StayFree {
				c.Free++
				if c.From == 0 || f.TotalKobo < c.From {
					c.From = f.TotalKobo
				}
			}
		}
		if c.From > 0 && (best == 0 || c.From < best) {
			best = c.From
		}
		some = some || c.Free > 0
		q := url.Values{}
		for k := range asked {
			q[k] = asked[k]
		}
		q.Set("check_in", v.CheckIn)
		q.Set("check_out", v.CheckOut)
		c.URL = pageURL(path, q, 1)
		days = append(days, c)
	}
	if !some || len(days) < 2 {
		return nil
	}
	dearer := false
	for _, c := range days {
		dearer = dearer || c.From > best
	}
	for i := range days {
		days[i].Best = dearer && days[i].From == best
	}
	return days
}

// filterOn is a filter in use, with the search without it.
type filterOn struct{ Name, URL string }

// filtersOn are the filters a guest has set, to take off one at a time.
func filtersOn(path string, asked url.Values) []filterOn {
	var out []filterOn
	add := func(name, key, value string) {
		q := url.Values{}
		for k := range asked {
			q[k] = asked[k]
		}
		if value == "" {
			q.Del(key)
		} else {
			q.Set(key, value)
		}
		out = append(out, filterOn{name, pageURL(path, q, 1)})
	}
	money := func(key, words string) {
		if n, err := priceBound(asked.Get(key)); err == nil && n > 0 {
			add(words+" "+Naira(n), key, "")
		}
	}
	for _, x := range []struct{ key, name string }{{"free", "Available on my dates"}, {"cancel", "Free cancellation"}, {"pay", "Pay online"}, {"open", "Books online now"}, {"verified", "Verified"}} {
		if asked.Get(x.key) != "" {
			add(x.name, x.key, "")
		}
	}
	bits, _ := guide.Wanted(asked["has"])
	for i, f := range guide.Facilities {
		if bits&(1<<i) != 0 {
			var rest []string
			for j, g := range guide.Facilities {
				if j != i && bits&(1<<j) != 0 {
					rest = append(rest, g.Key)
				}
			}
			add(f.Name, "has", strings.Join(rest, ","))
		}
	}
	money("min", "From")
	money("max", "Up to")
	if v := asked.Get("rating"); v != "" {
		add(v+"+ guest rating", "rating", "")
	}
	if v := asked.Get("state"); v != "" {
		add(place(v), "state", "")
	}
	if v := asked.Get("city"); v != "" {
		add(clip(v, 40), "city", "")
	}
	return out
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
		if t, ok := s.freeUntil(shown[i].ID, w.CheckIn); ok && shown[i].Fit.State == hotel.StayFree {
			shown[i].Until = t.In(lagos()).Format("Mon 2 Jan, 3:04pm")
		}
		if shown[i].Fit.State == hotel.StayFull {
			if o, ok := s.openNights(shown[i].ID); ok {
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
	d["Stay"] = map[string]any{"Free": free, "Nights": stayNights(w), "When": shortDay(w.CheckIn) + " to " + shortDay(w.CheckOut), "Who": guests}
}

func stayNights(w hotel.StayWanted) int {
	in, _ := time.Parse("2006-01-02", w.CheckIn)
	out, _ := time.Parse("2006-01-02", w.CheckOut)
	return int(out.Sub(in).Hours() / 24)
}

// hasNames is a few of the hotel's facilities, for its card.
func hasNames(h listing) []string {
	n := guide.Names(h.has)
	return n[:min(len(n), 3)]
}

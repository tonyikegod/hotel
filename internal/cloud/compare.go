package cloud

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// Two to four hotels side by side (T191), for one set of dates and one party.
// Everything comes from what search already keeps in memory, so a comparison
// opens no hotel's database and shows the same figures as the results page.
// What isn't known says so: it is never a zero, a "no" or a "free". The page
// doesn't pick a winner.

const compareMost = 4

// compareCell is one hotel's answer to one row. Known false is shown quietly,
// as something to ask the hotel.
type compareCell struct {
	Text, Sub string
	Known     bool
	Good      bool // a tick, or a room that is free
}

type compareRow struct {
	Name  string
	Cells []compareCell
	Same  bool // every hotel gives the same answer
}

type compareHotel struct {
	listing
	Remove, Book string
}

func known(text string) compareCell   { return compareCell{Text: text, Known: true} }
func unknown(text string) compareCell { return compareCell{Text: text} }

func (s *Server) comparePage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var asked []string
	for _, slug := range q["h"] {
		if slug != "" && len(slug) <= 80 && !slices.Contains(asked, slug) {
			asked = append(asked, slug)
		}
	}
	tooMany := len(asked) > compareMost
	asked = asked[:min(len(asked), compareMost)]

	stay, dated := s.stayWanted(q)
	dates := url.Values{}
	if dated {
		for _, k := range []string{"check_in", "check_out", "adults", "children", "rooms"} {
			if v := q.Get(k); v != "" {
				dates.Set(k, v)
			}
		}
	}
	d := map[string]any{"Path": "/compare", "Title": "Compare hotels", "NoIndex": true, "Tile": platformPolicy(w), "Canonical": s.cfg.PublicURL + "/compare",
		"Q": q, "Today": s.today(), "Asked": asked, "TooMany": tooMany, "Dated": dated, "BadDates": !dated && (q.Get("check_in") != "" || q.Get("check_out") != ""), "Dates": dates.Encode()}

	// Only hotels anyone can find: a hotel taken off the list is just gone.
	bySlug := map[string]listing{}
	for _, h := range s.current() {
		if slices.Contains(asked, h.Slug) {
			bySlug[h.Slug] = h
		}
	}
	link := func(without string) string {
		v := url.Values{}
		for k, x := range dates {
			v[k] = x
		}
		for _, slug := range asked {
			if _, ok := bySlug[slug]; ok && slug != without {
				v.Add("h", slug)
			}
		}
		return "/compare?" + v.Encode()
	}
	var list []compareHotel
	for _, slug := range asked {
		h, ok := bySlug[slug]
		if !ok {
			continue
		}
		if dated {
			h.Fit = s.fitOf(h, stay)
			if t, ok := s.freeUntil(h.ID, stay.CheckIn); ok && h.Fit.State == hotel.StayFree {
				h.Until = t.In(lagos()).Format("Mon 2 Jan, 3:04pm")
			}
			if o, ok := s.freeRooms.get(h.ID); ok && h.Fit.State == hotel.StayFull {
				h.Fit.Next, h.Fit.NextOut = o.Next(stay)
			}
		}
		book := h.Link + "?from=directory"
		if e := dates.Encode(); e != "" {
			book += "&" + e
		}
		list = append(list, compareHotel{listing: h, Remove: link(slug), Book: book})
	}
	d["Gone"] = len(asked) - len(list)
	d["Hotels"] = list
	if len(list) > 1 {
		d["Rows"] = s.compareRows(r.Context(), list, stay, dated)
	}
	if dated {
		s.staySays(d, stay, nil, nil)
	}
	s.dress(w, r, d)
	s.visited(r, "Compare")
	var page bytes.Buffer
	if err := platformPages.ExecuteTemplate(&page, "compare.html", d); err != nil {
		s.writeErr(w, err)
		return
	}
	sendPage(w, r, page.Bytes())
}

func (s *Server) compareRows(ctx context.Context, list []compareHotel, stay hotel.StayWanted, dated bool) []compareRow {
	var rows []compareRow
	row := func(name string, cell func(compareHotel) compareCell) {
		x := compareRow{Name: name, Same: true}
		for _, h := range list {
			x.Cells = append(x.Cells, cell(h))
		}
		for _, c := range x.Cells {
			x.Same = x.Same && c == x.Cells[0]
		}
		rows = append(rows, x)
	}
	if dated {
		row("On your dates", func(h compareHotel) compareCell {
			switch {
			case !h.Open:
				return unknown("Online booking is paused")
			case h.Fit.State == hotel.StayFree:
				return compareCell{Text: "Room available", Known: true, Good: true}
			case h.Fit.State == hotel.StayFull:
				c := known("Sold out")
				if h.Fit.Next != "" {
					c.Sub = "Free from " + shortDay(h.Fit.Next)
				}
				return c
			case h.Fit.State == hotel.StaySmall:
				return known("No room for your party")
			}
			return unknown("We can’t say now")
		})
		row("Whole stay, taxes included", func(h compareHotel) compareCell {
			if h.Fit.State != hotel.StayFree || h.Fit.TotalKobo <= 0 {
				return unknown("Not known")
			}
			c := known(Naira(h.Fit.TotalKobo))
			c.Sub = h.Fit.Room
			if h.Fit.Rooms > 1 {
				c.Sub = fmt.Sprintf("%d rooms", h.Fit.Rooms)
			}
			return c
		})
		row("Free cancellation", func(h compareHotel) compareCell {
			if h.Fit.State != hotel.StayFree {
				return unknown("Not known")
			}
			if h.Until == "" {
				return known("Not for these dates")
			}
			return known("Until " + h.Until)
		})
	}
	// The nightly price adds nothing beside every hotel's total for the stay.
	if !dated || slices.ContainsFunc(list, func(h compareHotel) bool { return h.Fit.State != hotel.StayFree }) {
		row("Lowest room price a night, before taxes", func(h compareHotel) compareCell {
			if h.Price <= 0 {
				return unknown("Ask the hotel")
			}
			return known(Naira(h.Price))
		})
	}
	row("Card payment online", func(h compareHotel) compareCell {
		if h.payOnline {
			return compareCell{Text: "Yes", Known: true, Good: true}
		}
		return known("No, pay the hotel")
	})
	row("Guest rating", func(h compareHotel) compareCell {
		if h.Rating <= 0 {
			c := unknown("Too few reviews")
			if h.Reviews == 0 {
				c = unknown("No reviews yet")
			}
			return c
		}
		return compareCell{Text: strconv.FormatFloat(h.Rating, 'f', 1, 64) + " out of 5", Sub: fmt.Sprintf("%d reviews", h.Reviews), Known: true}
	})
	// How guests rated the parts of their stay, only where a hotel has enough.
	parts := make([]map[string]partRow, len(list))
	for i, h := range list {
		parts[i] = map[string]partRow{}
		if h.Rating <= 0 {
			continue
		}
		if sp, err := s.reviewSpread(ctx, h.ID); err == nil {
			for _, p := range sp.Parts {
				parts[i][p.Name] = p
			}
		}
	}
	for _, p := range reviewParts {
		x, some := compareRow{Name: p.Name + ", rated by guests"}, false
		for i := range list {
			if got, ok := parts[i][p.Name]; ok {
				some = true
				x.Cells = append(x.Cells, compareCell{Text: got.Avg + " out of 5", Sub: fmt.Sprintf("%d ratings", got.Many), Known: true})
			} else {
				x.Cells = append(x.Cells, unknown("Too few ratings"))
			}
		}
		if some {
			rows = append(rows, x)
		}
	}
	// What the hotels answered themselves (T194). A question about something
	// on the amenities list takes that row's place, so nothing shows twice.
	ids := make([]int64, len(list))
	for i, h := range list {
		ids[i] = h.ID
	}
	facts, err := s.factsOf(ctx, ids)
	if err != nil {
		s.log.Error("compare facts", "err", err)
	}
	answered := func(i int) bool {
		return err == nil && slices.ContainsFunc(list, func(h compareHotel) bool { return facts[h.ID][i].Known() })
	}
	for i, f := range guide.Facilities {
		if q := slices.IndexFunc(factAsks, func(a factAsk) bool { return a.facility == f.Key }); q >= 0 && answered(q) {
			continue
		}
		if slices.ContainsFunc(list, func(h compareHotel) bool { return h.has&(1<<i) != 0 }) {
			row(f.Name, func(h compareHotel) compareCell {
				if h.has&(1<<i) != 0 {
					return compareCell{Text: "Yes", Known: true, Good: true}
				}
				return unknown("Not listed")
			})
		}
	}
	for i, a := range factAsks {
		if !answered(i) {
			continue
		}
		row(a.Name, func(h compareHotel) compareCell {
			f := facts[h.ID][i]
			switch {
			case f.Known():
				return compareCell{Text: f.Words(), Sub: "Hotel’s answer, " + f.Month(), Known: true, Good: f.Answer == "yes"}
			case !f.Clash && h.has&factBit(a.facility) != 0:
				return compareCell{Text: "Yes", Sub: "On the hotel’s list", Known: true, Good: true}
			}
			return unknown("Not answered. Ask the hotel")
		})
	}
	return rows
}

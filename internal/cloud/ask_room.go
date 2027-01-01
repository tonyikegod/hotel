package cloud

import (
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// A listed hotel can't be booked here, but its page is never a dead end
// (T244). The guest gives the dates once and gets two honest ways on: a
// message to this hotel, written out and sent by the guest from their own
// phone, and hotels close by that can be booked online now. Nothing is sent
// or kept by us, and nothing on the page is called a booking.

const (
	insteadKm   = 15.0 // how far "close by" is
	insteadMost = 3
)

// roomAsk is the form on a listed hotel's page and the message it makes.
type roomAsk struct {
	CheckIn, CheckOut, Today string
	Adults, Children, Rooms  int
	Ready, Bad               bool   // the dates were given; they can't be used
	When, Who                string // of a ready message
	Text, WhatsApp, SMS      string // WhatsApp and SMS only for a mobile number
}

// askRoom reads the dates of a listed hotel's page.
func (s *Server) askRoom(q url.Values, h guide.Detail) (a roomAsk, stay hotel.StayWanted, dated bool) {
	now := s.now().In(lagos())
	a = roomAsk{Today: lagosDate(now), CheckIn: lagosDate(now), CheckOut: lagosDate(now.AddDate(0, 0, 1)), Adults: 1, Rooms: 1}
	stay, dated = s.stayWanted(q)
	if !dated {
		a.Bad = q.Get("check_in") != "" || q.Get("check_out") != ""
		return a, stay, false
	}
	a.CheckIn, a.CheckOut, a.Adults, a.Children, a.Rooms, a.Ready = stay.CheckIn, stay.CheckOut, stay.Adults, stay.Children, stay.Rooms, true
	a.When, a.Who = shortDay(stay.CheckIn)+" to "+shortDay(stay.CheckOut), partyWords(stay)
	nights := stayNights(stay)
	n := strconv.Itoa(nights) + " nights"
	if nights == 1 {
		n = "1 night"
	}
	rooms := "a room"
	if stay.Rooms > 1 {
		rooms = strconv.Itoa(stay.Rooms) + " rooms"
	}
	a.Text = "Hello " + h.Name + ", do you have " + rooms + " from " + fullDay(stay.CheckIn) + " to " + fullDay(stay.CheckOut) + " (" + n + ") for " + peopleWords(stay) +
		"? How much is it in all? I found you on " + Brand() + ": " + s.cfg.PublicURL + h.URL
	if to := mobile(h.Phone); to != "" {
		a.SMS, a.WhatsApp = to, strings.TrimPrefix(to, "+")
	}
	return a, stay, true
}

func fullDay(date string) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.Format("Mon 2 January 2006")
}

// partyWords is who stays: "2 adults, 1 child, 2 rooms".
func partyWords(w hotel.StayWanted) string {
	out := peopleWords(w)
	if w.Rooms > 1 {
		out += ", " + strconv.Itoa(w.Rooms) + " rooms"
	}
	return out
}

func peopleWords(w hotel.StayWanted) string {
	out := strconv.Itoa(w.Adults) + " adult"
	if w.Adults != 1 {
		out += "s"
	}
	if w.Children == 1 {
		out += ", 1 child"
	} else if w.Children > 1 {
		out += ", " + strconv.Itoa(w.Children) + " children"
	}
	return out
}

// bookInstead is up to three hotels that take online bookings now, close to a
// listed one: by distance when its exact place was checked, otherwise in the
// same town. With dates, only those with a room for the whole stay.
func (s *Server) bookInstead(h guide.Detail, town string, stay hotel.StayWanted, dated bool) (list []listing, near bool) {
	near = h.Lat != 0 && !h.Roughly
	for _, x := range s.current() {
		if !x.Open {
			continue
		}
		if near {
			if x.Distance = guide.Km(h.Lat, h.Lng, x.Lat, x.Lng); x.Distance > insteadKm {
				continue
			}
		} else if town == "" || guide.State(x.State) != guide.State(h.State) || !strings.EqualFold(x.City, town) {
			continue
		}
		if dated {
			if x.Fit = s.fitOf(x, stay); x.Fit.State != hotel.StayFree {
				continue
			}
			x.Price = x.Fit.RateKobo
		}
		list = append(list, x)
	}
	if near {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Distance < list[j].Distance })
	}
	return list[:min(len(list), insteadMost)], near
}

func mustQuery(q string) url.Values { v, _ := url.ParseQuery(q); return v }

// stayQuery is the guest's dates and party to take along to the next page, or
// nothing when they gave none that can be used.
func stayQuery(w hotel.StayWanted, dated bool) string {
	if !dated {
		return ""
	}
	v := url.Values{"check_in": {w.CheckIn}, "check_out": {w.CheckOut}}
	for k, n := range map[string][2]int{"adults": {w.Adults, 1}, "children": {w.Children, 0}, "rooms": {w.Rooms, 1}} {
		if n[0] != n[1] {
			v.Set(k, strconv.Itoa(n[0]))
		}
	}
	return v.Encode()
}

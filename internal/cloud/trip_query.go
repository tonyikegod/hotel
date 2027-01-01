package cloud

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// A question in words becomes the search form's own fields (T118, T210): the
// dates, people and money in it are read by the directory (guide/trip.go),
// and what follows "with" becomes ticked facilities. The visitor sees and can
// change each of them, and a shared link shows the same dates to everybody.
var (
	tripStart = regexp.MustCompile(`(?i)^hotels? (?:in|at|around|for) (.+)$`)
	tripWith  = regexp.MustCompile(`(?i) with (.+)$`)
	tripJoin  = regexp.MustCompile(`(?i) *, *| and | & `)
)

var tripFeatures = map[string]string{
	"wi-fi": "wifi", "wifi": "wifi", "wi fi": "wifi", "parking": "parking", "car park": "parking",
	"pool": "pool", "swimming pool": "pool", "ac": "ac", "air conditioning": "ac",
	"restaurant": "restaurant", "gym": "gym", "bar": "bar", "power backup": "power", "backup power": "power",
	"event space": "events",
}

// readTrip reads the stay in a question. The names of the hotels that take
// bookings and of those in the directory are never taken apart.
func (s *Server) readTrip(q string) guide.Trip {
	now := s.now().In(lagos())
	names := s.joinedNow().names
	ours := func(key string) bool { return names[key] }
	if guideOn() && s.guide != nil {
		if t, err := s.guide.Trip(context.Background(), clip(q, 240), now, ours); err == nil {
			return t
		}
	}
	return guide.ReadTrip(clip(q, 240), now, ours)
}

// tripLink returns a shareable search using the existing form fields, or ""
// when there is nothing to fill in. A field that already says something else
// is never changed: the ordinary search then answers.
func tripLink(q url.Values, t guide.Trip) string {
	if len(q["q"]) != 1 || len(q.Get("q")) > 240 || q.Has("lat") || q.Has("lng") {
		return ""
	}
	v := url.Values{}
	for _, key := range listKeys {
		if len(q[key]) > 1 && key != "has" {
			return ""
		}
		v.Set(key, q.Get(key))
	}
	filled := false
	set := func(key, value, normal string) bool { // normal is what the form sends by itself
		if value == "" || value == "0" {
			return true
		}
		if old := v.Get(key); old != "" && old != normal && old != value {
			return false
		}
		v.Set(key, value)
		filled = true
		return true
	}
	if !set("check_in", t.In, "") || !set("check_out", t.Out, "") || !set("adults", strconv.Itoa(t.Adults), "1") || !set("children", strconv.Itoa(t.Children), "0") ||
		!set("rooms", strconv.Itoa(t.Rooms), "1") || !set("min", strconv.FormatInt(t.Min, 10), "") || !set("max", strconv.FormatInt(t.Max, 10), "") {
		return ""
	}
	if in, err := time.Parse("2006-01-02", v.Get("check_in")); err == nil && t.Nights > 0 && v.Get("check_out") == "" { // the day came from the form
		v.Set("check_out", in.AddDate(0, 0, t.Nights).Format("2006-01-02"))
		filled = true
	}
	if low, err := priceBound(v.Get("min")); err != nil || v.Get("max") != "" && low > atoi64(v.Get("max"))*100 {
		return ""
	}
	words := t.Left()
	has := append([]string(nil), q["has"]...)
	said := " " + strings.ToLower(words) + " "
	if x := tripWith.FindStringSubmatch(words); x != nil && !strings.Contains(said, " except ") && !strings.Contains(said, " excluding ") {
		known := true
		var keys []string
		for _, feature := range tripJoin.Split(strings.ToLower(x[1]), -1) {
			key, ok := tripFeatures[strings.TrimPrefix(feature, "a ")]
			known = known && ok
			keys = append(keys, key)
		}
		if known {
			has, filled = append(has, keys...), true
			words = strings.TrimSuffix(words, x[0])
		}
	}
	if !filled {
		return ""
	}
	if m := tripStart.FindStringSubmatch(words); m != nil && !strings.HasPrefix(strings.ToLower(m[1])+" ", "me ") {
		words = m[1]
	}
	_, keys := guide.Wanted(has)
	v.Set("has", keys)
	v.Set("q", words)
	return pageURL("/find", v, 1)
}

func atoi64(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

// sayTrip puts on the page what was said about the stay and couldn't be used.
func sayTrip(d map[string]any, asked url.Values, t guide.Trip) {
	var notes []string
	switch {
	case t.OddDate != "":
		notes = append(notes, "We didn’t understand the dates in “"+t.OddDate+"”. Choose your check-in and check-out days above.")
	case t.Nights > 0 && asked.Get("check_in") == "":
		notes = append(notes, "You said "+nightsN(t.Nights)+". Choose your check-in day to see which rooms are free.")
	case t.In != "" && asked.Get("check_in") != "" && t.In != asked.Get("check_in"):
		notes = append(notes, "Your words and the dates above don’t agree. We used the dates above.")
	}
	if t.OddPrice != "" {
		notes = append(notes, "We didn’t understand the price “"+t.OddPrice+"”. Write it in full, such as 20,000.")
	}
	if t.OddParty != "" {
		notes = append(notes, "We didn’t understand how many people are coming. Choose it above.")
	}
	if t.Group > 0 {
		notes = append(notes, "For a big group, call the hotel: one search here is for up to 20 adults and 5 rooms.")
	}
	d["Notes"] = notes
}

func nightsN(n int) string {
	if n == 1 {
		return "1 night"
	}
	return strconv.Itoa(n) + " nights"
}

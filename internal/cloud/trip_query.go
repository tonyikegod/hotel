package cloud

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// Only complete phrases following a destination become filters. Never pass a
// price or guest count to the fuzzy name matcher as if it were a place.
var (
	tripStart  = regexp.MustCompile(`(?i)^hotels? (?:in|at|around) (.+)$`)
	tripWhen   = regexp.MustCompile(`(?i) (tonight|tomorrow|this weekend)$`)
	tripPrice  = regexp.MustCompile(`(?i) (under|below|up to|max) (?:₦|ngn|n)? *([1-9][0-9]{0,2}(?:,[0-9]{3}){1,2}|[1-9][0-9]{0,8})(k)?(?: per night| a night)?$`)
	tripPeople = regexp.MustCompile(`(?i) for ([1-9]|1[0-9]|20) adults?$`)
	tripWith   = regexp.MustCompile(`(?i) with (.+)$`)
	tripJoin   = regexp.MustCompile(`(?i) *, *| and | & `)
)

var tripFeatures = map[string]string{
	"wi-fi": "wifi", "wifi": "wifi", "wi fi": "wifi", "parking": "parking", "car park": "parking",
	"pool": "pool", "swimming pool": "pool", "ac": "ac", "air conditioning": "ac",
	"restaurant": "restaurant", "gym": "gym", "bar": "bar", "power backup": "power", "backup power": "power",
	"event space": "events",
}

// tripLink returns a shareable search using the existing form fields.
// Relative dates become absolute in Nigeria before bookmarks or pagination.
// Conflicts and incomplete phrases stay untouched for ordinary search.
func tripLink(q url.Values, now time.Time) string {
	if len(q["q"]) != 1 || len(q.Get("q")) > 240 || q.Has("lat") || q.Has("lng") {
		return ""
	}
	words := strings.Join(strings.Fields(q.Get("q")), " ")
	m := tripStart.FindStringSubmatch(words)
	if m == nil {
		return ""
	}
	place := m[1]
	v := url.Values{}
	for _, key := range listKeys {
		if len(q[key]) > 1 && key != "has" {
			return ""
		}
		v.Set(key, q.Get(key))
	}
	has := append([]string(nil), q["has"]...)
	changed, people := false, false
	for {
		switch {
		case tripWhen.MatchString(place):
			if v.Get("check_in") != "" || v.Get("check_out") != "" {
				return ""
			}
			x := tripWhen.FindStringSubmatch(place)
			day := now.In(lagos())
			nights := 1
			switch strings.ToLower(x[1]) {
			case "tomorrow":
				day = day.AddDate(0, 0, 1)
			case "this weekend":
				days := (5 - int(day.Weekday()) + 7) % 7
				if day.Weekday() == time.Saturday {
					days = 0
				} else {
					nights = 2
				}
				day = day.AddDate(0, 0, days)
			}
			v.Set("check_in", lagosDate(day))
			v.Set("check_out", lagosDate(day.AddDate(0, 0, nights)))
			place = strings.TrimSuffix(place, x[0])
		case tripPrice.MatchString(place):
			if v.Get("max") != "" {
				return ""
			}
			x := tripPrice.FindStringSubmatch(place)
			price, _ := strconv.ParseInt(strings.ReplaceAll(x[2], ",", ""), 10, 64)
			if x[3] != "" {
				price *= 1000
			}
			if strings.EqualFold(x[1], "under") || strings.EqualFold(x[1], "below") {
				price--
			}
			min, err := priceBound(v.Get("min"))
			if price < 1 || err != nil || price*100 < min {
				return ""
			}
			v.Set("max", strconv.FormatInt(price, 10))
			place = strings.TrimSuffix(place, x[0])
		case tripPeople.MatchString(place):
			if people || (v.Get("adults") != "" && v.Get("adults") != "1") {
				return ""
			}
			x := tripPeople.FindStringSubmatch(place)
			people = true
			v.Set("adults", x[1])
			place = strings.TrimSuffix(place, x[0])
		case tripWith.MatchString(place):
			x := tripWith.FindStringSubmatch(place)
			for _, feature := range tripJoin.Split(strings.ToLower(x[1]), -1) {
				key, ok := tripFeatures[strings.TrimPrefix(feature, "a ")]
				if !ok {
					return ""
				}
				has = append(has, key)
			}
			place = strings.TrimSuffix(place, x[0])
		default:
			if !changed || place == "" || len(place) > 100 {
				return ""
			}
			_, keys := guide.Wanted(has)
			v.Set("has", keys)
			v.Set("q", place)
			return pageURL("/find", v, 1)
		}
		changed = true
	}
}

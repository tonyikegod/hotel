package cloud

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"hms/internal/guide"
)

// Only complete phrases following a destination become filters. For shorthand
// without "hotels in", require a known place to avoid splitting hotel names.
var (
	tripStart  = regexp.MustCompile(`(?i)^hotels? (?:in|at|around) (.+)$`)
	tripWhen   = regexp.MustCompile(`(?i) (tonight|tomorrow|this weekend)$`)
	tripPrice  = regexp.MustCompile(`(?i) (under|below|up to|max) (?:₦|ngn|n)? *([1-9][0-9]{0,2}(?:,[0-9]{3}){1,2}|[1-9][0-9]{0,8})(k)?(?: per night| a night)?$`)
	tripPeople = regexp.MustCompile(`(?i) for ([1-9]|1[0-9]|20) adults?(?: and ([1-9]|1[0-9]|20) (?:child|children|kids?))?$`)
	tripLength = regexp.MustCompile(`(?i) for ([1-9][0-9]{0,2}) nights?$`)
	tripWith   = regexp.MustCompile(`(?i) with (.+)$`)
	tripJoin   = regexp.MustCompile(`(?i) *, *| and | & `)
)

var tripFeatures = map[string]string{
	"wi-fi": "wifi", "wifi": "wifi", "wi fi": "wifi", "parking": "parking", "car park": "parking",
	"pool": "pool", "swimming pool": "pool", "ac": "ac", "air conditioning": "ac",
	"restaurant": "restaurant", "gym": "gym", "bar": "bar", "power backup": "power", "backup power": "power",
	"event space": "events",
}

func knownTripPlace(name string) bool {
	if guide.State(name) != "" && !strings.ContainsAny(name, "0123456789") {
		return true
	}
	for _, city := range cities {
		if strings.EqualFold(name, city.City) {
			return true
		}
	}
	return false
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
	place := words
	if m != nil {
		place = m[1]
	} else if !strings.Contains(words, " ") {
		return ""
	}
	v := url.Values{}
	for _, key := range listKeys {
		if len(q[key]) > 1 && key != "has" {
			return ""
		}
		v.Set(key, q.Get(key))
	}
	has := append([]string(nil), q["has"]...)
	changed, people := false, false
	var nights int
	var when string
	for {
		switch {
		case tripWhen.MatchString(place):
			if when != "" || v.Get("check_in") != "" || v.Get("check_out") != "" {
				return ""
			}
			x := tripWhen.FindStringSubmatch(place)
			when = strings.ToLower(x[1])
			place = strings.TrimSuffix(place, x[0])
		case tripLength.MatchString(place):
			if nights != 0 {
				return ""
			}
			x := tripLength.FindStringSubmatch(place)
			nights, _ = strconv.Atoi(x[1])
			if nights > 365 {
				return ""
			}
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
			if x[2] != "" {
				if children := v.Get("children"); children != "" && children != "0" && children != x[2] {
					return ""
				}
				v.Set("children", x[2])
			}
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
			if !changed || place == "" || len(place) > 100 || (m == nil && !knownTripPlace(place)) {
				return ""
			}
			// A duration alone does not tell us when the guest will arrive.
			if nights > 0 && (when == "" || when == "this weekend") {
				return ""
			}
			if when != "" {
				start := now.In(lagos())
				switch when {
				case "tomorrow":
					start = start.AddDate(0, 0, 1)
				case "this weekend":
					if start.Weekday() != time.Saturday {
						start = start.AddDate(0, 0, (5-int(start.Weekday())+7)%7)
						nights = 2
					}
				}
				v.Set("check_in", lagosDate(start))
				v.Set("check_out", lagosDate(start.AddDate(0, 0, max(nights, 1))))
			}
			_, keys := guide.Wanted(has)
			v.Set("has", keys)
			v.Set("q", place)
			return pageURL("/find", v, 1)
		}
		changed = true
	}
}

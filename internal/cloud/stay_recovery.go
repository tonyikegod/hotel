package cloud

import (
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"hms/internal/guide"
	"hms/internal/hotel"
)

// Stay recovery deliberately uses the same inventory and facility facts as
// the directory. It never treats unknown inventory as a vacancy, extends the
// radius silently, or drops any advertised, filterable facility.
const recoveryRadiusKM = 3.5
const recoveryLimit = 3

type recoveryHotel struct {
	Name, Area, City, URL, Distance string
	Verified                        bool
	Fit                             hotel.StayFit
	Facilities                      []string
}

type stayRecovery struct {
	Alternatives             []recoveryHotel
	Required                 []string
	NextIn, NextOut, NextURL string
	NextTotal                int64
}

func recoveryURL(base string, w hotel.StayWanted, rooms int, facilities string) string {
	q := url.Values{
		"check_in": {w.CheckIn}, "check_out": {w.CheckOut},
		"adults": {strconv.Itoa(w.Adults)}, "children": {strconv.Itoa(w.Children)},
		"rooms": {strconv.Itoa(rooms)},
	}
	if facilities != "" {
		q.Set("has", facilities)
	}
	return base + "?" + q.Encode() + "#rooms"
}

func recoveryPin(h listing) bool {
	return !math.IsNaN(h.Lat) && !math.IsNaN(h.Lng) &&
		math.Abs(h.Lat) <= 90 && math.Abs(h.Lng) <= 180 &&
		(h.Lat != 0 || h.Lng != 0)
}

// An affirmative detailed answer is more precise than a general amenity.
// For example, Wi-Fi in rooms isn't interchangeable with lobby Wi-Fi;
// a paid breakfast isn't the same as breakfast included.
func recoveryFactBits(pairs string) (bits uint64) {
	for _, pair := range strings.Split(pairs, ",") {
		code, answer, _ := strings.Cut(pair, " ")
		for i, f := range factAsks {
			if f.Code == code && (answer == "yes" || answer == "paid" && code != "breakfast") {
				bits |= 1 << i
			}
		}
	}
	return
}

func recoveryFacilityNames(bits int, facts uint64) []string {
	names := guide.Names(bits)
	for i, f := range factAsks {
		if facts&(1<<i) != 0 && !slices.Contains(names, f.Name) {
			names = append(names, f.Name)
		}
	}
	return names
}

// recoverStay is only called for a stay the original hotel cannot currently
// offer (or a paused booking). The caller provides the full original party
// and dates. The catalogue is an immutable snapshot; no candidate hotel DB
// is opened, and the real booking still checks the authoritative inventory.
func (s *Server) recoverStay(id int64, w hotel.StayWanted, wanted []string, originalOpen bool) *stayRecovery {
	list := s.current()
	var source listing
	for _, h := range list {
		if h.ID == id {
			source = h
			break
		}
	}
	if source.ID == 0 || !recoveryPin(source) {
		return nil
	}
	required, _ := guide.Wanted(wanted)
	required |= source.has
	var keys []string
	for i, f := range guide.Facilities {
		if required&(1<<i) != 0 {
			keys = append(keys, f.Key)
		}
	}
	_, facilities := guide.Wanted(keys)
	result := &stayRecovery{Required: recoveryFacilityNames(required, source.recoveryFacts)}
	if originalOpen {
		if o, ok := s.openNights(id); ok {
			switch o.Fit(w).State {
			case hotel.StayFree:
				// The source has a suitable stay after all (possibly several
				// rooms). Don't divert a guest unnecessarily.
				return nil
			case hotel.StayFull:
				in, out := o.Next(w)
				if in != "" && out != "" {
					next := w
					next.CheckIn, next.CheckOut = in, out
					if f := o.Fit(next); f.State == hotel.StayFree {
						result.NextIn, result.NextOut, result.NextTotal = in, out, f.TotalKobo
						result.NextURL = recoveryURL(source.Link, next, f.Rooms, facilities)
					}
				}
			}
		}
	}

	var matches []listing
	for _, h := range list {
		if h.ID == id || !h.Open || !recoveryPin(h) || h.has&required != required || h.recoveryFacts&source.recoveryFacts != source.recoveryFacts {
			continue
		}
		h.Distance = haversine(source.Lat, source.Lng, h.Lat, h.Lng)
		if h.Distance > recoveryRadiusKM {
			continue
		}
		h.Fit = s.fitOf(h, w)
		if h.Fit.State == hotel.StayFree {
			matches = append(matches, h)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.Distance != b.Distance {
			return a.Distance < b.Distance
		}
		if a.Verified != b.Verified {
			return a.Verified
		}
		if a.Fit.TotalKobo != b.Fit.TotalKobo {
			return a.Fit.TotalKobo < b.Fit.TotalKobo
		}
		return a.ID < b.ID
	})
	for _, h := range matches[:min(len(matches), recoveryLimit)] {
		result.Alternatives = append(result.Alternatives, recoveryHotel{
			Name: h.Name, Area: h.Area, City: h.City,
			URL:      recoveryURL(h.Link, w, h.Fit.Rooms, facilities),
			Distance: strconv.FormatFloat(h.Distance, 'f', 2, 64),
			Verified: h.Verified, Fit: h.Fit, Facilities: recoveryFacilityNames(h.has, h.recoveryFacts),
		})
	}
	return result
}

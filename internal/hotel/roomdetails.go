package hotel

// What guests see about a room type and the hotel's house rules (T63):
// one list of codes and plain words, shared by the staff app, the owner
// dashboard and the booking page.

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// Choice is a code and the words people see for it.
type Choice struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// RoomFeatures are the things a room type can have, in the order shown.
var RoomFeatures = []Choice{
	{"ac", "Air conditioning"}, {"wifi", "Wi-Fi"}, {"tv", "TV"}, {"fridge", "Fridge"},
	{"bathroom", "Own bathroom"}, {"hot_water", "Hot water"}, {"desk", "Work desk"}, {"balcony", "Balcony"},
}

// BedTypes are the bed sizes a room type can have.
var BedTypes = []Choice{
	{"single", "Single bed"}, {"double", "Double bed"}, {"queen", "Queen bed"}, {"king", "King bed"},
	{"twin", "Two single beds"},
}

// HouseRules are the rules a hotel says yes or no to on its booking page.
var HouseRules = []Choice{
	{"smoking", "Smoking in rooms"}, {"pets", "Pets"}, {"parties", "Parties and loud music"},
	{"visitors", "Visitors in rooms"}, {"outside_food", "Outside food and drinks"}, {"children", "Children"},
}

// Answers to a house rule. A rule with no answer isn't shown.
const (
	RuleAllowed    = "allowed"
	RuleNotAllowed = "not_allowed"
)

// RoomDescriptionMax is the longest room type description, in characters.
const RoomDescriptionMax = 300

// LabelOf finds a code's words in a list ("" when unknown).
func LabelOf(list []Choice, code string) string {
	for _, c := range list {
		if c.Code == code {
			return c.Label
		}
	}
	return ""
}

// cleanRoomDetails checks a room type's description, bed and features, and
// puts the features in the usual order without repeats.
func cleanRoomDetails(rt *RoomType) error {
	rt.Description = strings.TrimSpace(rt.Description)
	if n := utf8.RuneCountInString(rt.Description); n > RoomDescriptionMax {
		return invalid("keep the room description under %d characters (it has %d)", RoomDescriptionMax, n)
	}
	rt.Bed = strings.TrimSpace(rt.Bed)
	if rt.Bed != "" && LabelOf(BedTypes, rt.Bed) == "" {
		return invalid("unknown bed size %q", rt.Bed)
	}
	order := map[string]int{}
	for i, c := range RoomFeatures {
		order[c.Code] = i
	}
	seen := map[string]bool{}
	out := []string{} // an empty list, never null, in the answer
	for _, f := range rt.Features {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		if _, ok := order[f]; !ok {
			return invalid("unknown room feature %q", f)
		}
		seen[f] = true
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return order[out[i]] < order[out[j]] })
	rt.Features = out
	return nil
}

// joinFeatures and splitFeatures store features as "ac,wifi,tv".
func joinFeatures(f []string) string { return strings.Join(f, ",") }

func splitFeatures(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// CleanHouseRules keeps known rules answered "allowed" or "not_allowed".
func CleanHouseRules(in map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range in {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if LabelOf(HouseRules, k) == "" {
			return nil, invalid("unknown house rule %q", k)
		}
		if v != RuleAllowed && v != RuleNotAllowed {
			return nil, invalid("a house rule is %q or %q", RuleAllowed, RuleNotAllowed)
		}
		out[k] = v
	}
	return out, nil
}

package cloud

import (
	"regexp"
	"strings"
	"unicode"
)

// The first look at a job post (T152): plain rules, read by the console in
// plain words. It never takes a post down. "hold" keeps it back until a person
// looks, only for what a real post doesn't ask; "check" shows it and lists it
// for a person.

type scanRule struct {
	re   *regexp.Regexp
	why  string
	hold bool
}

var scanRules = []scanRule{
	{regexp.MustCompile(`(?i)\b(registration|application|processing|training|form|uniform|interview|employment|medical|clearance|agent|agency)\s+(fees?|charges?|payment|deposit|money)\b`), "Asks for a fee", true},
	{regexp.MustCompile(`(?i)\b(pay|buy|purchase|deposit|send)\s+(for\s+|a\s+|an\s+|the\s+|your\s+|us\s+|me\s+|some\s+)*(\S+\s+)?(forms?|fees?|uniforms?|training|registration|airtime|recharge card|gift cards?|money)\b`), "Asks people to pay or send something", true},
	{regexp.MustCompile(`(?i)\b(bvn|otp|atm (card|pin)|card (number|pin|details)|bank (pin|password|login)|internet banking)\b`), "Asks for bank secrets", true},
	{regexp.MustCompile(`(?i)\b(escorts?|hook\s?-?ups?|sex|sexual|nudes?|runs girls?|olosho|sugar (mummy|daddy))\b`), "Sexual words", true},
	{regexp.MustCompile(`(?i)https?://|\bwww\.|\bbit\.ly|\bt\.me/|\bwa\.me/|\btelegram\b|\bwhatsapp (group|link)\b`), "Sends people to a link or a group", false},
	{regexp.MustCompile(`(?i)[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}`), "An email address in the text", false},
	{regexp.MustCompile(`(?i)\b(forex|crypto|bitcoin|investments?|investors?|network marketing|mlm|double your|earn .{0,20}(daily|weekly|per day|a day)|work from home)\b`), "Sounds like an investment or quick-money offer", false},
	{regexp.MustCompile(`(?i)\b(abroad|overseas|dubai|qatar|oman|lebanon|saudi|visa|passport)\b`), "Work or travel abroad", false},
	{regexp.MustCompile(`(?i)\b(beautiful|pretty|sexy|attractive|hot)\s+(young\s+)?(girls?|lad(y|ies)|females?|wom[ae]n)\b`), "Asks for looks", false},
	{regexp.MustCompile(`(?i)\b(1[0-7]|under\s?18)\s?-?\s?(years?|yrs?)(\s?-?\s?old)?\b\s*(girls?|boys?|and above|old)?`), "May be about someone under 18", false},
}

// notAsked finds words that turn a warning round: "we never ask for a fee".
var notAsked = regexp.MustCompile(`(?i)\b(no|not|never|without|free|don['’]?t|do not|won['’]?t|will not|zero|nothing|beware|avoid)\b`)

// ours is a hotel paying for something itself: "we pay for uniforms".
var ours = regexp.MustCompile(`(?i)\b(we|hotel|management|company|employer)( will| also|'ll)*\s+$`)

// experience isn't an age: "10 years in hotels".
var experience = regexp.MustCompile(`(?i)^\s*(of\s+)?(experience|exp\b|in\b|as\b|at\b|working|with\b)`)

// scanPost reads a post's words. pay is the most a month, in kobo.
func scanPost(title, details string, pay int64, manager bool) (verdict string, why []string) {
	text := title + ". " + details
	hold := false
	for _, r := range scanRules {
		for _, at := range r.re.FindAllStringIndex(text, -1) {
			from := strings.LastIndexAny(text[:at[0]], ".!?;\n") + 1
			if r.hold && (notAsked.MatchString(text[from:at[1]]) || ours.MatchString(text[from:at[0]])) {
				continue
			}
			if strings.HasPrefix(r.why, "May be about someone") && experience.MatchString(text[at[1]:]) {
				continue
			}
			why, hold = append(why, r.why), hold || r.hold
			break
		}
	}
	if phoneLike.MatchString(text) {
		why = append(why, "A phone number in the text")
	}
	if limit := int64(1_000_000_00); pay > limit && !manager {
		why = append(why, "Very high pay for this work")
	}
	letters, capitals := 0, 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				capitals++
			}
		}
	}
	if letters > 60 && capitals*10 > letters*7 {
		why = append(why, "Almost all capital letters")
	}
	switch {
	case hold:
		return "hold", why
	case len(why) > 0:
		return "check", why
	}
	return "ok", nil
}

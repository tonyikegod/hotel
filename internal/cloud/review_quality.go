package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// What reviews say together, all of them on a page of their own, and
// "something is wrong with this review" (T189).

// reviewPart is one part of a stay a guest may rate. The column names are
// fixed here and never come from a request.
type reviewPart struct{ Key, Name string }

var reviewParts = []reviewPart{{"clean", "Cleanliness"}, {"staff", "Staff"}, {"comfort", "Room comfort"}, {"place", "Location"}, {"facilities", "Facilities"}, {"value", "Value for money"}}

// reviewWhy is what may be wrong with a review. "It is bad for us" is not one.
var reviewWhy = []reviewPart{{"private", "It has someone’s private details"}, {"abuse", "It is abusive or threatening"}, {"fake", "The person didn’t stay here"}, {"other_hotel", "It is about another hotel"}, {"other", "Something else"}}

// enoughReviews is how many ratings an average needs: fewer says more about
// one guest than about the hotel.
const enoughReviews = 3

type starRow struct{ Stars, Many int }
type partRow struct {
	Name string
	Avg  string // "4.3"
	Tens int    // 43 of 50, for the bar
	Many int
}

// reviewSpread is every review still shown, counted.
type reviewSpread struct {
	Many  int
	Avg   string // empty below enoughReviews
	Stars []starRow
	Parts []partRow // only those with enough ratings
}

func tenths(sum, n int) int { return (sum*10*2 + n) / (2 * n) } // rounded half up, no floats
func oneDecimal(t int) string {
	return strconv.Itoa(t/10) + "." + strconv.Itoa(t%10)
}

func (s *Server) reviewSpread(ctx context.Context, tenantID int64) (reviewSpread, error) {
	q := `SELECT count(*),coalesce(sum(rating),0)`
	for n := 5; n >= 1; n-- {
		q += fmt.Sprintf(`,coalesce(sum(rating=%d),0)`, n)
	}
	for _, p := range reviewParts {
		q += `,coalesce(sum(` + p.Key + `),0),coalesce(sum(` + p.Key + `>0),0)`
	}
	var many, sum int
	var by [5]int
	parts := make([][2]int, len(reviewParts))
	to := []any{&many, &sum}
	for i := range by {
		to = append(to, &by[i])
	}
	for i := range parts {
		to = append(to, &parts[i][0], &parts[i][1])
	}
	out := reviewSpread{}
	if err := s.control.db.QueryRowContext(ctx, q+` FROM stay_reviews WHERE tenant_id=? AND rating IS NOT NULL AND removed=0`, tenantID).Scan(to...); err != nil {
		return out, err
	}
	out.Many = many
	if many < enoughReviews {
		return out, nil
	}
	out.Avg = oneDecimal(tenths(sum, many))
	for i, n := range by {
		out.Stars = append(out.Stars, starRow{5 - i, n})
	}
	for i, p := range parts {
		if p[1] >= enoughReviews {
			t := tenths(p[0], p[1])
			out.Parts = append(out.Parts, partRow{reviewParts[i].Name, oneDecimal(t), t, p[1]})
		}
	}
	return out, nil
}

const reviewsPage = 10

// topicReviews is how many of the newest reviews are looked through for
// topics and words. The page says so when a hotel has more.
const topicReviews = 1000

// reviewTopics are things guests here write about, found by the words they
// use. It says a review mentions something, never whether it was good or bad.
var reviewTopics = []struct {
	Key, Name string
	Words     []string
}{
	{"power", "Light and generator", []string{"light", "power", "electricity", "generator", "gen", "nepa", "solar", "inverter"}},
	{"water", "Water", []string{"water", "shower", "heater", "bathroom", "toilet"}},
	{"clean", "Cleanliness", []string{"clean", "cleaned", "cleaning", "cleanliness", "neat", "tidy", "dirty", "dust", "dusty", "smell", "smelly", "cockroach", "cockroaches", "mosquito", "mosquitoes"}},
	{"staff", "Staff", []string{"staff", "receptionist", "reception", "service", "manager", "polite", "rude", "friendly", "welcoming"}},
	{"food", "Food and breakfast", []string{"food", "breakfast", "restaurant", "meal", "meals", "kitchen", "lunch", "dinner"}},
	{"noise", "Noise", []string{"noise", "noisy", "loud", "quiet", "peaceful", "music"}},
	{"wifi", "Wi-Fi", []string{"wifi", "wi-fi", "internet", "network"}},
	{"safe", "Security and parking", []string{"security", "secure", "safe", "safety", "parking", "park", "gate"}},
}

type topicCount struct {
	Key, Name string
	Many      int
}

func reviewWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && !unicode.Is(unicode.Mn, r)
	})
}

// mentions says whether a review is about a topic, and has a word (or the
// start of one) a guest typed. Both empty is yes.
func mentions(comment, topic, word string) bool {
	if topic != "" {
		has := false
		words := reviewWords(comment)
		for _, x := range reviewTopics {
			if x.Key == topic {
				has = slices.ContainsFunc(words, func(w string) bool { return slices.Contains(x.Words, w) })
			}
		}
		if !has {
			return false
		}
	}
	for _, typed := range reviewWords(word) {
		if !slices.ContainsFunc(reviewWords(comment), func(w string) bool { return strings.HasPrefix(w, typed) }) {
			return false
		}
	}
	return true
}

// countTopics is how many reviews mention each topic, those with none left out.
func countTopics(list []stayReview) []topicCount {
	many := make([]int, len(reviewTopics))
	for _, v := range list {
		words := reviewWords(v.Comment) // once for all the topics
		for i, x := range reviewTopics {
			if slices.ContainsFunc(words, func(w string) bool { return slices.Contains(x.Words, w) }) {
				many[i]++
			}
		}
	}
	var out []topicCount
	for i, x := range reviewTopics {
		if many[i] > 0 {
			out = append(out, topicCount{x.Key, x.Name, many[i]})
		}
	}
	return out
}

// allReviews shows every review of a hotel, newest first, ten at a time.
// The hotel can't choose or reorder them.
func (s *Server) allReviews(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	q := r.URL.Query()
	stars, _ := strconv.Atoi(q.Get("stars"))
	if stars < 1 || stars > 5 {
		stars = 0
	}
	word := strings.TrimSpace(q.Get("q"))
	if l := []rune(word); len(l) > 40 {
		word = string(l[:40])
	}
	about := ""
	for _, x := range reviewTopics {
		if x.Key == q.Get("about") {
			about = x.Key
		}
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(1, min(page, 1000))
	spread, err := s.reviewSpread(r.Context(), t.ID)
	var recent, list []stayReview
	if err == nil {
		recent, err = s.someReviews(r.Context(), t.ID, 0, topicReviews, 0)
	}
	if err == nil && about == "" && word == "" {
		list, err = s.someReviews(r.Context(), t.ID, stars, reviewsPage+1, (page-1)*reviewsPage)
	}
	if err != nil {
		s.log.Error("reviews", "hotel", t.Slug, "err", err)
		s.page(w, http.StatusServiceUnavailable, "message", map[string]any{"Title": "We can't show the reviews now", "Text": "Please try again in a minute."})
		return
	}
	found, topics := 0, countTopics(recent)
	if about != "" || word != "" {
		skip := (page - 1) * reviewsPage
		for _, v := range recent {
			if stars != 0 && v.Rating != stars || !mentions(v.Comment, about, word) {
				continue
			}
			if found++; found > skip && len(list) <= reviewsPage {
				list = append(list, v)
			}
		}
	}
	more := len(list) > reviewsPage
	if more {
		list = list[:reviewsPage]
	}
	// link is this list with one thing changed.
	link := func(key, value string) string {
		v := url.Values{}
		for k, x := range map[string]string{"stars": strconv.Itoa(stars), "about": about, "q": word} {
			if k == key {
				x = value
			}
			if x != "" && x != "0" {
				v.Set(k, x)
			}
		}
		if key == "page" && value != "1" {
			v.Set("page", value)
		}
		if len(v) == 0 {
			return prefix + "/reviews"
		}
		return prefix + "/reviews?" + v.Encode()
	}
	var say []topicSay
	if page == 1 && stars == 0 && about == "" && word == "" {
		say = whatGuestsSay(recent, s.now())
	}
	type pick struct {
		Name, URL string
		Many      int
		On        bool
	}
	var byStars, byTopic []pick
	for _, x := range spread.Stars {
		if x.Many > 0 {
			byStars = append(byStars, pick{starName(x.Stars), link("stars", strconv.Itoa(x.Stars)), x.Many, x.Stars == stars})
		}
	}
	for _, x := range topics {
		byTopic = append(byTopic, pick{x.Name, link("about", x.Key), x.Many, x.Key == about})
	}
	// One address for search engines, and only once there is something to read.
	meta := pageMeta{Title: "Guest reviews of " + t.Name, Description: fmt.Sprintf("%d reviews from guests who stayed at %s.", spread.Many, t.Name), Canonical: s.HotelURL(t.Slug) + "reviews",
		NoIndex: stars > 0 || page > 1 || about != "" || word != "" || spread.Many < enoughReviews}
	s.page(w, http.StatusOK, "reviews", map[string]any{"Meta": meta, "Tenant": t, "Base": prefix + "/", "Spread": spread, "Reviews": list, "Stars": stars, "About": about, "Word": word,
		"Say": say, "Months": sayMonths, "ByStars": byStars, "ByTopic": byTopic, "AnyStars": link("stars", ""), "AnyTopic": link("about", ""), "Found": found, "Newest": topicReviews, "Old": spread.Many > topicReviews,
		"Page": page, "Prev": link("page", strconv.Itoa(page-1)), "Next": link("page", strconv.Itoa(page+1)), "More": more, "Brand": Brand()})
}

func starName(n int) string {
	if n == 1 {
		return "1 star"
	}
	return strconv.Itoa(n) + " stars"
}

// reportReview takes "something is wrong with this review" from anyone.
func (s *Server) reportReview(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex")
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	v, err := s.oneReview(r.Context(), t.ID, id)
	if err != nil {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "That review isn't here", "Text": "It may have been removed already."})
		return
	}
	data := map[string]any{"Tenant": t, "Base": prefix + "/", "Review": v, "Whys": reviewWhy, "Brand": Brand(), "Why": r.FormValue("why"), "Words": r.FormValue("words")}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		if !s.limiter.allow("report-review|" + s.clientIP(r)) {
			status, data["Error"] = http.StatusTooManyRequests, "Too many tries. Please wait a minute."
		} else if err := s.fileReport(r.Context(), v.ID, r.FormValue("why"), r.FormValue("words"), false); err != nil {
			status, data["Error"] = http.StatusBadRequest, strings.ToUpper(err.Error()[:1])+err.Error()[1:]+"."
		} else {
			data["Done"] = true
		}
	}
	s.page(w, status, "review_report", data)
}

// fileReport keeps one open report for a review. A second one while the
// first is waiting only counts.
func (s *Server) fileReport(ctx context.Context, review int64, why, words string, hotel bool) error {
	ok := false
	for _, x := range reviewWhy {
		ok = ok || x.Key == why
	}
	if !ok {
		return bad("choose what is wrong with it")
	}
	words, err := cleanHelp(words)
	if err != nil {
		return err
	}
	if words == "" && (why == "other" || hotel) {
		return bad("say in a few words what is wrong")
	}
	_, err = s.control.db.ExecContext(ctx, `INSERT INTO review_reports(review_id,why,words,from_hotel,created_at) VALUES(?,?,?,?,?)
		ON CONFLICT(review_id) WHERE decided='' DO UPDATE SET times=times+1`, review, why, words, hotel, stamp(s.now()))
	return err
}

// decideReport closes the open report on a review, if there is one.
func decideReport(tx *sql.Tx, review int64, how, by, now string) (bool, error) {
	res, err := tx.Exec(`UPDATE review_reports SET decided=?,decided_at=?,decided_by=? WHERE review_id=? AND decided=''`, how, now, by, review)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// stayedIn is "December 2026" from "2026-12".
func stayedIn(month string) string {
	t, err := time.Parse("2006-01", month)
	if err != nil {
		return ""
	}
	return t.Format("January 2006")
}

// partsLine is "Cleanliness 4 · Staff 5", only what the guest rated.
func partsLine(got []int) string {
	var out []string
	for i, n := range got {
		if n > 0 {
			out = append(out, reviewParts[i].Name+" "+strconv.Itoa(n))
		}
	}
	return strings.Join(out, " · ")
}

package cloud

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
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

// allReviews shows every review of a hotel, newest first, ten at a time.
// The hotel can't choose or reorder them.
func (s *Server) allReviews(w http.ResponseWriter, r *http.Request, t Tenant, prefix string) {
	stars, _ := strconv.Atoi(r.URL.Query().Get("stars"))
	if stars < 1 || stars > 5 {
		stars = 0
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(1, min(page, 1000))
	spread, err := s.reviewSpread(r.Context(), t.ID)
	var list []stayReview
	if err == nil {
		list, err = s.someReviews(r.Context(), t.ID, stars, reviewsPage+1, (page-1)*reviewsPage)
	}
	if err != nil {
		s.log.Error("reviews", "hotel", t.Slug, "err", err)
		s.page(w, http.StatusServiceUnavailable, "message", map[string]any{"Title": "We can't show the reviews now", "Text": "Please try again in a minute."})
		return
	}
	more := len(list) > reviewsPage
	if more {
		list = list[:reviewsPage]
	}
	// One address for search engines, and only once there is something to read.
	meta := pageMeta{Title: "Guest reviews of " + t.Name, Description: fmt.Sprintf("%d reviews from guests who stayed at %s.", spread.Many, t.Name), Canonical: s.HotelURL(t.Slug) + "reviews",
		NoIndex: stars > 0 || page > 1 || spread.Many < enoughReviews}
	s.page(w, http.StatusOK, "reviews", map[string]any{"Meta": meta, "Tenant": t, "Base": prefix + "/", "Spread": spread, "Reviews": list, "Only": stars,
		"Page": page, "Prev": page - 1, "Next": page + 1, "More": more, "Brand": Brand()})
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

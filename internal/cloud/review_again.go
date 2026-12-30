package cloud

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
)

// A second look at reviews (T195): what several of them say about one thing,
// in the guests' own words, and a removed review that its writer asks about.

const (
	sayMonths = 12  // older reviews say little about the hotel now
	sayWords  = 160 // letters of one sentence
	sayMost   = 3   // topics
)

// topicSay is one topic in the newest reviews: how many mention it, how
// those guests rated their stay, and a sentence from each side. The stars are
// for the whole stay, so the page never says the topic itself was good or bad.
type topicSay struct {
	Key, Name       string
	Many, High, Low int // of Many: 4 or 5 stars, and 1 or 2
	Good, Bad       string
}

// whatGuestsSay needs enoughReviews on a topic: fewer say more about the
// guest than about the hotel. It copies; it never writes.
func whatGuestsSay(list []stayReview, now time.Time) []topicSay {
	since := stamp(now.AddDate(0, -sayMonths, 0))
	var out []topicSay
	for _, topic := range reviewTopics {
		x := topicSay{Key: topic.Key, Name: topic.Name}
		for _, v := range list { // the newest first
			if v.Sent < since || !mentions(v.Comment, topic.Key, "") {
				continue
			}
			x.Many++
			switch {
			case v.Rating >= 4:
				if x.High++; x.Good == "" {
					x.Good = sentenceOn(v.Comment, topic.Key)
				}
			case v.Rating <= 2:
				if x.Low++; x.Bad == "" {
					x.Bad = sentenceOn(v.Comment, topic.Key)
				}
			}
		}
		if x.Many >= enoughReviews {
			out = append(out, x)
		}
	}
	slices.SortStableFunc(out, func(a, b topicSay) int { return b.Many - a.Many })
	return out[:min(len(out), sayMost)]
}

// sentenceOn is the first sentence of a comment that mentions a topic.
func sentenceOn(comment, topic string) string {
	for _, x := range strings.FieldsFunc(comment, func(r rune) bool { return strings.ContainsRune(".!?\n", r) }) {
		if x = strings.TrimSpace(x); mentions(x, topic, "") {
			return summary(x, sayWords)
		}
	}
	return ""
}

// ---- a removed review ----

// removedReview is what a guest's booking page says about their review once
// ghms.ng has taken it off. Can is only so when the operator lets guests ask
// for a second look (HMS_REVIEW_APPEALS).
type removedReview struct {
	Off, Can, Asked, Stays bool
}

func (s *Server) removedReview(ctx context.Context, tenant int64, ref string) (r removedReview) {
	if !s.cfg.ReviewAppeals {
		return r
	}
	var asked bool
	var decided string
	if s.control.db.QueryRowContext(ctx, `SELECT v.removed,a.id IS NOT NULL,coalesce(a.decided,'') FROM stay_reviews v LEFT JOIN review_appeals a ON a.review_id=v.id
		WHERE v.tenant_id=? AND v.booking_ref=? AND v.rating IS NOT NULL`, tenant, ref).Scan(&r.Off, &asked, &decided) != nil || !r.Off {
		return removedReview{}
	}
	r.Can, r.Asked, r.Stays = !asked, asked && decided == "", asked && decided != ""
	return r
}

// askAgain takes a guest's words about their removed review, from their
// private booking page: nobody else can ask for them.
func (s *Server) askAgain(w http.ResponseWriter, r *http.Request) {
	token, ctx := r.PathValue("token"), r.Context()
	if !s.limiter.allow("help|" + s.clientIP(r)) {
		http.Error(w, "Too many requests. Please wait a minute, then go back and send it again.", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	rc, err := s.receipt(ctx, token)
	if err != nil {
		s.receiptPage(w, r, token, false) // says it isn't there
		return
	}
	if s.removedReview(ctx, rc.Tenant.ID, rc.Booking.Ref).Can {
		words, err := cleanHelp(r.PostFormValue("words"))
		if err != nil || words == "" {
			s.page(w, http.StatusBadRequest, "message", map[string]any{"Title": "Not sent", "Text": "Say why the review should come back, in up to 1,000 letters.", "Link": rc.Link, "LinkText": "Back to my booking"})
			return
		}
		if _, err := s.control.db.ExecContext(ctx, `INSERT INTO review_appeals(review_id,words,created_at) SELECT id,?,? FROM stay_reviews WHERE tenant_id=? AND booking_ref=? AND removed=1 AND rating IS NOT NULL ON CONFLICT DO NOTHING`,
			words, stamp(s.now()), rc.Tenant.ID, rc.Booking.Ref); err != nil {
			s.writeErr(w, err)
			return
		}
	}
	http.Redirect(w, r, "/r/"+token, http.StatusSeeOther)
}

// decideRemoved puts a removed review back, or leaves it off after a second
// look, and writes down who decided and why.
func (s *Server) decideRemoved(ctx context.Context, a Admin, review int64, back bool, why string) error {
	why = strings.TrimSpace(why)
	if why == "" {
		return bad("Give a reason")
	}
	return s.inControl(ctx, func(tx *sql.Tx) error {
		var tenant int64
		err := tx.QueryRowContext(ctx, `SELECT tenant_id FROM stay_reviews WHERE id=? AND rating IS NOT NULL AND removed=1`, review).Scan(&tenant)
		if errors.Is(err, sql.ErrNoRows) {
			return hotel.ErrNotFound
		}
		if err != nil {
			return err
		}
		how, act := "stays_off", "review_stays_removed"
		if back {
			how, act = "back", "restore_review"
			if _, err := tx.ExecContext(ctx, `UPDATE stay_reviews SET removed=0 WHERE id=?`, review); err != nil {
				return err
			}
		}
		res, err := tx.ExecContext(ctx, `UPDATE review_appeals SET decided=?,decided_at=?,decided_by=? WHERE review_id=? AND decided=''`, how, stamp(s.now()), a.Email, review)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 && !back {
			return bad("nobody has asked about this review")
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit(admin_id,admin_email,action,tenant_id,details,created_at) VALUES(?,?,?,?,?,?)`, a.ID, a.Email, act, tenant, strconv.FormatInt(review, 10)+" "+why, stamp(s.now()))
		return err
	})
}

package cloud

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"hms/internal/hotel"
)

// How long a guest's private link works, and what happens once it was
// replaced (T192). receipts.go makes the links, staff_help.go replaces them.

// linkAgain is how long a link works that a guest got after the first had
// ended, by showing the booking code and phone again.
const linkAgain = 7

// errLinkEnded is told only to somebody who has the link itself.
var errLinkEnded = errors.New("this link has ended")

// linkDays is how many days after check-out new links stop; 0 is never. A
// guest may ask for help until helpDays after leaving, so none ends sooner.
func (s *Server) linkDays() int {
	if s.cfg.LinkDays <= 0 {
		return 0
	}
	return max(s.cfg.LinkDays, helpDays)
}

// linkEnded says whether a link has run out for a stay that ends on checkOut.
func (s *Server) linkEnded(days int, until, checkOut string) bool {
	out, err := time.Parse(time.DateOnly, checkOut)
	if days <= 0 || err != nil {
		return false
	}
	return lagosDate(s.now()) > max(out.AddDate(0, 0, days).Format(time.DateOnly), until)
}

// shownLink is a booking's link for a page that somebody may open without
// showing who they are: "" once the hotel has replaced it, so whoever had the
// old one can't pick up the new one there.
func (s *Server) shownLink(ctx context.Context, tenant int64, ref string) string {
	link := s.receiptLink(ctx, tenant, ref)
	var replaced string
	if link == "" || s.control.db.QueryRowContext(ctx, `SELECT replaced_at FROM receipts WHERE tenant_id=? AND booking_ref=?`, tenant, ref).Scan(&replaced) != nil || replaced != "" {
		return ""
	}
	return link
}

// freshLink is a booking's link to send to the guest, or to open for one who
// has just shown who they are. One that has ended is replaced by a new one
// that works for a week; the old address stays dead.
func (s *Server) freshLink(ctx context.Context, tenant int64, b hotel.Booking) string {
	link := s.receiptLink(ctx, tenant, b.Ref)
	if link == "" {
		return ""
	}
	token := ""
	err := s.inControl(ctx, func(tx *sql.Tx) error {
		// The transaction holds the write lock, so two at once make one link.
		var days int
		var until string
		if err := tx.QueryRowContext(ctx, `SELECT token,days,until FROM receipts WHERE tenant_id=? AND booking_ref=?`, tenant, b.Ref).Scan(&token, &days, &until); err != nil {
			return err
		}
		if !s.linkEnded(days, until, b.CheckOut) {
			return nil
		}
		token = shortToken()
		_, err := tx.ExecContext(ctx, `UPDATE receipts SET token=?,until=? WHERE tenant_id=? AND booking_ref=?`, token, s.linkUntil(), tenant, b.Ref)
		return err
	})
	if err != nil {
		s.log.Error("guest link", "err", err)
		return ""
	}
	return s.cfg.PublicURL + "/r/" + token
}

func (s *Server) linkUntil() string { return lagosDate(s.now().AddDate(0, 0, linkAgain)) }

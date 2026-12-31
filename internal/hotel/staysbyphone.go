package hotel

import (
	"context"
	"strings"
)

// StaysByPhone gives the codes of the stays a phone number has now or still
// to come, the soonest first and at most five, for a guest who lost their
// booking code (T188). Rooms booked together online are one stay.
func (h *Hotel) StaysByPhone(ctx context.Context, phone string) ([]string, error) {
	key := phoneKey(phone)
	if len(key) < 10 {
		return nil, nil
	}
	return h.staysOf(ctx, `p.phone_key = ?`, key)
}

// StaysByEmail is StaysByPhone for a guest who booked with an email (T197).
func (h *Hotel) StaysByEmail(ctx context.Context, email string) ([]string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(email, "@") {
		return nil, nil
	}
	return h.staysOf(ctx, `p.email != '' AND lower(trim(p.email)) = ?`, email)
}

func (h *Hotel) staysOf(ctx context.Context, who, value string) ([]string, error) {
	rows, err := h.db.QueryContext(ctx, `SELECT DISTINCT CASE WHEN b.source = 'online' AND g.ref IS NOT NULL THEN g.ref ELSE b.ref END stay, MIN(b.check_in)
		FROM guests p JOIN bookings b ON b.guest_id = p.id LEFT JOIN booking_groups g ON g.id = b.group_id
		WHERE `+who+` AND b.status IN ('confirmed', 'checked_in') AND b.check_out >= ?
		GROUP BY stay ORDER BY 2, 1 LIMIT 5`, value, h.Today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var ref, in string
		if err := rows.Scan(&ref, &in); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

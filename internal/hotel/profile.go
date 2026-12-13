package hotel

// The hotel profile (BACKLOG T25): contact details, the logo, and the settings
// that guests, printouts and check-in use. It is one replicated row
// (hotel_profile, id 1), so the VPS copy can show it on the public page and a
// replacement PC gets it back on restore. Nothing secret goes here (rule 5):
// guests can see all of it.

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"hms/internal/imageutil"
)

// Contact is what guests see: how to reach the hotel, and when they can
// arrive.
type Contact struct {
	Address string `json:"address"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
	Website string `json:"website"`
}

// Profile is the whole hotel profile.
type Profile struct {
	Contact
	Logo         string          `json:"logo"` // data:image/…;base64,… or ""
	Checkout     CheckoutRules   `json:"checkout"`
	Registration []string        `json:"registration_required"`
	Invoice      InvoiceSettings `json:"invoice"`
	UpdatedAt    string          `json:"updated_at"`
}

// Logo limits: the shrunk logo is at most 400 px on its longer side and
// about 100 KB, small enough to send to the VPS in a change and to print.
const (
	LogoSide     = 400
	MaxLogoBytes = 100 << 10
)

const profileSelect = `SELECT address, phone, email, website, logo, check_in_time, checkout_time, late_fee_kobo,
	late_fee_pct, registration_required, invoice_header, invoice_footer, receipt_width, updated_at
	FROM hotel_profile WHERE id = 1`

// GetProfile reads the hotel profile.
func (h *Hotel) GetProfile(ctx context.Context) (Profile, error) {
	var p Profile
	var reg string
	err := h.db.QueryRowContext(ctx, profileSelect).Scan(&p.Address, &p.Phone, &p.Email, &p.Website, &p.Logo,
		&p.Checkout.CheckInTime, &p.Checkout.CheckoutTime, &p.Checkout.LateFeeKobo, &p.Checkout.LateFeePct, &reg,
		&p.Invoice.Header, &p.Invoice.Footer, &p.Invoice.ReceiptWidth, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, errors.New("hotel profile row is missing")
	}
	p.Registration = splitFields(reg)
	return p, err
}

func splitFields(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// updateProfile changes some columns of the profile and logs the change, so
// it reaches the VPS copy.
func (h *Hotel) updateProfile(ctx context.Context, set string, args ...any) error {
	return h.write(ctx, func(tx *sql.Tx) error {
		now := h.now()
		if _, err := tx.Exec("UPDATE hotel_profile SET "+set+", updated_at = ? WHERE id = 1", append(args, ts(now))...); err != nil {
			return err
		}
		return logChange(tx, now, "hotel_profile", 1)
	})
}

// SaveContact saves the hotel's address, phone, email and website.
func (h *Hotel) SaveContact(ctx context.Context, c Contact) (Profile, error) {
	c.Address = strings.TrimSpace(c.Address)
	c.Phone = strings.TrimSpace(c.Phone)
	c.Email = strings.ToLower(strings.TrimSpace(c.Email))
	c.Website = strings.TrimSpace(c.Website)
	switch {
	case utf8.RuneCountInString(c.Address) > 300:
		return Profile{}, invalid("keep the address under 300 characters")
	case len(c.Phone) > 40 || strings.ContainsFunc(c.Phone, func(r rune) bool { return !strings.ContainsRune("0123456789+ -()/", r) }):
		return Profile{}, invalid("the phone number can only have digits, spaces and + - ( ) /")
	case c.Email != "" && !validEmail(c.Email):
		return Profile{}, invalid("that email address doesn't look right")
	case c.Website != "" && (len(c.Website) > 200 || !(strings.HasPrefix(c.Website, "https://") || strings.HasPrefix(c.Website, "http://"))):
		return Profile{}, invalid("the website must start with https://")
	}
	if err := h.updateProfile(ctx, "address = ?, phone = ?, email = ?, website = ?", c.Address, c.Phone, c.Email, c.Website); err != nil {
		return Profile{}, err
	}
	return h.GetProfile(ctx)
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= 120 && strings.Contains(s[strings.LastIndex(s, "@"):], ".")
}

// SetLogo shrinks an uploaded picture to the logo size and saves it. Pictures
// with transparency stay PNG; others become JPEG. An empty upload removes the
// logo.
func (h *Hotel) SetLogo(ctx context.Context, data []byte) (Profile, error) {
	logo := ""
	if len(data) > 0 {
		img, err := imageutil.Decode(data)
		if err != nil {
			return Profile{}, invalid("%s", err.Error())
		}
		for _, side := range []int{LogoSide, 300, 200} {
			small := imageutil.Fit(img, side, side)
			mime, out := "image/png", imageutil.PNG(small)
			if imageutil.Opaque(small) {
				mime, out = "image/jpeg", imageutil.JPEG(small, 85)
			}
			if len(out) <= MaxLogoBytes {
				logo = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(out)
				break
			}
		}
		if logo == "" {
			return Profile{}, invalid("the logo is too detailed to keep small; use a simpler picture")
		}
	}
	if err := h.updateProfile(ctx, "logo = ?", logo); err != nil {
		return Profile{}, err
	}
	return h.GetProfile(ctx)
}

// LogoImage returns the logo's type and bytes, or ErrNotFound.
func (h *Hotel) LogoImage(ctx context.Context) (string, []byte, error) {
	var logo string
	if err := h.db.QueryRowContext(ctx, `SELECT logo FROM hotel_profile WHERE id = 1`).Scan(&logo); err != nil {
		return "", nil, err
	}
	head, body, ok := strings.Cut(strings.TrimPrefix(logo, "data:"), ";base64,")
	if !ok || (head != "image/png" && head != "image/jpeg") {
		return "", nil, ErrNotFound
	}
	data, err := base64.StdEncoding.DecodeString(body)
	if err != nil {
		return "", nil, ErrNotFound
	}
	return head, data, nil
}

// LogProfileOnce puts the profile into the change log once, so settings that
// migration 0014 copied in from the hotel PC reach the VPS copy. The hotel PC
// calls it when it starts, after any restore.
//
// A new, empty PC is skipped: it has nothing to send, and a restore needs an
// empty change log, so it must stay restorable even after being started once.
// This is the same emptiness test Restore uses.
func (h *Hotel) LogProfileOnce(ctx context.Context) error {
	done, err := h.Meta(ctx, "profile_logged")
	if err != nil || done == "1" {
		return err
	}
	return h.write(ctx, func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT (SELECT COUNT(*) FROM room_types) + (SELECT COUNT(*) FROM bookings) +
			(SELECT COUNT(*) FROM changes)`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			if err := logChange(tx, h.now(), "hotel_profile", 1); err != nil {
				return err
			}
		}
		return setMetaTx(tx, "profile_logged", "1")
	})
}

func validClock(s string) bool {
	_, err := time.Parse("15:04", s)
	return err == nil && len(s) == 5
}

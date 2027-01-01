package cloud

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hms/internal/auth"
)

// receiptIssue is what a guest's receipt said when it was given. It is kept as
// it was: the receipt stays genuine when the guest pays again, gets money
// back or leaves, when the hotel changes its logo, when the private link ends
// and when the server's secret is changed (T242).
type receiptIssue struct {
	N                                       int64
	Check, Fingerprint, At                  string
	Total, Paid, Refunded, Company, Balance int64
}

func (i receiptIssue) saysThe(rc receipt) bool {
	return i.Total == rc.Total && i.Paid == rc.Paid && i.Refunded == rc.Refunded && i.Company == rc.Company && i.Balance == rc.Balance
}

const issueCols = `n,check_code,fingerprint,issued_at,total_kobo,paid_kobo,refunded_kobo,company_kobo,balance_kobo`

func scanIssue(row *sql.Row) (i receiptIssue, err error) {
	err = row.Scan(&i.N, &i.Check, &i.Fingerprint, &i.At, &i.Total, &i.Paid, &i.Refunded, &i.Company, &i.Balance)
	return i, err
}

// issueReceipt gives a receipt its code and its fingerprint. The same bill
// always gives the same ones, however often it is opened or printed; new
// amounts give new ones.
func (s *Server) issueReceipt(ctx context.Context, rc *receipt) error {
	id, ref := rc.Tenant.ID, rc.Booking.Ref
	for range 3 {
		last, err := scanIssue(s.control.db.QueryRowContext(ctx, `SELECT `+issueCols+` FROM receipt_issues WHERE tenant_id=? AND booking_ref=? ORDER BY n DESC LIMIT 1`, id, ref))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && last.saysThe(*rc) {
			rc.Fingerprint = last.Fingerprint
			rc.VerifyURL = strings.TrimRight(s.cfg.PublicURL, "/") + "/v/" + receiptCode(id, ref, last)
			return nil
		}
		// Two people opening it at once: one adds it, both then read it.
		if _, err := s.control.db.ExecContext(ctx, `INSERT INTO receipt_issues(tenant_id,booking_ref,`+issueCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
			id, ref, last.N+1, auth.RandomToken(12), receiptFingerprint(s.cfg.Secret, *rc), stamp(s.now()), rc.Total, rc.Paid, rc.Refunded, rc.Company, rc.Balance); err != nil {
			return err
		}
	}
	return errors.New("the bill keeps changing")
}

// receiptCode is what the QR leads to: the hotel, the booking, which of its
// receipts, and 96 random bits that can't be guessed. It says nothing about
// the guest and doesn't open their private page.
func receiptCode(tenant int64, ref string, i receiptIssue) string {
	return strconv.FormatInt(tenant, 36) + "." + ref + "." + strconv.FormatInt(i.N, 36) + "." + i.Check
}

func receiptFingerprint(secret string, rc receipt) string {
	logo := sha256.Sum256(rc.Logo)
	data, _ := json.Marshal(struct {
		Tenant                                         int64
		Ref, Hotel, Guest, Status, In, Out, Room, Logo string
		Total, Tax, Paid, Refunded, Balance            int64
		Lines                                          []receiptLine
	}{
		rc.Tenant.ID, rc.Booking.Ref, rc.Tenant.Name, rc.Booking.Guest.Name,
		rc.Booking.Status, rc.Booking.CheckIn, rc.Booking.CheckOut, rc.Booking.RoomType,
		hex.EncodeToString(logo[:]), rc.Total, rc.Tax, rc.Paid, rc.Refunded, rc.Balance, rc.Lines,
	})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("ghms/receipt-fingerprint/v1/"))
	mac.Write(data)
	return strings.ToUpper(hex.EncodeToString(mac.Sum(nil)[:8]))
}

func parseReceiptCode(code string) (tenant int64, ref string, n int64, check string, ok bool) {
	parts := strings.Split(code, ".")
	if len(code) > 96 || len(parts) != 4 || len(parts[1]) < 3 || len(parts[1]) > 40 || len(parts[3]) != 16 {
		return 0, "", 0, "", false
	}
	for _, c := range parts[1] {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return 0, "", 0, "", false
		}
	}
	tenant, err1 := strconv.ParseInt(parts[0], 36, 64)
	n, err2 := strconv.ParseInt(parts[2], 36, 64)
	return tenant, parts[1], n, parts[3], err1 == nil && err2 == nil && tenant > 0 && n > 0
}

// verifyReceiptPage says what the receipt said when it was given, and next to
// it what the hotel's records say now. Once the guest's private link has
// ended only the first is shown.
func (s *Server) verifyReceiptPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	notFound := func() {
		s.page(w, http.StatusNotFound, "message", map[string]any{
			"Title": "We have no such receipt",
			"Text":  "This code is not one of ours. Check that the whole code was scanned or typed. If it was, don't rely on the receipt: ask the hotel.",
		})
	}
	ctx := r.Context()
	tenant, ref, n, check, ok := parseReceiptCode(r.PathValue("code"))
	if !ok {
		notFound()
		return
	}
	issued, err := scanIssue(s.control.db.QueryRowContext(ctx, `SELECT `+issueCols+` FROM receipt_issues WHERE tenant_id=? AND booking_ref=? AND n=?`, tenant, ref, n))
	if err != nil && !errors.Is(err, sql.ErrNoRows) { // ours to mend: never call the receipt false
		s.writeErr(w, err)
		return
	}
	if err != nil || subtle.ConstantTimeCompare([]byte(issued.Check), []byte(check)) != 1 {
		notFound()
		return
	}
	t, err := s.control.TenantByID(ctx, tenant)
	if err != nil {
		s.writeErr(w, err)
		return
	}
	d := map[string]any{"Hotel": t.Name, "Ref": ref, "Issued": issued, "IssuedAt": dayAndYear(issued.At), "Edge": t.Mode == "edge", "Checked": dayAndYear(stamp(s.now()))}
	var token string
	if s.control.db.QueryRowContext(ctx, `SELECT token FROM receipts WHERE tenant_id=? AND booking_ref=?`, tenant, ref).Scan(&token) == nil {
		// Deliberately no guest, private link, provider reference or stay dates.
		if rc, err := s.receipt(ctx, token); err == nil && rc.Tenant.ID == tenant {
			d["Now"], d["Changed"] = receiptIssue{Total: rc.Total, Paid: rc.Paid, Refunded: rc.Refunded, Company: rc.Company, Balance: rc.Balance}, !issued.saysThe(rc)
		}
	}
	s.page(w, http.StatusOK, "receipt_verify", d)
}

// dayAndYear is a moment in words that still make sense years later.
func dayAndYear(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return at
	}
	return t.In(lagos()).Format("2 January 2006, 3:04pm")
}

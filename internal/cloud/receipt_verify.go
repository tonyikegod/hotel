package cloud

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// A separate verification capability, bound to the tenant, lookup reference
// and current receipt token; it does not expose the private receipt URL.
func receiptVerificationCode(secret string, tenant int64, ref, token string) string {
	prefix := strconv.FormatInt(tenant, 36) + "." + ref
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "ghms/receipt-check/v1/%s/%s", prefix, token)
	return prefix + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:12])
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

func parseReceiptVerificationCode(code string) (int64, string, bool) {
	if len(code) > 96 {
		return 0, "", false
	}
	parts := strings.Split(code, ".")
	if len(parts) != 3 || len(parts[1]) < 3 || len(parts[1]) > 40 || len(parts[2]) != 16 {
		return 0, "", false
	}
	for _, c := range parts[1] {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return 0, "", false
		}
	}
	tenant, err := strconv.ParseInt(parts[0], 36, 64)
	return tenant, parts[1], err == nil && tenant > 0
}

func (s *Server) verifyReceiptPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	notFound := func() {
		s.page(w, http.StatusNotFound, "message", map[string]any{
			"Title": "Receipt could not be verified",
			"Text":  "The verification code is invalid, has expired, or is no longer available. Ask the hotel for a fresh receipt.",
		})
	}
	code := r.PathValue("code")
	tenant, ref, ok := parseReceiptVerificationCode(code)
	if !ok {
		notFound()
		return
	}
	var token string
	if err := s.control.db.QueryRowContext(r.Context(), "SELECT token FROM receipts WHERE tenant_id=? AND booking_ref=?", tenant, ref).Scan(&token); err != nil {
		notFound()
		return
	}
	keys := append([]string{s.cfg.Secret}, s.cfg.PreviousSecrets...)
	valid := false
	for _, key := range keys {
		if hmac.Equal([]byte(code), []byte(receiptVerificationCode(key, tenant, ref, token))) {
			valid = true
			break
		}
	}
	if !valid {
		notFound()
		return
	}
	rc, err := s.receipt(r.Context(), token)
	if err != nil || rc.Tenant.ID != tenant {
		notFound()
		return
	}
	// Deliberately no guest object, private link, provider reference or stay dates.
	s.page(w, http.StatusOK, "receipt_verify", map[string]any{
		"Hotel": rc.Tenant.Name, "Ref": rc.Booking.Ref, "Total": rc.Total,
		"Paid": rc.Paid, "Refunded": rc.Refunded, "Balance": rc.Balance,
		"Fingerprint": rc.Fingerprint, "Printed": rc.Printed,
		"HasPayments": len(rc.Lines) > 0, "Company": rc.Company, "Edge": rc.Tenant.Mode == "edge",
	})
}

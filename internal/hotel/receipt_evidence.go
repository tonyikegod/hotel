package hotel

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// ReceiptRecord is read from the authoritative booking or POS order, never
// from amounts supplied by the browser. Customer details stay on staff PDFs.
type ReceiptRecord struct {
	Kind, Ref, Status, Method, At, Guest, Room, Outlet string
	Amount, Balance, Discount, Charged                 int64
	LineID                                             int64
	Rows                                               []ReceiptRow
	Fingerprint                                        string
}

type ReceiptRow struct {
	Label string
	Kobo  int64
}

func (h *Hotel) ReceiptRecord(ctx context.Context, kind, ref string, lineID int64) (ReceiptRecord, error) {
	v := ReceiptRecord{Kind: kind, Ref: ref, LineID: lineID}
	switch kind {
	case "payment":
		f, err := h.Folio(ctx, ref)
		if err != nil {
			return v, err
		}
		found := false
		for _, l := range f.Lines {
			if l.ID != lineID || (l.Kind != "payment" && l.Kind != "refund") {
				continue
			}
			found = true
			v.Status, v.Method, v.At, v.Amount = l.Kind, l.Method, l.CreatedAt, l.AmountKobo
			if l.Voided {
				v.Status = "void"
			}
			break
		}
		if !found {
			return v, ErrNotFound
		}
		v.Guest, v.Room, v.Balance = f.Booking.Guest.Name, f.Booking.RoomNumber, f.BalanceKobo
	case "pos":
		o, err := h.GetOrder(ctx, ref)
		if err != nil {
			return v, err
		}
		v.Status, v.Method, v.At, v.Amount = o.Status, o.Method, o.ClosedAt, o.TotalKobo
		if v.At == "" {
			v.At = o.CreatedAt
		}
		v.Guest, v.Room, v.Outlet, v.Discount, v.Charged = o.GuestName, o.RoomNumber, o.Outlet, o.DiscountKobo, o.ChargedKobo
		for _, l := range o.Lines {
			if !l.Voided {
				v.Rows = append(v.Rows, ReceiptRow{fmt.Sprintf("%d x %s", l.Qty, l.Name), int64(l.Qty) * l.PriceKobo})
			}
		}
		for _, p := range o.Payments {
			v.Rows = append(v.Rows, ReceiptRow{"Paid by " + p.Method, p.AmountKobo})
		}
	default:
		return v, ErrNotFound
	}
	_, logo, _ := h.LogoImage(ctx)
	b, err := json.Marshal(v)
	if err != nil {
		return v, err
	}
	sum := sha256.New()
	sum.Write(b)
	sum.Write(logo)
	v.Fingerprint = strings.ToUpper(hex.EncodeToString(sum.Sum(nil)[:8]))
	return v, nil
}

// ReceiptEvidence is the minimal issuance snapshot. It contains no guest
// name, room, telephone, full folio, or provider credentials.
type ReceiptEvidence struct {
	Kind, Ref, Status, Fingerprint string
	Amount, Balance, LineID        int64
	Challenge                      string
}

// RecordReceiptEvidence puts issuance evidence in the existing append-only,
// replicated audit log. The random capability and primary key allow a direct
// lookup, not a table scan. This is not a payment or a ledger posting.
func (h *Hotel) RecordReceiptEvidence(ctx context.Context, v ReceiptRecord, by Actor) (string, error) {
	if v.Status == "open" || v.Status == "void" || v.Status == "" {
		return "", invalid("only recorded, non-void payments or closed orders can be verified")
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	challenge := base64.RawURLEncoding.EncodeToString(random[:])
	evidence := ReceiptEvidence{v.Kind, v.Ref, v.Status, v.Fingerprint, v.Amount, v.Balance, v.LineID, challenge}
	data, err := json.Marshal(evidence)
	if err != nil || len(data) > 500 {
		return "", invalid("receipt evidence is too large")
	}
	var id int64
	err = h.write(ctx, func(tx *sql.Tx) error {
		if err := h.auditTx(tx, h.now(), by, "receipt_issued", v.Ref, string(data)); err != nil {
			return err
		}
		return tx.QueryRow("SELECT id FROM audit_log WHERE action='receipt_issued' ORDER BY id DESC LIMIT 1").Scan(&id)
	})
	if err != nil {
		return "", err
	}
	return "R-" + strconv.FormatInt(id, 36) + "." + challenge, nil
}

// CheckReceiptEvidence resolves only a valid capability for this hotel's
// replicated audit record. An offline/new receipt can be absent until sync.
func (h *Hotel) CheckReceiptEvidence(ctx context.Context, code string) (ReceiptEvidence, error) {
	var v ReceiptEvidence
	if !strings.HasPrefix(code, "R-") || len(code) > 48 {
		return v, ErrNotFound
	}
	left, challenge, ok := strings.Cut(strings.TrimPrefix(code, "R-"), ".")
	id, err := strconv.ParseInt(left, 36, 64)
	if !ok || err != nil || id <= 0 || len(challenge) != 16 {
		return v, ErrNotFound
	}
	var data string
	if err := h.db.QueryRowContext(ctx, "SELECT details FROM audit_log WHERE id=? AND action='receipt_issued'", id).Scan(&data); err != nil {
		if err == sql.ErrNoRows {
			return v, ErrNotFound
		}
		return v, err
	}
	if json.Unmarshal([]byte(data), &v) != nil || subtle.ConstantTimeCompare([]byte(v.Challenge), []byte(challenge)) != 1 {
		return ReceiptEvidence{}, ErrNotFound
	}
	v.Challenge = ""
	return v, nil
}

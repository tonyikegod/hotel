package cloud

import (
	"net/http"
)

// Staff issuance evidence is stored in the hotel's existing replicated audit
// log. On an edge hotel the VPS can only report its last synchronized record.
func (s *Server) verifyStaffReceipt(w http.ResponseWriter, r *http.Request, t Tenant, code string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Robots-Tag", "noindex")
	unavailable := func() {
		s.page(w, http.StatusNotFound, "message", map[string]any{"Title": "Receipt not available",
			"Text": "The code is invalid or the hotel has not synchronized this receipt yet. Check again after the hotel connects, or ask the hotel."})
	}
	h, err := s.hotelDB(t)
	if err != nil {
		unavailable()
		return
	}
	issued, err := h.CheckReceiptEvidence(r.Context(), code)
	if err != nil {
		unavailable()
		return
	}
	current, err := h.ReceiptRecord(r.Context(), issued.Kind, issued.Ref, issued.LineID)
	if err != nil {
		s.page(w, http.StatusOK, "staff_receipt_verify", map[string]any{"Hotel": t.Name, "Issued": issued, "Edge": t.Mode == "edge", "Missing": true})
		return
	}
	s.page(w, http.StatusOK, "staff_receipt_verify", map[string]any{
		"Hotel": t.Name, "Issued": issued, "Edge": t.Mode == "edge", "Missing": false,
		"Status": current.Status, "Amount": current.Amount,
		// Only what this receipt is about. The booking's balance, the room or
		// the hotel's logo can change without making the payment less true (T242).
		"Changed": issued.Status != current.Status || issued.Amount != current.Amount,
	})
}

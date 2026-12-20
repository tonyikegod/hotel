package staffapi

import (
	"net/http"
	"strings"

	"hms/internal/hotel"
)

func (a *API) createInvoice(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		BillTo string `json:"bill_to"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	name := ""
	if a.o.HotelName != nil {
		name = a.o.HotelName(r.Context())
	}
	inv, err := a.o.Hotel.CreateInvoice(r.Context(), r.PathValue("ref"), req.BillTo, name, actor(st))
	if err == nil {
		a.record(r, st, "invoice_created", inv.Number, inv.BookingRef+" "+strings.SplitN(inv.BillTo, "\n", 2)[0])
	}
	a.ok(w, inv, err)
}

func (a *API) listInvoices(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.InvoicesPage(r.Context(), q.Get("from"), q.Get("to"), q.Get("status"), q.Get("booking"), page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ListInvoices(r.Context(), q.Get("from"), q.Get("to"), q.Get("status"), q.Get("booking"))
	a.ok(w, list, err)
}

func (a *API) getInvoice(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	inv, err := a.o.Hotel.GetInvoice(r.Context(), r.PathValue("number"))
	a.ok(w, inv, err)
}

// invoiceStatus marks an invoice paid or unpaid; only an admin can void one.
func (a *API) invoiceStatus(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Status == "void" && !st.Can(hotel.PermInvoiceVoid) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only an admin can void an invoice"})
		return
	}
	inv, err := a.o.Hotel.SetInvoiceStatus(r.Context(), r.PathValue("number"), req.Status, req.Reason)
	if err == nil {
		a.record(r, st, "invoice_"+req.Status, inv.Number, req.Reason)
	}
	a.ok(w, inv, err)
}

func (a *API) getInvoiceSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.GetInvoiceSettings(r.Context())
	a.ok(w, s, err)
}

func (a *API) setInvoiceSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.InvoiceSettings
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	s, err := a.o.Hotel.SetInvoiceSettings(r.Context(), s)
	if err == nil {
		a.record(r, st, "invoice_settings", "invoices", "")
	}
	a.ok(w, s, err)
}

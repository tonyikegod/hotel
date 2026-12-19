package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) billRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/bills", a.with(hotel.PermFolioPost, a.openBills))
	m.HandleFunc("GET /api/v1/bill-payments", a.with(hotel.PermFolioPost, a.billPayments))
}

func pageOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	return min(max(n, 1), 10000)
}

func (a *API) openBills(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	q := r.URL.Query()
	size, _ := strconv.Atoi(q.Get("size"))
	b, err := a.o.Hotel.OpenBills(r.Context(), q.Get("q"), q.Get("owing") == "1", pageOf(r), size)
	a.ok(w, b, err)
}

func (a *API) billPayments(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	p, err := a.o.Hotel.ListBillPayments(r.Context(), r.URL.Query().Get("q"), pageOf(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	// What the hotel prints at the top and bottom of every receipt.
	s, err := a.o.Hotel.GetInvoiceSettings(r.Context())
	a.ok(w, struct {
		hotel.BillPayments
		Receipt hotel.InvoiceSettings `json:"receipt"`
	}{p, s}, err)
}

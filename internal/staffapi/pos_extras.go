package staffapi

// POS extras (BACKLOG T22). Each route says the permission T15 will give it
// ("perm:"); until then they use the existing role groups, and discounts
// are admin only.

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func (a *API) posExtraRoutes(m *routeMux) {
	m.HandleFunc("GET /api/v1/tables", a.with(hotel.PermPOSSell, a.listTables))
	m.HandleFunc("POST /api/v1/tables", a.with(hotel.PermMenuManage, a.saveTable))
	m.HandleFunc("POST /api/v1/orders/{ref}/table", a.with(hotel.PermPOSSell, a.moveOrderTable))
	m.HandleFunc("POST /api/v1/orders/{ref}/hold", a.with(hotel.PermPOSSell, a.holdOrder))
	m.HandleFunc("POST /api/v1/orders/{ref}/resume", a.with(hotel.PermPOSSell, a.resumeOrder))
	m.HandleFunc("POST /api/v1/orders/{ref}/split-items", a.with(hotel.PermPOSSplit, a.splitOrderItems))
	m.HandleFunc("POST /api/v1/orders/{ref}/split-pay", a.with(hotel.PermPOSSplit, a.splitPay))
	m.HandleFunc("POST /api/v1/orders/{ref}/discount", a.with(hotel.PermPOSDiscount, a.discountOrder))
	m.HandleFunc("GET /api/v1/menu/categories", a.with(hotel.PermPOSSell, a.listMenuCategories))
	m.HandleFunc("POST /api/v1/menu/categories", a.with(hotel.PermMenuManage, a.saveMenuCategory))
	m.HandleFunc("GET /api/v1/settings/pos", a.with(hotel.PermPOSSell, a.posSettings))
	m.HandleFunc("POST /api/v1/settings/pos", a.with(hotel.PermMenuManage, a.setPosSettings))
}

func (a *API) listTables(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListTables(r.Context(), queryID(r, "outlet_id"))
	a.ok(w, list, err)
}

func (a *API) saveTable(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var t hotel.Table
	if err := readJSON(w, r, &t); err != nil {
		a.fail(w, err)
		return
	}
	t, err := a.o.Hotel.SaveTable(r.Context(), t)
	if err == nil {
		a.record(r, st, "table_saved", t.Name, "")
	}
	a.ok(w, t, err)
}

func (a *API) moveOrderTable(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		TableID int64 `json:"table_id"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.MoveOrderToTable(r.Context(), r.PathValue("ref"), req.TableID)
	a.ok(w, o, err)
}

func (a *API) holdOrder(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	var req struct {
		Label string `json:"label"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.HoldOrder(r.Context(), r.PathValue("ref"), req.Label)
	a.ok(w, o, err)
}

func (a *API) resumeOrder(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	o, err := a.o.Hotel.ResumeOrder(r.Context(), r.PathValue("ref"))
	a.ok(w, o, err)
}

func (a *API) splitOrderItems(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Moves []hotel.LineMove `json:"moves"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.SplitOrderItems(r.Context(), r.PathValue("ref"), req.Moves, actor(st))
	a.ok(w, o, err)
}

func (a *API) splitPay(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Parts []hotel.SplitPart `json:"parts"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.PaySplit(r.Context(), r.PathValue("ref"), req.Parts, actor(st))
	if err == nil && o.ChargedKobo > 0 {
		a.record(r, st, "order_charged", o.Ref, "part to room "+o.RoomNumber)
	}
	a.ok(w, o, err)
}

// discountOrder: admin only until T15, which adds supervisor approval
// around hotel.DiscountOrder (which writes the activity log itself).
func (a *API) discountOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		AmountKobo int64           `json:"amount_kobo"`
		RateBP     int             `json:"rate_bp"`
		Reason     string          `json:"reason"`
		Approval   *hotel.Approval `json:"approval"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	// Over the hotel's limit, a supervisor approves (T15).
	before, err := a.o.Hotel.GetOrder(r.Context(), r.PathValue("ref"))
	if err != nil {
		a.fail(w, err)
		return
	}
	amount := req.AmountKobo
	if req.RateBP > 0 {
		amount = (before.SubtotalKobo*int64(req.RateBP) + 5000) / 10000
	}
	approved := ""
	if amount > 0 {
		if approved, err = a.o.Hotel.CheckApproval(r.Context(), st, hotel.ApproveDiscount, amount, req.Approval); err != nil {
			a.fail(w, err)
			return
		}
	}
	o, err := a.o.Hotel.DiscountOrder(r.Context(), r.PathValue("ref"), req.AmountKobo, req.RateBP, req.Reason, actor(st))
	if err == nil && approved != "" {
		// The discount itself is in the activity log already (pos_discount).
		a.record(r, st, "discount_approved", o.Ref, "₦"+strconv.FormatInt(o.DiscountKobo/100, 10)+approvedBy(approved))
	}
	a.ok(w, o, err)
}

func (a *API) listMenuCategories(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListMenuCategories(r.Context(), queryID(r, "outlet_id"))
	a.ok(w, list, err)
}

func (a *API) saveMenuCategory(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var c hotel.MenuCategory
	if err := readJSON(w, r, &c); err != nil {
		a.fail(w, err)
		return
	}
	c, err := a.o.Hotel.SaveMenuCategory(r.Context(), c)
	if err == nil {
		a.record(r, st, "menu_category_saved", c.Name, "")
	}
	a.ok(w, c, err)
}

func (a *API) posSettings(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	s, err := a.o.Hotel.PosSettings(r.Context())
	a.ok(w, s, err)
}

func (a *API) setPosSettings(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var s hotel.PosSettings
	if err := readJSON(w, r, &s); err != nil {
		a.fail(w, err)
		return
	}
	if err := a.o.Hotel.SetPosSettings(r.Context(), s); err != nil {
		a.fail(w, err)
		return
	}
	what := "shop items can't be sold below zero stock"
	if s.AllowNegativeStock {
		what = "shop items can be sold below zero stock"
	}
	a.record(r, st, "pos_settings", "POS", what)
	a.posSettings(w, r, st)
}

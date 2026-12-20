package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

func pathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id
}

func queryID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return id
}

func (a *API) listOutlets(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListOutlets(r.Context())
	a.ok(w, list, err)
}

func (a *API) saveOutlet(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var o hotel.Outlet
	if err := readJSON(w, r, &o); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.SaveOutlet(r.Context(), o)
	if err == nil {
		a.record(r, st, "outlet_saved", o.Name, "")
	}
	a.ok(w, o, err)
}

func (a *API) listMenu(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListMenu(r.Context(), queryID(r, "outlet_id"), r.URL.Query().Get("all") == "")
	a.ok(w, list, err)
}

func (a *API) saveMenuItem(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var m hotel.MenuItem
	if err := readJSON(w, r, &m); err != nil {
		a.fail(w, err)
		return
	}
	m, err := a.o.Hotel.SaveMenuItem(r.Context(), m)
	if err == nil {
		a.record(r, st, "menu_saved", m.Name, "price "+strconv.FormatInt(m.PriceKobo/100, 10))
	}
	a.ok(w, m, err)
}

func (a *API) inHouse(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.InHouse(r.Context())
	a.ok(w, list, err)
}

func (a *API) openOrders(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.OpenOrders(r.Context(), queryID(r, "outlet_id"))
	a.ok(w, list, err)
}

func (a *API) closedOrders(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	date := r.URL.Query().Get("date")
	if date == "" {
		date = a.o.Hotel.Today()
	}
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.ClosedOrdersPage(r.Context(), date, queryID(r, "outlet_id"), page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.ClosedOrders(r.Context(), date, queryID(r, "outlet_id"))
	a.ok(w, list, err)
}

func (a *API) openOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		OutletID int64  `json:"outlet_id"`
		TableID  int64  `json:"table_id"` // T22: a table of the outlet, or 0
		Label    string `json:"label"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.OpenTableOrder(r.Context(), req.OutletID, req.TableID, req.Label, actor(st))
	a.ok(w, o, err)
}

func (a *API) getOrder(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	o, err := a.o.Hotel.GetOrder(r.Context(), r.PathValue("ref"))
	a.ok(w, o, err)
}

func (a *API) addItem(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		MenuItemID int64  `json:"menu_item_id"`
		Qty        int    `json:"qty"`
		Note       string `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Qty == 0 {
		req.Qty = 1
	}
	o, err := a.o.Hotel.AddToOrder(r.Context(), r.PathValue("ref"), req.MenuItemID, req.Qty, req.Note, actor(st))
	if err == nil {
		a.printDish(r.Context(), &o, req.MenuItemID, req.Qty, req.Note)
	}
	a.ok(w, o, err)
}

// Voids at the bar are a common way to steal, so every one is logged and
// shows in the owner's activity feed.
func (a *API) voidOrderLine(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	ref := r.PathValue("ref")
	before, _ := a.o.Hotel.GetOrder(r.Context(), ref)
	o, err := a.o.Hotel.VoidOrderLine(r.Context(), ref, pathID(r, "id"), actor(st))
	if err == nil {
		item := "line " + r.PathValue("id")
		for _, l := range before.Lines {
			if l.ID == pathID(r, "id") {
				item = strconv.Itoa(l.Qty) + "× " + l.Name
			}
		}
		a.record(r, st, "order_line_void", ref, item)
	}
	a.ok(w, o, err)
}

func (a *API) payOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Method string `json:"method"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.PayOrder(r.Context(), r.PathValue("ref"), req.Method, actor(st))
	if err == nil {
		a.record(r, st, "order_paid", o.Ref, o.Outlet+" "+req.Method+" "+strconv.FormatInt(o.TotalKobo/100, 10))
	}
	a.ok(w, o, err)
}

func (a *API) chargeOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Delivery   bool   `json:"delivery"`
		BookingRef string `json:"booking_ref"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Delivery && !st.Can(hotel.PermDispatch) {
		a.noPermission(w, hotel.PermDispatch)
		return
	}
	o, err := a.o.Hotel.ChargeForService(r.Context(), r.PathValue("ref"), req.BookingRef, actor(st), req.Delivery)
	if err == nil {
		a.record(r, st, "order_charged", o.Ref, "room "+o.RoomNumber+" "+strconv.FormatInt(o.TotalKobo/100, 10))
	}
	a.ok(w, o, err)
}

func (a *API) voidOrder(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Approval *hotel.Approval `json:"approval"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	before, err := a.o.Hotel.GetOrder(r.Context(), r.PathValue("ref"))
	if err != nil {
		a.fail(w, err)
		return
	}
	approved, err := a.o.Hotel.CheckApproval(r.Context(), st, hotel.ApproveVoid, before.TotalKobo, req.Approval)
	if err != nil {
		a.fail(w, err)
		return
	}
	o, err := a.o.Hotel.VoidOrder(r.Context(), r.PathValue("ref"), actor(st))
	if err == nil {
		a.record(r, st, "order_void", o.Ref, o.Outlet+approvedBy(approved))
	}
	a.ok(w, o, err)
}

func (a *API) kitchen(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.KitchenTickets(r.Context())
	a.ok(w, list, err)
}

func (a *API) kitchenStatus(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Status string `json:"status"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	err := a.o.Hotel.SetKitchenStatus(r.Context(), pathID(r, "id"), req.Status)
	if err == nil {
		a.record(r, st, "kitchen_status", r.PathValue("id"), req.Status)
	}
	a.ok(w, map[string]string{"status": req.Status}, err)
}

func (a *API) listStock(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	list, err := a.o.Hotel.ListStock(r.Context())
	a.ok(w, list, err)
}

func (a *API) saveStock(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var it hotel.StockItem
	if err := readJSON(w, r, &it); err != nil {
		a.fail(w, err)
		return
	}
	it, err := a.o.Hotel.SaveStockItem(r.Context(), it)
	if err == nil {
		a.record(r, st, "stock_item_saved", it.Name, "")
	}
	a.ok(w, it, err)
}

func (a *API) moveStock(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	var req struct {
		Kind string  `json:"kind"`
		Qty  float64 `json:"qty"`
		Note string  `json:"note"`
	}
	if err := readJSON(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	it, err := a.o.Hotel.MoveStock(r.Context(), pathID(r, "id"), req.Kind, req.Qty, req.Note, actor(st))
	if err == nil {
		a.record(r, st, "stock_"+req.Kind, it.Name, strconv.FormatFloat(req.Qty, 'f', -1, 64)+" "+it.Unit+" "+req.Note)
	}
	a.ok(w, it, err)
}

func (a *API) stockMoves(w http.ResponseWriter, r *http.Request, _ hotel.Staff) {
	if page, size, ok := wantsPage(r); ok {
		pg, err := a.o.Hotel.StockMovesPage(r.Context(), pathID(r, "id"), page, size)
		a.ok(w, pg, err)
		return
	}
	list, err := a.o.Hotel.StockMoves(r.Context(), pathID(r, "id"))
	a.ok(w, list, err)
}

package staffapi

import (
	"fmt"
	"hms/internal/hotel"
	"net/http"
)

func (a *API) departments(w http.ResponseWriter, r *http.Request, st hotel.Staff) {
	h := a.o.Hotel
	ctx := r.Context()
	if r.Method == http.MethodPost {
		var action hotel.StockAction
		if e := readJSON(w, r, &action); e != nil {
			a.fail(w, e)
			return
		}
		if action.Kind != "request" && !st.Can(hotel.PermStockManage) {
			a.noPermission(w, hotel.PermStockManage)
			return
		}
		if action.Kind == "assign" && !st.Can(hotel.PermMenuManage) {
			a.noPermission(w, hotel.PermMenuManage)
			return
		}
		e := h.StockAction(ctx, action, actor(st))
		if e == nil {
			a.record(r, st, "department_"+action.Kind, fmt.Sprintf("item %d request %d", action.Item, action.Request), fmt.Sprintf("%d to %d · %.3f · %s %s", action.From, action.To, action.Qty, action.Name, action.Note))
		}
		a.ok(w, map[string]bool{"saved": e == nil}, e)
		return
	}
	if !st.Can(hotel.PermStockManage) {
		v, e := h.StockCatalogue(ctx)
		a.ok(w, v, e)
		return
	}
	if page, size, ok := wantsPage(r); ok { // the stock requests (T105)
		pg, e := h.StockRequestsPage(ctx, page, size)
		a.ok(w, pg, e)
		return
	}
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if from == "" {
		from = h.Today()
	}
	if to == "" {
		to = h.Today()
	}
	v, e := h.Departments(ctx, from, to)
	a.ok(w, v, e)
}

package staffapi

import (
	"net/http"
	"strconv"

	"hms/internal/hotel"
)

// Paging on the server (T59). A long list's route takes ?limit= and
// ?offset=; without limit it answers exactly as before. With a limit, the
// answer is one page, and the X-Next-Offset header tells the screen where
// the next page starts (no header: this was the last page). The person's
// permission is checked by the route as for any other request (rule 11).

// pageQuery reads the page asked for. ask is what to pass to the hotel
// function: one row more than the page, to know whether another page follows.
func pageQuery(r *http.Request) (p hotel.Page, ask []hotel.Page) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		return hotel.Page{}, nil
	}
	if limit > hotel.MaxPage-1 {
		limit = hotel.MaxPage - 1
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	p = hotel.Page{Limit: limit, Offset: offset}
	return p, []hotel.Page{{Limit: limit + 1, Offset: offset}}
}

// pageDone drops the extra row and, when there is one, says where the next
// page starts.
func pageDone[T any](w http.ResponseWriter, p hotel.Page, list []T) []T {
	if p.Limit > 0 && len(list) > p.Limit {
		w.Header().Set("X-Next-Offset", strconv.Itoa(p.Offset+p.Limit))
		list = list[:p.Limit]
	}
	return list
}

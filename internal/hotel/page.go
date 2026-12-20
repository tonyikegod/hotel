package hotel

// Server pages for long lists (T95, finishing T59). A screen asks for one
// page of a list and gets the rows of that page, the total number of rows
// that match, the page number and the page size, so it can show "41–60 of
// 1,312" and numbered pages without loading the whole list. Older screens
// that don't ask for a page still get the list they always did.

// MaxPageSize is the most rows one page may hold.
const MaxPageSize = 100

// DefaultPageSize is the page size when the screen doesn't say.
const DefaultPageSize = 25

// Paged is one page of a list.
type Paged[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"` // rows that match, over every page
	Page  int `json:"page"`  // 1 is the first page
	Size  int `json:"size"`
}

// pageBounds keeps page and size sensible and works out the offset. A page
// past the end is the last page.
func pageBounds(page, size, total int) (int, int, int) {
	if size < 1 || size > MaxPageSize {
		size = DefaultPageSize
	}
	last := max(1, (total+size-1)/size)
	page = min(max(page, 1), last)
	return page, size, (page - 1) * size
}

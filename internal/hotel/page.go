package hotel

// Page asks for one page of a long list (T59, paging on the server): at
// most Limit rows, after skipping Offset rows. Every list function that takes
// a Page keeps its old answer when none is given (or Limit is 0), so older
// screens and other callers see no change.
type Page struct {
	Limit  int
	Offset int
}

// MaxPage is the most rows one page may hold (rule 13: limit lists).
const MaxPage = 501 // 500, plus the one extra row a screen asks for to know there is more

// pageOf returns the LIMIT and OFFSET to use: the list's usual cap when no
// page was asked for.
func pageOf(page []Page, usual int) (limit, offset int) {
	if len(page) == 0 || page[0].Limit <= 0 {
		return usual, 0
	}
	limit, offset = page[0].Limit, page[0].Offset
	if limit > MaxPage {
		limit = MaxPage
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// cut returns one page of a list that was sorted in Go.
func cut[T any](list []T, page []Page) []T {
	if len(page) == 0 || page[0].Limit <= 0 {
		return list
	}
	limit, offset := pageOf(page, 0)
	if offset >= len(list) {
		return list[:0]
	}
	list = list[offset:]
	if len(list) > limit {
		list = list[:limit]
	}
	return list
}

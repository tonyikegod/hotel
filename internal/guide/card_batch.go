package guide

import (
	"context"
	"strings"
)

// guestCards reads one page in a single SQLite query, also for suggestions
// and nearby searches. Only the IDs come from the index. Always check live
// and the current pin in SQLite before returning any contact details.
func (g *Store) guestCards(ctx context.Context, items []Measured, nearby bool) ([]Card, error) {
	out := make([]Card, 0, len(items))
	// Keep well below the SQLite parameter limit even for internal callers.
	const batch = 100
	for len(items) > 0 {
		part := items[:min(batch, len(items))]
		items = items[len(part):]
		args := make([]any, len(part))
		for i, x := range part {
			args[i] = x.ID
		}
		query := `SELECT ` + cardCols + ` FROM hotels WHERE ` + live + ` AND id IN (?` + strings.Repeat(",?", len(part)-1) + ")"
		if nearby {
			query += " AND lat_e6 IS NOT NULL AND lng_e6 IS NOT NULL"
		}
		rows, err := g.DB.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, err
		}
		// SQL IN can return rows in any order and removes duplicates. Restore
		// the caller's order, skipping hotels taken down since ranking.
		at := make(map[int64]int, len(part))
		cards := make([]Card, 0, len(part))
		for rows.Next() {
			c, err := scanCard(rows)
			if err != nil {
				rows.Close()
				return nil, err
			}
			at[c.ID] = len(cards)
			cards = append(cards, c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, x := range part {
			if i, ok := at[x.ID]; ok {
				c := cards[i]
				c.Km = x.Km
				out = append(out, c)
			}
		}
	}
	return out, nil
}

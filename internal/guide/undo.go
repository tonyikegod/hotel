package guide

import (
	"context"
	"database/sql"
	"fmt"
)

const undone = "Import undone"

// Undo takes back what an import added. Nothing is deleted: hotels it brought
// in are archived, public or not, and its photos and unchecked contacts are
// rejected. A hotel that has joined or is being claimed stays. Importing the
// file again brings everything back as new. Hotels the import only changed
// keep the newer details.
func (g *Store) Undo(ctx context.Context, who string, id int64) (n int64, err error) {
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		var kind, file, status string
		var dry bool
		if err := tx.QueryRow(`SELECT kind,file,status,dry FROM imports WHERE id=?`, id).Scan(&kind, &file, &status, &dry); err != nil {
			return missing(err)
		}
		if dry {
			return problem("a trial run saved nothing, so there is nothing to undo")
		}
		if status != "done" && status != "failed" {
			return problem("wait until this import has finished")
		}
		var res sql.Result
		switch kind {
		case "hotels":
			res, err = tx.Exec(`UPDATE hotels SET lifecycle='archived',locked=0,source_hash='',updated_at=? WHERE lifecycle!='archived' AND tenant_id IS NULL AND claim_state='unclaimed'
				AND (SELECT min(import_id) FROM raw_records WHERE hotel_id=hotels.id)=?`, g.ts(), id)
		case "images":
			if res, err = tx.Exec(`UPDATE images SET status='rejected',note=?,decided_by=?,decided_at=? WHERE import_id=? AND status!='rejected'`, undone, who, g.ts(), id); err == nil {
				_, err = tx.Exec(`UPDATE hotels SET updated_at=?,cover=coalesce((SELECT sha256 FROM images WHERE hotel_id=hotels.id AND status='approved' ORDER BY id LIMIT 1),'') WHERE id IN (SELECT hotel_id FROM images WHERE import_id=?)`, g.ts(), id)
			}
		default:
			res, err = tx.Exec(`UPDATE contacts SET status='rejected',note=?,decided_by=?,decided_at=? WHERE import_id=? AND status='candidate'`, undone, who, g.ts(), id)
		}
		if err != nil {
			return err
		}
		n, _ = res.RowsAffected()
		if _, err := tx.Exec(`UPDATE imports SET note=? WHERE id=?`, fmt.Sprintf("%s: %d taken back", undone, n), id); err != nil {
			return err
		}
		return g.log(tx, who, "import_undone", 0, fmt.Sprintf("import %d, %s %s: %d taken back", id, kind, file, n))
	})
	return n, err
}

// again puts back a photo or contact that an undone import had brought.
func (j *job) again(table, status, where string, a ...any) (bool, error) {
	res, err := j.tx.Exec(`UPDATE `+table+` SET status='`+status+`',note='',decided_by='',decided_at='',import_id=? WHERE note='`+undone+`' AND `+where, append([]any{j.id}, a...)...)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Photos waiting for a person, with the hotel each one is of.
func (g *Store) Photos(ctx context.Context, state string, after int64) (map[string]any, error) {
	const from = ` FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.status='staged' AND (?1='' OR h.state=?1)`
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*)`+from, state).Scan(&total); err != nil {
		return nil, err
	}
	list, err := g.rows(ctx, `SELECT i.id,i.hotel_id,i.clear,(SELECT count(DISTINCT x.hotel_id) FROM images x WHERE x.sha256=i.sha256 AND x.hotel_id!=i.hotel_id AND x.status!='rejected') shared,i.room,i.licence,i.width,i.height,h.name hotel,h.city,h.state`+from+` AND i.id>?2 ORDER BY i.id LIMIT 24`, state, after)
	return map[string]any{"photos": list, "total": total}, err
}

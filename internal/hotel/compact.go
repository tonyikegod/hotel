package hotel

import (
	"context"
	"database/sql"
	"strconv"
	"time"
)

// CompactChanges runs on the hotel PC, only after the VPS has confirmed its
// position. Keep the latest version per record, including deletion markers.
// Short transactions let reception keep working during a large first sweep.
func (h *Hotel) CompactChanges(ctx context.Context, ack int64) (int64, error) {
	if ack <= 0 {
		return 0, nil
	}
	cutoff := ts(h.now().Add(-14 * 24 * time.Hour))
	var total, after int64
	for ctx.Err() == nil {
		var count int64
		err := h.write(ctx, func(tx *sql.Tx) error {
			var last sql.NullInt64
			if err := tx.QueryRow(`SELECT MAX(seq) FROM (SELECT seq FROM changes WHERE seq>? AND seq<=? ORDER BY seq LIMIT 500)`, after, ack).Scan(&last); err != nil {
				return err
			}
			if !last.Valid {
				return nil
			}
			res, err := tx.Exec(`DELETE FROM changes WHERE seq>? AND seq<=? AND created_at<? AND EXISTS (
 SELECT 1 FROM changes newer WHERE newer.entity=changes.entity AND newer.entity_id=changes.entity_id AND newer.seq>changes.seq AND newer.seq<=?)`, after, last.Int64, cutoff, ack)
			if err != nil {
				return err
			}
			count, err = res.RowsAffected()
			if err != nil {
				return err
			}
			after = last.Int64
			if count > 0 {
				return setMetaTx(tx, "compacted_through", strconv.FormatInt(after, 10))
			}
			return nil
		})
		if err != nil {
			return total, err
		}
		total += count
		if after >= ack {
			return total, nil
		}
		// A sparse or already compacted log may finish before the watermark.
		if count == 0 {
			var more bool
			if err := h.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM changes WHERE seq>? AND seq<=?)", after, ack).Scan(&more); err != nil {
				return total, err
			}
			if !more {
				return total, nil
			}
		}
	}
	return total, ctx.Err()
}

// A VPS restored behind a compacted log needs a fresh snapshot. Never
// silently advance over missing changes.
func (h *Hotel) CanResume(ctx context.Context, seq int64) (bool, error) {
	v, err := h.Meta(ctx, "compacted_through")
	if err != nil || v == "" {
		return err == nil, err
	}
	through, err := strconv.ParseInt(v, 10, 64)
	return err == nil && seq >= through, err
}

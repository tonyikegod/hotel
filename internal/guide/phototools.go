package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"hms/internal/imageutil"
)

// Tools around the photos (T92): what a machine can see in them, photos at the
// wrong hotel, one picture at several hotels, and the numbers of each town.

// LookAtPhotos looks once at every photo nobody has looked at: whether its file
// opens, whether it may be a logo, and a print of it that finds copies. It
// rests as long as it works, and goes on where it was after a restart.
func (g *Store) LookAtPhotos(ctx context.Context) (n int, err error) {
	for ctx.Err() == nil {
		list, err := g.rows(ctx, `SELECT id,hotel_id,sha256 FROM images WHERE graphic=-1 AND broken=0 ORDER BY id LIMIT 50`)
		if err != nil || len(list) == 0 {
			return n, err
		}
		began := time.Now()
		type seen struct {
			ID      int64  `json:"i"`
			Look    string `json:"l"`
			Graphic int    `json:"g"`
			Damage  string `json:"d"`
		}
		var out []seen
		var hotels []int64
		for _, r := range list {
			x := seen{ID: r["id"].(int64)}
			b, err := os.ReadFile(filepath.Join(g.Dir, "photos", r["sha256"].(string)+"-400.jpg"))
			if os.IsNotExist(err) || err == nil && len(b) == 0 {
				x.Damage = "missing"
			} else if err != nil {
				return n, err // the disk, not the photo: try again later
			} else if img, err := imageutil.Decode(b); err != nil {
				x.Damage = "corrupt"
			} else {
				print, graphic := imageutil.Seen(img)
				if print != 0 {
					x.Look = fmt.Sprintf("%016x", print)
				}
				if graphic {
					x.Graphic = 1
				}
			}
			out = append(out, x)
			hotels = append(hotels, r["hotel_id"].(int64))
		}
		a, _ := json.Marshal(out)
		b, _ := json.Marshal(hotels)
		if err := g.tx(ctx, false, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE images SET graphic=j.g,look=j.l,broken=j.d!='',damage=j.d FROM (SELECT value->>'i' i,value->>'l' l,value->>'g' g,value->>'d' d FROM json_each(?)) j WHERE images.id=j.i`, string(a)); err != nil {
				return err
			}
			// A cover that turns out to be a logo gives way to a photo.
			_, err := tx.Exec(`UPDATE hotels SET `+setCover+` WHERE cover!='' AND id IN (SELECT value FROM json_each(?))`, string(b))
			return err
		}); err != nil {
			return n, err
		}
		n += len(list)
		pause(ctx, time.Since(began))
	}
	return n, ctx.Err()
}

// cover again, and permission again, after photos moved.
func (g *Store) settle(tx *sql.Tx, images, hotels string) error {
	if _, err := tx.Exec(`UPDATE images SET permission_id=coalesce((SELECT p.id FROM permissions p WHERE p.ended_at='' AND `+covers+` ORDER BY p.scope='import',p.id LIMIT 1),0) WHERE id IN (SELECT value FROM json_each(?))`, images); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id IN (SELECT value FROM json_each(?))`, g.ts(), hotels)
	return err
}

// MovePhotos puts up to 100 photos at the hotel they really show. They wait
// there to be published; a permission for the old hotel doesn't go with them.
func (g *Store) MovePhotos(ctx context.Context, who string, ids []int64, to int64) (moved int, err error) {
	if len(ids) == 0 || len(ids) > 100 {
		return 0, problem("choose between 1 and 100 photos")
	}
	list, _ := json.Marshal(ids)
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		var name string
		if err := tx.QueryRow(`SELECT name FROM hotels WHERE id=? AND lifecycle!='archived'`, to).Scan(&name); err != nil {
			return problem("choose a hotel that is in the directory")
		}
		if err := busy(tx, string(list)); err != nil {
			return err
		}
		var from string
		if err := tx.QueryRow(`SELECT json_group_array(DISTINCT hotel_id) FROM images WHERE id IN (SELECT value FROM json_each(?)) AND hotel_id!=?`, string(list), to).Scan(&from); err != nil {
			return err
		}
		// The hotel has this picture already: the copy here is turned down.
		if _, err := tx.Exec(`UPDATE images SET status='rejected',main=0,note='Moved to the right hotel, which had it already',decided_by=?,decided_at=? WHERE id IN (SELECT value FROM json_each(?)) AND hotel_id!=? AND EXISTS(SELECT 1 FROM images x WHERE x.hotel_id=? AND x.sha256=images.sha256)`, who, g.ts(), string(list), to, to); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE images SET hotel_id=?,status='staged',main=0,note='',decided_by=?,decided_at=? WHERE id IN (SELECT value FROM json_each(?)) AND hotel_id!=? AND NOT EXISTS(SELECT 1 FROM images x WHERE x.hotel_id=? AND x.sha256=images.sha256)`, to, who, g.ts(), string(list), to, to)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		moved = int(n)
		if err := g.settle(tx, string(list), from); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id=?`, g.ts(), to); err != nil {
			return err
		}
		return g.log(tx, who, "photos_moved", to, strconv.Itoa(moved)+" photos to "+name+", from hotels "+from+": "+string(list))
	})
	return moved, err
}

// busy refuses a change of photos a job is working on.
func busy(tx *sql.Tx, list string) error {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM photo_job_items t JOIN photo_jobs j ON j.id=t.job_id AND j.status IN ('queued','running') WHERE t.result='' AND t.image_id IN (SELECT value FROM json_each(?))`, list).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return problem("a job is working on these photos now. Wait until it has finished")
	}
	return nil
}

// KeepHere settles one picture that several hotels have: it is of this hotel,
// and every other copy is turned down. Their files stay.
func (g *Store) KeepHere(ctx context.Context, who string, id int64) (others int, err error) {
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel int64
		var sha, list, hotels string
		if err := tx.QueryRow(`SELECT hotel_id,sha256 FROM images WHERE id=? AND status!='rejected'`, id).Scan(&hotel, &sha); err != nil {
			return missing(err)
		}
		if err := tx.QueryRow(`SELECT json_group_array(id),json_group_array(DISTINCT hotel_id),count(*) FROM images WHERE sha256=? AND hotel_id!=? AND status!='rejected'`, sha, hotel).Scan(&list, &hotels, &others); err != nil {
			return err
		}
		if others == 0 {
			return problem("no other hotel has this picture any more")
		}
		if err := busy(tx, list); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE images SET status='rejected',main=0,note=?,decided_by=?,decided_at=? WHERE id IN (SELECT value FROM json_each(?))`, "The picture is of hotel "+strconv.FormatInt(hotel, 10), who, g.ts(), list); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id IN (SELECT value FROM json_each(?))`, g.ts(), hotels); err != nil {
			return err
		}
		return g.log(tx, who, "photo_settled", hotel, "photo "+strconv.FormatInt(id, 10)+" belongs here; turned down at hotels "+hotels+": photos "+list)
	})
	return others, err
}

// PhotoPlaces counts the photos of each town of a state.
func (g *Store) PhotoPlaces(ctx context.Context, state string, page, size int) (map[string]any, error) {
	if State(state) == "" {
		return nil, problem("choose a state")
	}
	return g.paged(ctx, `SELECT town,total,approved,permitted`, `(SELECT h.city COLLATE NOCASE town,count(*) total,sum(i.status='approved') approved,sum(i.status='staged' AND i.permission_id!=0) permitted FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE h.state=? GROUP BY 1)`, `total DESC,town`, page, size, state)
}

// Covers are the cover photos of some public hotels, for lists a phone keeps.
func (g *Store) Covers(ctx context.Context, ids []int64) (map[int64]string, error) {
	list, _ := json.Marshal(ids)
	rows, err := g.rows(ctx, `SELECT id,cover FROM hotels WHERE id IN (SELECT value FROM json_each(?)) AND cover!='' AND `+live, string(list))
	out := map[int64]string{}
	for _, r := range rows {
		out[r["id"].(int64)] = "/directory/photo/" + r["cover"].(string) + "-400.jpg"
	}
	return out, err
}

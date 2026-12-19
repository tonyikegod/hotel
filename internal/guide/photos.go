package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Approving photos (T89). A photo may be shown only while a permission record
// covers it, whoever asks and however many they choose. Every decision is a
// job, small or large, so there is one set of rules.

// photoOrder is how a hotel's photos are shown; the first is its cover: the
// one a person chose, else a clear photo, lying rather than standing, of the
// outside, then the reception, a bedroom, or the pool and other facilities. A
// logo comes last, and so does a bathroom.
const photoOrder = `main DESC,graphic=1,clear=0,` + kindRank + `,width<height,min(width,1200) DESC,id`

const kindRank = `CASE category WHEN 'exterior' THEN 0 WHEN 'entrance' THEN 1 WHEN 'reception' THEN 2 WHEN 'suite' THEN 3 WHEN 'room_executive' THEN 3 WHEN 'room_deluxe' THEN 3 WHEN 'room' THEN 3 WHEN 'room_standard' THEN 3
 WHEN 'pool' THEN 4 WHEN 'garden' THEN 4 WHEN 'facility' THEN 5 WHEN 'restaurant' THEN 5 WHEN 'bar' THEN 6 WHEN 'conference' THEN 6 WHEN 'event' THEN 6 WHEN 'gym' THEN 6 WHEN '' THEN 7 WHEN 'parking' THEN 8 ELSE 9 END`

// setCover gives a hotel its cover again after its photos changed.
const setCover = `cover=coalesce((SELECT sha256 FROM images WHERE hotel_id=hotels.id AND status='approved' ORDER BY ` + photoOrder + ` LIMIT 1),'')`

const sharedPhoto = `EXISTS(SELECT 1 FROM images x WHERE x.sha256=i.sha256 AND x.hotel_id!=i.hotel_id AND x.status!='rejected')`

// whyBlocked is the one reason a photo (i) of a hotel (h) can't be approved,
// or ”. The worst comes first.
const whyBlocked = `CASE WHEN i.broken=1 THEN 'file' WHEN h.lifecycle='archived' THEN 'archived'
 WHEN h.id IN (SELECT a FROM duplicates WHERE status='open' UNION ALL SELECT b FROM duplicates WHERE status='open') THEN 'double'
 WHEN ` + sharedPhoto + ` THEN 'shared' WHEN i.permission_id=0 THEN 'permission' ELSE '' END`

// Choice is which photos a person means: some ticked ones, or a whole list.
type Choice struct {
	IDs  []int64
	List *PhotoAsk
}

func (c Choice) query() (from, where string, args []any, err error) {
	if c.List != nil {
		return c.List.query()
	}
	if len(c.IDs) == 0 || len(c.IDs) > 1000 {
		return "", "", nil, problem("choose between 1 and 1,000 photos, or a whole list")
	}
	ids, _ := json.Marshal(c.IDs)
	return `images i`, `i.id IN (SELECT value FROM json_each(?))`, []any{string(ids)}, nil
}

// Preview is what a decision would do, before anybody makes it.
type Preview struct {
	Chosen   int              `json:"chosen"`
	Eligible int              `json:"eligible"`
	Blocked  map[string]int64 `json:"blocked"` // why: how many
	Hotels   int64            `json:"hotels"`  // of the eligible ones
	Public   int64            `json:"public"`  // eligible ones guests would see at once
	Records  []Row            `json:"records"` // the permissions they rest on
}

// Check says how many of the chosen photos can be approved, and why others can't.
func (g *Store) Check(ctx context.Context, c Choice) (Preview, error) {
	out := Preview{Blocked: map[string]int64{}, Records: []Row{}}
	from, where, args, err := c.query()
	if err != nil {
		return out, err
	}
	rows, err := g.rows(ctx, `SELECT why,permission_id,count(*) n,count(DISTINCT hotel_id) hotels,sum(shows) shows FROM
	 (SELECT `+whyBlocked+` why,i.permission_id,i.hotel_id,h.lifecycle='published' shows FROM images i JOIN hotels h ON h.id=i.hotel_id
	  WHERE i.id IN (SELECT i.id FROM `+from+` WHERE `+where+`)) GROUP BY why,CASE why WHEN '' THEN permission_id ELSE 0 END`, args...)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		n := r["n"].(int64)
		out.Chosen += int(n)
		if why := r["why"].(string); why != "" {
			out.Blocked[why] = n
			continue
		}
		out.Eligible += int(n)
		out.Hotels += r["hotels"].(int64) // a hotel under two permissions counts twice: put right below
		out.Public += r["shows"].(int64)
		if len(out.Records) < 20 {
			p, err := g.rows(ctx, `SELECT id,giver,how,given_on FROM permissions WHERE id=?`, r["permission_id"])
			if err != nil {
				return out, err
			}
			if len(p) > 0 {
				p[0]["photos"] = n
				out.Records = append(out.Records, p[0])
			}
		}
	}
	if len(out.Records) > 1 {
		err = g.DB.QueryRowContext(ctx, `SELECT count(DISTINCT hotel_id) FROM (SELECT `+whyBlocked+` why,i.hotel_id FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.id IN (SELECT i.id FROM `+from+` WHERE `+where+`)) WHERE why=''`, args...).Scan(&out.Hotels)
	}
	return out, err
}

// ---- permission ----

// Permission is what an administrator writes down about a real document.
type Permission struct {
	Scope, Giver, How, GivenOn, Details string
	Import                              int64
	Hotels, Photos                      []int64
	FileName                            string
	File                                []byte
}

// covers says whether the permission p covers the photo named images.
const covers = `(p.scope='photos' AND EXISTS(SELECT 1 FROM permission_photos x WHERE x.permission_id=p.id AND x.image_id=images.id)
 OR p.scope='hotels' AND EXISTS(SELECT 1 FROM permission_hotels x WHERE x.permission_id=p.id AND x.hotel_id=images.hotel_id)
 OR p.scope='import' AND p.import_id=images.import_id)`

// AddPermission keeps a permission and puts it on every photo it covers that
// has none yet. It shows nothing to anybody: approving is a second step.
func (g *Store) AddPermission(ctx context.Context, who string, p Permission) (id, photos int64, err error) {
	p.Giver, p.Details = clean(p.Giver, 160), clean(p.Details, 1000)
	day, dayErr := time.Parse("2006-01-02", p.GivenOn)
	switch {
	case len(p.Giver) < 5:
		return 0, 0, problem("write who gave the permission: their name, and what they are at the hotel")
	case p.How != "letter" && p.How != "email" && p.How != "message" && p.How != "contract" && p.How != "licence":
		return 0, 0, problem("choose how the permission was given")
	case dayErr != nil || day.After(g.Now().Add(24*time.Hour)) || day.Year() < 1990:
		return 0, 0, problem("give the date on the permission. It can't be in the future")
	case len(p.Details) < 15:
		return 0, 0, problem("write what the permission allows, and where the original is kept")
	case p.Scope == "photos" && (len(p.Photos) == 0 || len(p.Photos) > 1000):
		return 0, 0, problem("choose between 1 and 1,000 photos")
	case p.Scope == "hotels" && (len(p.Hotels) == 0 || len(p.Hotels) > 200):
		return 0, 0, problem("choose between 1 and 200 hotels")
	case p.Scope == "import" && len(p.File) == 0:
		return 0, 0, problem("a permission for a whole import needs the signed document itself")
	case p.Scope != "photos" && p.Scope != "hotels" && p.Scope != "import":
		return 0, 0, problem("say what the permission covers")
	}
	file, mime := "", ""
	if len(p.File) > 0 {
		if file, mime, err = g.keepDocument(p.File); err != nil {
			return 0, 0, err
		}
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO permissions(scope,import_id,giver,how,given_on,details,file,file_name,mime,created_by,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			p.Scope, p.Import, p.Giver, p.How, p.GivenOn, p.Details, file, clean(filepath.Base(p.FileName), 120), mime, who, g.ts())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		hotel := int64(0)
		switch p.Scope {
		case "photos":
			err = g.cover(tx, `INSERT OR IGNORE INTO permission_photos SELECT ?,id FROM images WHERE id IN (SELECT value FROM json_each(?))`, id, p.Photos)
		case "hotels":
			if len(p.Hotels) == 1 {
				hotel = p.Hotels[0]
			}
			err = g.cover(tx, `INSERT OR IGNORE INTO permission_hotels SELECT ?,id FROM hotels WHERE id IN (SELECT value FROM json_each(?))`, id, p.Hotels)
		case "import":
			var n int
			if err = tx.QueryRow(`SELECT count(*) FROM imports WHERE id=? AND kind='images' AND dry=0`, p.Import).Scan(&n); err == nil && n == 0 {
				err = problem("choose a photo import")
			}
		}
		if err != nil {
			return err
		}
		// A photo approved earlier keeps what it was approved with.
		if res, err = tx.Exec(`UPDATE images SET permission_id=?1 WHERE permission_id=0 AND status!='approved' AND EXISTS(SELECT 1 FROM permissions p WHERE p.id=?1 AND `+covers+`)`, id); err != nil {
			return err
		}
		photos, _ = res.RowsAffected()
		return g.log(tx, who, "permission_added", hotel, "permission "+strconv.FormatInt(id, 10)+", "+p.Giver+", "+p.How+" of "+p.GivenOn+", "+strconv.FormatInt(photos, 10)+" photos")
	})
	if err != nil && file != "" {
		os.Remove(filepath.Join(g.Dir, "evidence", file))
	}
	return id, photos, err
}

// cover ties a permission to each of ids; all of them must exist.
func (g *Store) cover(tx *sql.Tx, insert string, id int64, ids []int64) error {
	seen := map[int64]bool{}
	for _, x := range ids {
		seen[x] = true
	}
	list, _ := json.Marshal(ids)
	res, err := tx.Exec(insert, id, string(list))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); int(n) != len(seen) {
		return problem("one of them is not in the directory any more. Look at the list again")
	}
	return nil
}

// keepDocument keeps a PDF or picture privately and gives its name.
func (g *Store) keepDocument(data []byte) (file, mime string, err error) {
	mime = http.DetectContentType(data)
	ext := map[string]string{"application/pdf": ".pdf", "image/jpeg": ".jpg", "image/png": ".png"}[mime]
	if ext == "" || len(data) > 5<<20 {
		return "", "", problem("send a PDF, JPG or PNG of up to 5 MB")
	}
	if file, err = random(16); err != nil {
		return "", "", err
	}
	file += ext
	return file, mime, os.WriteFile(filepath.Join(g.Dir, "evidence", file), data, 0o600)
}

// PermissionFile is the document of a permission, for administrators only.
func (g *Store) PermissionFile(ctx context.Context, id int64) (path, mime string, err error) {
	err = g.DB.QueryRowContext(ctx, `SELECT file,mime FROM permissions WHERE id=? AND file!=''`, id).Scan(&path, &mime)
	return filepath.Join(g.Dir, "evidence", filepath.Base(path)), mime, missing(err)
}

// EndPermission takes a permission back. Its photos leave the public site at
// once, unless another permission covers them too.
func (g *Store) EndPermission(ctx context.Context, who string, id int64, why string) (hidden int64, err error) {
	if why = clean(why, 300); len(why) < 5 {
		return 0, problem("write why it ends")
	}
	err = g.tx(ctx, true, func(tx *sql.Tx) error {
		if one(tx.Exec(`UPDATE permissions SET ended_by=?,ended_at=?,ended_why=? WHERE id=? AND ended_at=''`, who, g.ts(), why, id)) != nil {
			return problem("this permission has already ended")
		}
		var hotels string
		if err := tx.QueryRow(`SELECT json_group_array(DISTINCT hotel_id) FROM images WHERE permission_id=? AND status='approved'`, id).Scan(&hotels); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE images SET permission_id=coalesce((SELECT p.id FROM permissions p WHERE p.ended_at='' AND `+covers+` ORDER BY p.scope='import',p.id LIMIT 1),-1) WHERE permission_id=?`, id); err != nil {
			return err
		}
		res, err := tx.Exec(`UPDATE images SET status='staged',main=0,note='',decided_by=?,decided_at=? WHERE permission_id=-1 AND status='approved'`, who, g.ts())
		if err != nil {
			return err
		}
		hidden, _ = res.RowsAffected()
		if _, err := tx.Exec(`UPDATE images SET permission_id=0 WHERE permission_id=-1`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id IN (SELECT value FROM json_each(?))`, g.ts(), hotels); err != nil {
			return err
		}
		return g.log(tx, who, "permission_ended", 0, "permission "+strconv.FormatInt(id, 10)+": "+why+". "+strconv.FormatInt(hidden, 10)+" photos hidden")
	})
	return hidden, err
}

// Permissions is a numbered page of permission records, newest first.
func (g *Store) Permissions(ctx context.Context, q string, ended bool, page, size int) (map[string]any, error) {
	where, a := `(p.ended_at!='')=?`, []any{ended}
	if q = strings.ToLower(clean(q, 80)); q != "" {
		where += ` AND (instr(lower(p.giver||' '||p.details),?)>0 OR EXISTS(SELECT 1 FROM permission_hotels x JOIN hotels h ON h.id=x.hotel_id WHERE x.permission_id=p.id AND instr(lower(h.name),?)>0))`
		a = append(a, q, q)
	}
	return g.paged(ctx, `SELECT p.id,p.scope,p.import_id,p.giver,p.how,p.given_on,p.details,p.file!='' file,p.file_name,p.created_by,p.created_at,p.ended_by,p.ended_at,p.ended_why,
	 (SELECT count(*) FROM permission_hotels x WHERE x.permission_id=p.id) hotels,
	 coalesce((SELECT group_concat(name,', ') FROM (SELECT h.name FROM permission_hotels x JOIN hotels h ON h.id=x.hotel_id WHERE x.permission_id=p.id LIMIT 3)),'') names,
	 (SELECT count(*) FROM images WHERE permission_id!=0 AND permission_id=p.id) photos,(SELECT count(*) FROM images WHERE permission_id!=0 AND permission_id=p.id AND status='approved') approved`,
		`permissions p WHERE `+where, `p.id DESC`, page, size, a...)
}

// paged is one numbered page of any list.
func (g *Store) paged(ctx context.Context, cols, from, order string, page, size int, a ...any) (map[string]any, error) {
	if size < 1 || size > 100 {
		size = 20
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+from, a...).Scan(&total); err != nil {
		return nil, err
	}
	page = min(max(1, page), max(1, (total+size-1)/size))
	rows, err := g.rows(ctx, cols+` FROM `+from+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(a[:len(a):len(a)], size, (page-1)*size)...)
	return map[string]any{"rows": rows, "total": total, "page": page, "size": size}, err
}

// ---- jobs ----

// StartPhotoJob writes down what was chosen. expect is the number the person
// saw and agreed to; if it has changed since, they must look again. action is
// approve, reject, or unpublish, which hides photos and leaves them waiting.
func (g *Store) StartPhotoJob(ctx context.Context, who, action, what string, c Choice, expect int) (int64, error) {
	only, kind := `i.status!='approved'`, ""
	switch action {
	case "approve":
	case "reject":
		only = `i.status!='rejected'`
	case "unpublish":
		only, kind = `i.status='approved'`, "unpublish"
	default:
		return 0, problem("publish, reject or unpublish")
	}
	from, where, args, err := c.query()
	if err != nil {
		return 0, err
	}
	if action == "approve" {
		p, err := g.Check(ctx, c)
		if err != nil {
			return 0, err
		}
		if p.Eligible == 0 {
			return 0, problem("none of these photos can be approved yet: %s", reasons(p.Blocked))
		}
		if p.Eligible != expect {
			return 0, problem("the list has changed: %d photos can be approved now, not %d. Look again before you approve", p.Eligible, expect)
		}
	}
	var id int64
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO photo_jobs(action,kind,what,total,created_by,created_at) VALUES(?,?,?,0,?,?)`, stored(action), kind, clean(what, 200), who, g.ts())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if res, err = tx.Exec(`INSERT INTO photo_job_items(job_id,image_id) SELECT ?,i.id FROM `+from+` WHERE `+where+` AND `+only, append([]any{id}, args...)...); err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return problem("there is nothing to change in this choice")
		}
		if action != "approve" && int(n) != expect {
			return problem("the list has changed: it is %d photos now, not %d. Look again", n, expect)
		}
		if err := overlap(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE photo_jobs SET total=? WHERE id=?`, n, id); err != nil {
			return err
		}
		return g.log(tx, who, "photo_job_"+action, 0, "job "+strconv.FormatInt(id, 10)+": "+strconv.FormatInt(n, 10)+" photos. "+clean(what, 200))
	})
	return id, err
}

// stored is what a job's action is to a program from before T92.
func stored(action string) string {
	if action == "approve" {
		return action
	}
	return "reject"
}

// overlap refuses a job while another one still works on some of its photos.
func overlap(tx *sql.Tx, id int64) error {
	var other sql.NullInt64
	if err := tx.QueryRow(`SELECT min(j.id) FROM photo_job_items a JOIN photo_job_items b ON b.image_id=a.image_id AND b.job_id!=a.job_id AND b.result='' JOIN photo_jobs j ON j.id=b.job_id AND j.status IN ('queued','running') WHERE a.job_id=?`, id).Scan(&other); err != nil {
		return err
	}
	if other.Valid {
		return problem("job %d is already working on some of these photos. Wait until it has finished", other.Int64)
	}
	return nil
}

// UndoPhotoJob puts back what a job did: every photo it changed, unless
// somebody has decided about it again since. A photo is shown again only if it
// still may be.
func (g *Store) UndoPhotoJob(ctx context.Context, who string, of int64) (id int64, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var status string
		var changed, undone int
		if err := tx.QueryRow(`SELECT status,(SELECT count(*) FROM photo_log WHERE job_id=j.id),(SELECT count(*) FROM photo_jobs WHERE undo_of=j.id) FROM photo_jobs j WHERE id=?`, of).Scan(&status, &changed, &undone); err != nil {
			return missing(err)
		}
		switch {
		case status == "queued" || status == "running":
			return problem("stop the job first, or wait until it has finished")
		case undone > 0:
			return problem("this job has been undone already")
		case changed == 0:
			return problem("there is nothing to undo: the job changed no photo, or it is from before jobs could be undone")
		}
		// What a stopped job had not come to yet is not done later either.
		if _, err := tx.Exec(`UPDATE photo_jobs SET status='done',note='Undone before it was finished' WHERE id=? AND status!='done'`, of); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE photo_job_items SET result='skipped',why='undone' WHERE job_id=? AND result=''`, of); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO photo_jobs(action,kind,undo_of,what,total,created_by,created_at) VALUES('reject','undo',?,?,?,?,?)`, of, "Undo of job "+strconv.FormatInt(of, 10), changed, who, g.ts())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		if _, err := tx.Exec(`INSERT INTO photo_job_items(job_id,image_id) SELECT ?,image_id FROM photo_log WHERE job_id=?`, id, of); err != nil {
			return err
		}
		if err := overlap(tx, id); err != nil {
			return err
		}
		return g.log(tx, who, "photo_job_undo", 0, "job "+strconv.FormatInt(id, 10)+" undoes job "+strconv.FormatInt(of, 10)+": "+strconv.Itoa(changed)+" photos")
	})
	return id, err
}

// JobSize is how many photos a job changed.
func (g *Store) JobSize(ctx context.Context, id int64) (n int, err error) {
	err = g.DB.QueryRowContext(ctx, `SELECT count(*) FROM photo_log WHERE job_id=?`, id).Scan(&n)
	return n, err
}

// WhyWords is each reason in words, after "because".
var WhyWords = map[string]string{
	"permission": "no permission is written down for it", "file": "its file is missing on the server", "shared": "another hotel has the same picture",
	"double": "its hotel may be a double, and nobody has decided", "archived": "its hotel is archived", "same": "it was already decided", "gone": "it is no longer in the directory",
	"changed": "somebody decided about it again since", "undone": "the job was undone first",
}

func reasons(blocked map[string]int64) string {
	var out []string
	for k, n := range blocked {
		out = append(out, strconv.FormatInt(n, 10)+" because "+WhyWords[k])
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

const photoBatch = 200

// WorkPhotos does the waiting photo jobs, a batch at a time with a breath
// between, so visitors and other work are never held up. It returns when
// nothing is left or ctx ends; a job cut off goes on at the next call.
func (g *Store) WorkPhotos(ctx context.Context) error {
	var told time.Time
	for ctx.Err() == nil {
		var id int64
		var undoOf int64
		var action, who string
		err := g.DB.QueryRowContext(ctx, `SELECT id,CASE kind WHEN '' THEN action ELSE kind END,undo_of,created_by FROM photo_jobs WHERE status IN ('queued','running') ORDER BY id LIMIT 1`).Scan(&id, &action, &undoOf, &who)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		more := true
		began := time.Now()
		for tries := 0; more && ctx.Err() == nil; {
			// Guests' pages are worked out afresh when photos change. With a
			// large job that is done every few seconds, not for each batch.
			public := time.Since(told) > 3*time.Second
			if more, err = g.photoBatch(ctx, id, undoOf, action, who, public, time.Since(began)); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if tries++; tries < 4 {
					more = true
					pause(ctx, time.Duration(tries)*500*time.Millisecond)
					continue
				}
				if _, e := g.DB.Exec(`UPDATE photo_jobs SET status='failed',note=?,finished_at=? WHERE id=?`, clean(err.Error(), 300), g.ts(), id); e != nil {
					return e
				}
				break
			}
			tries, began = 0, time.Now()
			if public {
				told = time.Now()
			}
			if more {
				pause(ctx, 40*time.Millisecond)
			}
		}
	}
	return ctx.Err()
}

func pause(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// photoBatch decides the next photos of a job in one transaction. took is the
// time since the batch before.
func (g *Store) photoBatch(ctx context.Context, id, undoOf int64, action, who string, public bool, took time.Duration) (more bool, err error) {
	next, err := g.rows(ctx, `SELECT t.image_id id,coalesce(i.sha256,'') sha,coalesce(l.was,'') was FROM photo_job_items t LEFT JOIN images i ON i.id=t.image_id LEFT JOIN photo_log l ON l.job_id=? AND l.image_id=t.image_id WHERE t.job_id=? AND t.result='' ORDER BY t.image_id LIMIT ?`, undoOf, id, photoBatch)
	if err != nil {
		return true, err
	}
	// Look for the files first, so nothing waits for the disk in between.
	gone, unread := map[int64]bool{}, map[int64]string{}
	var ids []int64
	for _, r := range next {
		n := r["id"].(int64)
		ids = append(ids, n)
		if action != "approve" && r["was"] != "approved" || r["sha"] == "" {
			continue // it is not going to be shown
		}
		for _, end := range []string{"-400.jpg", "-800.jpg"} {
			st, err := os.Stat(filepath.Join(g.Dir, "photos", r["sha"].(string)+end))
			if errors.Is(err, fs.ErrNotExist) || err == nil && st.Size() == 0 {
				gone[n] = true
			} else if err != nil {
				unread[n] = "the file could not be read"
			}
		}
	}
	last := len(next) < photoBatch
	err = g.tx(ctx, public || last, func(tx *sql.Tx) error {
		var stop string
		if err := tx.QueryRow(`SELECT stop_by FROM photo_jobs WHERE id=?`, id).Scan(&stop); err != nil {
			return err
		}
		if stop != "" {
			more = false
			_, err := tx.Exec(`UPDATE photo_jobs SET status='stopped',stop_by='',note='Paused by '||stop_by,finished_at=? WHERE id=?`, g.ts(), id)
			return err
		}
		in := func(v any) string { b, _ := json.Marshal(v); return string(b) }
		rows, err := tx.Query(`SELECT i.id,i.hotel_id,i.status,i.main,i.permission_id,`+whyBlocked+`,coalesce(l.was,''),coalesce(l.now,''),coalesce(l.was_main,0),
		 EXISTS(SELECT 1 FROM photo_log x WHERE x.image_id=i.id AND x.job_id>?1) FROM images i JOIN hotels h ON h.id=i.hotel_id LEFT JOIN photo_log l ON l.job_id=?1 AND l.image_id=i.id WHERE i.id IN (SELECT value FROM json_each(?2))`, undoOf, in(ids))
		if err != nil {
			return err
		}
		type photo struct {
			hotel, permission      int64
			status, why            string
			main, wasMain, decided bool
			was, left              string
		}
		have := map[int64]photo{}
		for rows.Next() {
			var n int64
			var p photo
			if err := rows.Scan(&n, &p.hotel, &p.status, &p.main, &p.permission, &p.why, &p.was, &p.left, &p.wasMain, &p.decided); err != nil {
				rows.Close()
				return err
			}
			have[n] = p
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		good := map[string][]int64{} // what they become: which
		var missing, mains []int64
		left := map[string][]int64{} // why skipped
		type group struct {
			hotel, permission int64
			to                string
		}
		done := map[group]int{}
		hotels := map[int64]bool{}
		bad, ok := 0, 0
		for _, n := range ids {
			p, found := have[n]
			to := map[string]string{"approve": "approved", "reject": "rejected", "unpublish": "staged", "undo": p.was}[action]
			why := ""
			switch {
			case !found:
				why = "gone"
			case action == "undo" && (p.status != p.left || p.decided):
				why = "changed"
			case p.status == to:
				why = "same"
			case action == "unpublish" && p.status != "approved":
				why = "same"
			case to == "approved" && gone[n]:
				why = "file"
				missing = append(missing, n)
			case to == "approved" && unread[n] == "":
				why = p.why
			}
			if why != "" {
				left[why] = append(left[why], n)
				continue
			}
			if to == "approved" && unread[n] != "" {
				bad++
				if _, err := tx.Exec(`UPDATE photo_job_items SET result='failed',why=? WHERE job_id=? AND image_id=?`, unread[n], id, n); err != nil {
					return err
				}
				continue
			}
			ok++
			good[to] = append(good[to], n)
			if action == "undo" && to == "approved" && p.wasMain {
				mains = append(mains, n)
			}
			done[group{p.hotel, p.permission, to}]++
			hotels[p.hotel] = true
		}
		if len(missing) > 0 {
			if _, err := tx.Exec(`UPDATE images SET broken=1,damage='missing' WHERE id IN (SELECT value FROM json_each(?))`, in(missing)); err != nil {
				return err
			}
		}
		skipped := 0
		for why, list := range left {
			skipped += len(list)
			if _, err := tx.Exec(`UPDATE photo_job_items SET result='skipped',why=? WHERE job_id=? AND image_id IN (SELECT value FROM json_each(?))`, why, id, in(list)); err != nil {
				return err
			}
		}
		for to, list := range good {
			if _, err := tx.Exec(`INSERT INTO photo_log(job_id,image_id,hotel_id,was,now,was_main,permission_id,at) SELECT ?,id,hotel_id,status,?,main,permission_id,? FROM images WHERE id IN (SELECT value FROM json_each(?))`, id, to, g.ts(), in(list)); err != nil {
				return err
			}
			set, note := `status='`+to+`',main=0,note=?`, "Job "+strconv.FormatInt(id, 10)
			if to == "approved" {
				set = `status='approved',note=coalesce((SELECT giver||', '||how||' of '||given_on FROM permissions WHERE id=images.permission_id),?)`
			} else if to == "staged" {
				note = ""
			}
			if _, err := tx.Exec(`UPDATE images SET `+set+`,decided_by=?,decided_at=? WHERE id IN (SELECT value FROM json_each(?))`, note, who, g.ts(), in(list)); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM photo_job_items WHERE job_id=? AND image_id IN (SELECT value FROM json_each(?))`, id, in(list)); err != nil {
				return err
			}
		}
		if len(mains) > 0 { // the main photo somebody had chosen, unless they chose another since
			if _, err := tx.Exec(`UPDATE images SET main=1 WHERE id IN (SELECT value FROM json_each(?)) AND NOT EXISTS(SELECT 1 FROM images x WHERE x.hotel_id=images.hotel_id AND x.main=1)`, in(mains)); err != nil {
				return err
			}
		}
		if ok > 0 {
			var list []int64
			for h := range hotels {
				list = append(list, h)
			}
			if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id IN (SELECT value FROM json_each(?))`, g.ts(), in(list)); err != nil {
				return err
			}
			for k, n := range done {
				words := strconv.Itoa(n) + " photos, job " + strconv.FormatInt(id, 10)
				if k.to == "approved" {
					words += ", permission " + strconv.FormatInt(k.permission, 10)
				}
				if err := g.log(tx, who, map[string]string{"approved": "photo_approved", "rejected": "photo_rejected", "staged": "photo_unpublished"}[k.to], k.hotel, words); err != nil {
					return err
				}
			}
		}
		more = !last
		end, state := "", "running"
		if last {
			end, state = g.ts(), "done"
		}
		_, err = tx.Exec(`UPDATE photo_jobs SET status=?,ok=ok+?,skipped=skipped+?,failed=failed+?,worked_ms=worked_ms+?,beat_at=?,started_at=CASE started_at WHEN '' THEN ? ELSE started_at END,finished_at=? WHERE id=?`,
			state, ok, skipped, bad, took.Milliseconds(), g.ts(), g.ts(), end, id)
		return err
	})
	if err != nil {
		more = true
	}
	return more, err
}

// StopPhotoJob stops a job after the photos it has in hand. What is decided stays.
func (g *Store) StopPhotoJob(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if one(tx.Exec(`UPDATE photo_jobs SET stop_by=? WHERE id=? AND status IN ('queued','running')`, who, id)) != nil {
			return problem("this job is not running")
		}
		return g.log(tx, who, "photo_job_stopped", 0, "job "+strconv.FormatInt(id, 10))
	})
}

// ResumePhotoJob goes on with what a stopped or failed job has left.
func (g *Store) ResumePhotoJob(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if one(tx.Exec(`UPDATE photo_jobs SET status='queued',note='',finished_at='' WHERE id=? AND status IN ('stopped','failed')`, id)) != nil {
			return problem("this job has nothing left to do")
		}
		return g.log(tx, who, "photo_job_resumed", 0, "job "+strconv.FormatInt(id, 10))
	})
}

const jobCols = `SELECT id,CASE kind WHEN '' THEN action ELSE kind END action,undo_of,coalesce((SELECT max(u.id) FROM photo_jobs u WHERE u.undo_of=photo_jobs.id),0) undone_by,worked_ms,what,status,total,ok,skipped,failed,note,stop_by,created_by,created_at,started_at,beat_at,finished_at`

// PhotoJobs is a numbered page of jobs, newest first.
func (g *Store) PhotoJobs(ctx context.Context, page, size int) (map[string]any, error) {
	return g.paged(ctx, jobCols, `photo_jobs`, `id DESC`, page, size)
}

// PhotoJob is one job, with a page of the photos it left out and why.
func (g *Store) PhotoJob(ctx context.Context, id int64, page int) (map[string]any, error) {
	list, err := g.rows(ctx, jobCols+` FROM photo_jobs WHERE id=?`, id)
	if err != nil || len(list) == 0 {
		return nil, missing(errors.Join(err, sql.ErrNoRows))
	}
	out, err := g.paged(ctx, `SELECT t.image_id id,t.result,t.why,coalesce(h.name,'') hotel,coalesce(h.id,0) hotel_id`, `photo_job_items t LEFT JOIN images i ON i.id=t.image_id LEFT JOIN hotels h ON h.id=i.hotel_id WHERE t.result!='' AND t.job_id=?`, `t.image_id`, page, 20, id)
	if err != nil {
		return nil, err
	}
	for _, r := range out["rows"].([]Row) {
		if w := WhyWords[r["why"].(string)]; w != "" {
			r["why"] = w
		}
	}
	if err := g.DB.QueryRowContext(ctx, `SELECT count(DISTINCT hotel_id) FROM photo_log WHERE job_id=?`, id).Scan(&page); err != nil {
		return nil, err
	}
	list[0]["hotels"] = page
	out["job"] = list[0]
	return out, nil
}

// EachJobPhoto hands over what a job did, photo by photo, for a file.
func (g *Store) EachJobPhoto(ctx context.Context, id int64, fn func(Row) error) error {
	for after := int64(0); ; {
		list, err := g.rows(ctx, `SELECT l.image_id,l.hotel_id,coalesce(h.name,'') hotel,l.was,l.now,l.permission_id,l.at,j.created_by who FROM photo_log l JOIN photo_jobs j ON j.id=l.job_id LEFT JOIN hotels h ON h.id=l.hotel_id WHERE l.job_id=? AND l.image_id>? ORDER BY l.image_id LIMIT 1000`, id, after)
		if err != nil {
			return err
		}
		for _, r := range list {
			if err := fn(r); err != nil {
				return err
			}
			after = r["image_id"].(int64)
		}
		if len(list) < 1000 {
			return nil
		}
	}
}

// ---- numbers ----

// PhotoCounts is the photo centre's numbers, kept for a few seconds.
func (g *Store) PhotoCounts(ctx context.Context) (Row, error) {
	g.photoMu.Lock()
	defer g.photoMu.Unlock()
	saw := g.wrote.Load()
	if g.photoKept != nil && (g.photoSaw == saw && time.Since(g.photoAt) < 15*time.Second || time.Since(g.photoAt) < 2*time.Second && g.photoWork) {
		return g.photoKept, nil
	}
	out := Row{"total": int64(0), "staged": int64(0), "approved": int64(0), "rejected": int64(0)}
	list, err := g.rows(ctx, `SELECT status,category,count(*) n FROM images GROUP BY 1,2`)
	if err != nil {
		return nil, err
	}
	kinds := map[string]int64{}
	for _, r := range list {
		st, n := r["status"].(string), r["n"].(int64)
		out[st], out["total"] = out[st].(int64)+n, out["total"].(int64)+n
		if st == "staged" {
			kinds[r["category"].(string)] += n
		}
	}
	out["kinds"] = kinds
	more, err := g.rows(ctx, `SELECT (SELECT count(*) FROM images WHERE broken=1) broken,(SELECT count(*) FROM images WHERE broken=1 AND damage='corrupt') corrupt,(SELECT count(*) FROM hotels WHERE lifecycle!='archived') hotels,(SELECT count(*) FROM hotels h WHERE `+noPhoto+`) hotels_without,
	 (SELECT count(*) FROM hotels WHERE cover!='') hotels_cover,(SELECT count(*) FROM hotels WHERE cover!='' AND `+live+`) hotels_cover_public,
	 (SELECT count(*) FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.status='approved' AND h.lifecycle='published') public,
	 (SELECT count(*) FROM images WHERE permission_id!=0 AND status='staged') permitted,(SELECT count(*) FROM permissions WHERE ended_at='') permissions,
	 (SELECT count(*) FROM photo_jobs WHERE status IN ('queued','running')) jobs`)
	if err != nil {
		return nil, err
	}
	for k, v := range more[0] {
		out[k] = v
	}
	// These read every photo, and change slowly: once in half a minute will do.
	if g.photoSlow == nil || time.Since(g.photoSlowAt) > 30*time.Second {
		slow, err := g.rows(ctx, `SELECT (SELECT count(*) FROM images i WHERE i.status!='rejected' AND `+copies+`) repeated,
		 (SELECT count(*) FROM images WHERE status!='rejected' AND sha256 IN (SELECT sha256 FROM images WHERE status!='rejected' GROUP BY sha256 HAVING min(hotel_id)!=max(hotel_id))) shared,
		 (SELECT count(*) FROM images WHERE clear=0 AND status!='rejected') poor,(SELECT count(*) FROM images WHERE graphic=1 AND status!='rejected') graphic,(SELECT count(*) FROM images WHERE graphic=-1 AND broken=0) unseen,
		 (SELECT count(DISTINCT hotel_id) FROM images WHERE status!='rejected') hotels_with`)
		if err != nil {
			return nil, err
		}
		says, err := g.rows(ctx, `SELECT licence says,count(*) n FROM images WHERE permission_id=0 AND status='staged' GROUP BY 1 ORDER BY n DESC LIMIT 6`)
		if err != nil {
			return nil, err
		}
		slow[0]["says"] = says
		g.photoSlow, g.photoSlowAt = slow[0], time.Now()
	}
	for k, v := range g.photoSlow {
		out[k] = v
	}
	if out["states"], err = g.rows(ctx, `SELECT CASE h.state WHEN '' THEN 'Not known' ELSE h.state END state,sum(n) total,sum(approved) approved,sum(rejected) rejected,sum(permitted) permitted FROM
	 (SELECT hotel_id,count(*) n,sum(status='approved') approved,sum(status='rejected') rejected,sum(status='staged' AND permission_id!=0) permitted FROM images GROUP BY hotel_id) i JOIN hotels h ON h.id=i.hotel_id GROUP BY 1 ORDER BY total DESC`); err != nil {
		return nil, err
	}
	g.photoKept, g.photoSaw, g.photoAt, g.photoWork = out, saw, time.Now(), more[0]["jobs"].(int64) > 0
	return out, nil
}

// KindWords is what each kind of photo shows, in words for guests.
var KindWords = map[string]string{"exterior": "Outside view", "entrance": "Entrance", "reception": "Reception", "room_standard": "Standard room", "room_deluxe": "Deluxe room", "room_executive": "Executive room", "suite": "Suite", "room": "Bedroom",
	"bathroom": "Bathroom", "restaurant": "Restaurant", "bar": "Bar", "pool": "Swimming pool", "conference": "Conference hall", "event": "Event hall", "gym": "Gym", "parking": "Parking", "garden": "Garden", "facility": "Facilities"}

// kindGroup puts the kinds under the few headings of a gallery.
func kindGroup(kind string) string {
	switch kind {
	case "exterior", "entrance", "garden", "parking":
		return "Outside"
	case "room", "room_standard", "room_deluxe", "room_executive", "suite", "bathroom":
		return "Rooms"
	case "":
		return ""
	}
	return "Facilities"
}

// PhotoWords describes a photo for people who can't see it and for search
// engines, only with what we know: "Deluxe Room at Palm Court, Ikeja, Lagos".
func PhotoWords(room, category, hotel, city, state string) string {
	what := strings.TrimSpace(room)
	if what == "" {
		what = KindWords[category]
	}
	if what == "" {
		what = "Photo"
	}
	if strings.EqualFold(what, hotel) {
		what = "Photo"
	}
	join := " at "
	if what == "Photo" || what == "Outside view" {
		join = " of "
	}
	out := what + join + hotel
	for _, x := range []string{city, state} {
		if x != "" && !strings.HasSuffix(strings.ToLower(out), ", "+strings.ToLower(x)) {
			out += ", " + x
		}
	}
	return out
}

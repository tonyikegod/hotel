package guide

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lists for the admin console: private, and always in pages.

const adminPage = 50

// lastPage is the last page that has rows. Someone may stand on a page whose
// rows were all decided a moment ago: they get the one before it, not a blank.
func lastPage(total int64, size int) int { return max(1, (int(total)+size-1)/size) }

// Row is a line as the console shows it: column name to value.
type Row map[string]any

func (g *Store) rows(ctx context.Context, q string, a ...any) ([]Row, error) {
	rows, err := g.DB.QueryContext(ctx, q, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []Row{}
	for rows.Next() {
		v, at := make([]any, len(cols)), make([]any, len(cols))
		for i := range v {
			at[i] = &v[i]
		}
		if err := rows.Scan(at...); err != nil {
			return nil, err
		}
		r := Row{}
		for i, c := range cols {
			if b, ok := v[i].([]byte); ok {
				v[i] = string(b)
			}
			r[c] = v[i]
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Overview counts each thing separately: an imported record is not a
// registered hotel, and a claim is not a hotel that takes bookings. The answer
// is kept for a few seconds, and dropped at once when something changes here;
// an import in its own process shows within that time. "at" says how old it is.
func (g *Store) Overview(ctx context.Context) (Row, error) {
	g.lookMu.Lock()
	defer g.lookMu.Unlock()
	saw := g.wrote.Load()
	if g.lookKept == nil || g.lookSaw != saw || time.Since(g.lookAt) > 15*time.Second {
		r, err := g.overview(ctx)
		if err != nil {
			return nil, err
		}
		r["at"] = time.Now().UTC().Format(time.RFC3339)
		g.lookKept, g.lookSaw, g.lookAt = r, saw, time.Now()
	}
	out := Row{}
	for k, v := range g.lookKept {
		out[k] = v
	}
	if g.offerAll() { // every published hotel is in the site map (T136)
		out["searchable"], out["too_bare"] = out["published"], 0
	}
	states := []Row{} // a copy: the console adds to these
	for _, s := range g.lookKept["states"].([]Row) {
		c := Row{}
		for k, v := range s {
			c[k] = v
		}
		states = append(states, c)
	}
	out["states"] = states
	return out, nil
}

func (g *Store) overview(ctx context.Context) (Row, error) {
	list, err := g.rows(ctx, `SELECT count(*) imported,
	 coalesce(sum(`+live+`),0) published,coalesce(sum(`+live+` AND thin<15),0) searchable,coalesce(sum(`+live+` AND thin=15),0) too_bare,
	 coalesce(sum(lifecycle='draft'),0) drafts,coalesce(sum(lifecycle='reviewed'),0) reviewed,coalesce(sum(lifecycle='archived'),0) archived,
	 coalesce(sum(address_ok=1 AND lifecycle!='archived'),0) with_address,coalesce(sum(address_ok=0 AND lifecycle!='archived'),0) no_address,
	 coalesce(sum(state='' AND lifecycle!='archived'),0) no_state,coalesce(sum(facilities!=0 AND lifecycle!='archived'),0) with_facilities,
	 coalesce(sum(room_names!='' AND lifecycle!='archived'),0) with_rooms,coalesce(sum(reported_rooms>0 AND lifecycle!='archived'),0) with_room_count,
	 coalesce(sum(phone!=''),0) verified_contacts,coalesce(sum(lat_e6 IS NOT NULL),0) verified_pins,coalesce(sum(cover!=''),0) licensed_photos,
	 coalesce(sum(claim_state='approved'),0) approved_claims,coalesce(sum(tenant_id IS NOT NULL),0) linked,
	 (SELECT count(*) FROM claims WHERE status='pending') claims_waiting,
	 (SELECT count(*) FROM contacts WHERE status='candidate') contacts_waiting,(SELECT count(*) FROM pins WHERE status='candidate') pins_waiting,
	 (SELECT count(*) FROM images WHERE status='staged') images_waiting,(SELECT count(*) FROM images WHERE status='approved') images_approved,
	 (SELECT count(*) FROM hotels h WHERE EXISTS(SELECT 1 FROM images WHERE hotel_id=h.id AND status='staged')) hotels_photo_waiting,
	 (SELECT count(*) FROM duplicates WHERE status='open') duplicates_waiting,(SELECT count(*) FROM `+doubles+`) in_doubt,
	 (SELECT count(*) FROM reports WHERE status='open') reports_waiting,(SELECT count(*) FROM invites WHERE status='draft') invites_draft,
	 (SELECT count(*) FROM invites WHERE status='sent') invites_sent,(SELECT count(*) FROM opt_outs) opt_outs FROM hotels`)
	if err != nil {
		return nil, err
	}
	r := list[0]
	if r["states"], err = g.rows(ctx, `SELECT CASE state WHEN '' THEN 'Not known' ELSE state END state,count(*) imported,sum(`+live+`) published,sum(address_ok=1) addressed,sum(phone!='') contacts,sum(lat_e6 IS NOT NULL) pins,sum(cover!='') photos,sum(claim_state='approved') claims FROM hotels WHERE lifecycle!='archived' GROUP BY 1 ORDER BY 1`); err != nil {
		return nil, err
	}
	// The import somebody is most likely to ask about: running, else the last.
	last, err := g.rows(ctx, importCols+` ORDER BY status='running' DESC,status='queued' DESC,id DESC LIMIT 1`)
	if err == nil && len(last) > 0 {
		r["import"] = last[0]
	}
	return r, err
}

const importCols = `SELECT id,kind,file,dry,status,position,total,tried,run_at,run_from,stop_by,added,changed,same,skipped,note,asked_by,created_at,started_at,beat_at,finished_at,substr(sha256,1,12) sha,(SELECT count(*) FROM import_problems WHERE import_id=imports.id) problems FROM imports`

// Work is what a reviewer asks to see.
type Work struct {
	Queue, State, City, Claim, Q string
	After                        int64  // the old way to go on: after this record
	Page, Size                   int    // or numbered pages
	Sort                         string // name, newest or fullest
}

// What waits is found once (IN), not looked up again for each hotel: that took
// seconds once thousands of positions waited (T146).
var queues = map[string]string{
	"":           "1",
	"draft":      "lifecycle='draft'",
	"reviewed":   "lifecycle='reviewed'",
	"published":  "lifecycle='published'",
	"archived":   "lifecycle='archived'",
	"no_address": "address_ok=0 AND lifecycle!='archived'",
	"no_state":   "state='' AND lifecycle!='archived'",
	"contacts":   "id IN (SELECT hotel_id FROM contacts WHERE status='candidate')",
	"pins":       "id IN (SELECT hotel_id FROM pins WHERE status='candidate')",
	"no_photos":  noPhoto,
	"doubles":    "lifecycle!='archived' AND id IN " + doubles,
	// The lists behind the numbers on the overview: the same conditions.
	"addressed": "address_ok=1 AND lifecycle!='archived'",
	"phoned":    "phone!=''",
	"pinned":    "lat_e6 IS NOT NULL",
	"pictured":  "cover!=''",
	"claimed":   "claim_state='approved'",
	"joined":    "tenant_id IS NOT NULL",
	"images":    "id IN (SELECT hotel_id FROM images WHERE status='staged')",
}

func (w Work) where() (string, []any, error) {
	c, ok := queues[w.Queue]
	if !ok {
		return "", nil, problem("unknown list")
	}
	var a []any
	if w.State != "" {
		c += " AND state=?"
		a = append(a, w.State)
	}
	if w.City != "" {
		c += " AND city=? COLLATE NOCASE"
		a = append(a, w.City)
	}
	if w.Claim != "" {
		c += " AND claim_state=?"
		a = append(a, w.Claim)
	}
	for _, x := range strings.Fields(Key(w.Q)) {
		c += " AND (instr(name_key,?)>0 OR instr(lower(city),?)>0 OR source_id=?)"
		a = append(a, x, x, x)
	}
	return c, a, nil
}

// Hotels is a page of records for review, in the order they were imported.
func (g *Store) Hotels(ctx context.Context, w Work) (map[string]any, error) {
	c, a, err := w.where()
	if err != nil {
		return nil, err
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM hotels h WHERE `+c, a...).Scan(&total); err != nil {
		return nil, err
	}
	cols := `SELECT id,name,state,city,lga,address,address_ok,lifecycle,claim_state,phone,lat_e6 IS NOT NULL pin,cover!='' photo,source,source_id,reported_rooms,id IN ` + doubles + ` doubt,updated_at FROM hotels h WHERE `
	if w.Page == 0 {
		list, err := g.rows(ctx, cols+c+` AND id>? ORDER BY id LIMIT ?`, append(a, w.After, adminPage)...)
		return map[string]any{"hotels": list, "total": total, "size": adminPage}, err
	}
	if w.Size < 1 || w.Size > 100 {
		w.Size = 25
	}
	order := map[string]string{"": "name_key,id", "name": "name_key,id", "newest": "id DESC", "changed": "updated_at DESC,id DESC", "fullest": "thin,name_key,id"}[w.Sort]
	if order == "" {
		return nil, problem("unknown order")
	}
	w.Page = min(w.Page, max(1, (total+w.Size-1)/w.Size))
	list, err := g.rows(ctx, cols+c+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(a, w.Size, (w.Page-1)*w.Size)...)
	return map[string]any{"hotels": list, "total": total, "size": w.Size, "page": w.Page}, err
}

// IDs finds up to 500 records of a list, for one decision on all of them.
func (g *Store) IDs(ctx context.Context, w Work) ([]int64, error) {
	c, a, err := w.where()
	if err != nil {
		return nil, err
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT id FROM hotels h WHERE `+c+` ORDER BY id LIMIT 500`, a...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Record is everything we hold on one hotel.
func (g *Store) Record(ctx context.Context, id int64) (Row, error) {
	list, err := g.rows(ctx, `SELECT id,source,source_id,source_url,source_state,reuse,name,state,city,lga,address,address_ok,property_type,reported_rooms,fixed,publish_basis,publish_by,publish_at,`+whyNot+` why_not,amenities,lifecycle,claim_state,coalesce(tenant_id,0) tenant_id,phone,email,lat_e6,lng_e6,pin_precision,created_at,updated_at FROM hotels WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	r := list[0]
	for k, q := range map[string]string{
		"contacts": `SELECT c.id,kind,raw,value,source,source_url,status,note,decided_by,decided_at,(SELECT count(DISTINCT hotel_id) FROM contacts x WHERE x.kind=c.kind AND x.value=c.value AND x.hotel_id!=c.hotel_id AND x.status!='rejected') shared FROM contacts c WHERE hotel_id=? ORDER BY id LIMIT 50`,
		"pins":     `SELECT p.id,p.lat_e6,p.lng_e6,p.source,p.evidence,p.precision,p.warning,p.status,p.decided_by,p.review_note,` + versionSQL + ` FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.hotel_id=? ORDER BY p.status='approved' DESC,p.id LIMIT 20`,
		"images":   `SELECT id,room,licence,note,width,height,bytes,status,source_url,clear,category,main,broken,sha256=(SELECT cover FROM hotels WHERE id=hotel_id) cover,(SELECT count(DISTINCT x.hotel_id) FROM images x WHERE x.sha256=images.sha256 AND x.hotel_id!=images.hotel_id AND x.status!='rejected') shared FROM images WHERE hotel_id=? ORDER BY id LIMIT 40`,
		"rooms":    `SELECT name,rate_kobo,seen_at FROM observed_rooms WHERE hotel_id=? ORDER BY id LIMIT 40`,
		"audit":    `SELECT who,action,details,created_at FROM audit WHERE hotel_id=? ORDER BY id DESC LIMIT 50`,
	} {
		if r[k], err = g.rows(ctx, q, id); err != nil {
			return nil, err
		}
	}
	shortVersions(r["pins"].([]Row))
	return r, nil
}

// Duplicates waiting for a decision.
func (g *Store) Duplicates(ctx context.Context, after int64) ([]Row, error) {
	return g.rows(ctx, `SELECT d.id,d.reason,a.id a,a.name a_name,a.city a_city,a.address a_address,a.state state,b.id b,b.name b_name,b.city b_city,b.address b_address FROM duplicates d JOIN hotels a ON a.id=d.a JOIN hotels b ON b.id=d.b WHERE d.status='open' AND d.id>? ORDER BY d.id LIMIT ?`, after, adminPage)
}

// Claims lists ownership claims, newest first.
func (g *Store) Claims(ctx context.Context, status string, before int64) ([]Row, error) {
	list, err := g.rows(ctx, `SELECT c.id,c.hotel_id,h.name hotel,h.city,h.state,h.address,c.phone,c.name,c.role,c.status,c.verified_at,c.reason,c.evidence_note,c.callback_note,c.decided_by,c.decided_at,c.created_at,coalesce(h.tenant_id,0) tenant_id,
	 (SELECT count(*) FROM claims x WHERE x.hotel_id=c.hotel_id AND x.id!=c.id AND x.status='pending') others
	 FROM claims c JOIN hotels h ON h.id=c.hotel_id WHERE c.status=? AND (?=0 OR c.id<?) ORDER BY c.id DESC LIMIT ?`, status, before, before, adminPage)
	for _, r := range list {
		if err == nil {
			r["files"], err = g.rows(ctx, `SELECT id,name,bytes,created_at FROM evidence WHERE claim_id=?`, r["id"])
		}
	}
	return list, err
}

// EvidenceFile finds a claimant's document on disk.
func (g *Store) EvidenceFile(ctx context.Context, id int64) (path, mime string, err error) {
	err = g.DB.QueryRowContext(ctx, `SELECT file,mime FROM evidence WHERE id=?`, id).Scan(&path, &mime)
	return filepath.Join(g.Dir, "evidence", filepath.Base(path)), mime, missing(err)
}

// ImageFile finds a staged photo on disk, small or large.
func (g *Store) ImageFile(ctx context.Context, id int64, large bool) (path string, err error) {
	err = g.DB.QueryRowContext(ctx, `SELECT sha256 FROM images WHERE id=?`, id).Scan(&path)
	return filepath.Join(g.Dir, "photos", filepath.Base(path)+map[bool]string{false: "-400.jpg", true: "-800.jpg"}[large]), missing(err)
}

// Invites lists invitations, newest first.
func (g *Store) Invites(ctx context.Context, before int64) ([]Row, error) {
	return g.rows(ctx, `SELECT i.id,i.hotel_id,h.name hotel,h.state,i.phone,i.text,i.basis,i.status,i.error,i.created_by,i.sent_by,i.sent_at,i.created_at FROM invites i JOIN hotels h ON h.id=i.hotel_id WHERE ?=0 OR i.id<? ORDER BY i.id DESC LIMIT ?`, before, before, adminPage)
}

// Imports lists imports and the files waiting in the inbox.
func (g *Store) Imports(ctx context.Context, before int64) (map[string]any, error) {
	list, err := g.rows(ctx, importCols+` WHERE ?=0 OR id<? ORDER BY id DESC LIMIT ?`, before, before, adminPage)
	if err != nil {
		return nil, err
	}
	files := []Row{}
	dir, err := os.ReadDir(filepath.Join(g.Dir, "inbox"))
	if err != nil {
		return nil, err
	}
	for _, e := range dir {
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if i, err := e.Info(); err == nil && e.Type().IsRegular() && len(files) < 100 && strings.Contains(" .json .jsonl .ndjson .db .sqlite .sqlite3 ", " "+ext+" ") && ext != "" {
			files = append(files, Row{"name": e.Name(), "bytes": i.Size()})
		}
	}
	return map[string]any{"imports": list, "files": files}, nil
}

// Problems are the records an import couldn't use fully.
func (g *Store) Problems(ctx context.Context, id, after int64) ([]Row, error) {
	return g.rows(ctx, `SELECT id,source_id,problem FROM import_problems WHERE import_id=? AND id>? ORDER BY id LIMIT ?`, id, after, adminPage)
}

// AuditLog is everything done to the guide, newest first.
func (g *Store) AuditLog(ctx context.Context, before int64) ([]Row, error) {
	return g.rows(ctx, `SELECT a.id,a.who,a.action,a.hotel_id,coalesce(h.name,'') hotel,a.details,a.created_at FROM audit a LEFT JOIN hotels h ON h.id=a.hotel_id WHERE ?=0 OR a.id<? ORDER BY a.id DESC LIMIT ?`, before, before, adminPage)
}

// Tell adds a line to the audit log for something done outside this package.
func (g *Store) Tell(ctx context.Context, who, action string, hotel int64, details string) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error { return g.log(tx, who, action, hotel, details) })
}

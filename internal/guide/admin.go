package guide

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
)

// Lists for the admin console: private, and always in pages.

const adminPage = 50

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
// registered hotel, and a claim is not a hotel that takes bookings.
func (g *Store) Overview(ctx context.Context) (Row, error) {
	list, err := g.rows(ctx, `SELECT (SELECT count(*) FROM hotels) imported,
	 (SELECT count(*) FROM hotels WHERE lifecycle='published' AND tenant_id IS NULL) published,
	 (SELECT count(*) FROM hotels WHERE lifecycle='published' AND tenant_id IS NULL AND thin<15) searchable,
	 (SELECT count(*) FROM hotels WHERE lifecycle='published' AND tenant_id IS NULL AND thin=15) too_bare,
	 (SELECT count(*) FROM hotels WHERE lifecycle='draft') drafts,
	 (SELECT count(*) FROM hotels WHERE lifecycle='reviewed') reviewed,
	 (SELECT count(*) FROM hotels WHERE address_ok=1 AND lifecycle!='archived') with_address,
	 (SELECT count(*) FROM hotels WHERE facilities!=0 AND lifecycle!='archived') with_facilities,
	 (SELECT count(*) FROM hotels WHERE room_names!='' AND lifecycle!='archived') with_rooms,
	 (SELECT count(*) FROM hotels WHERE reported_rooms>0 AND lifecycle!='archived') with_room_count,
	 (SELECT count(DISTINCT hotel_id) FROM images WHERE status='staged') hotels_photo_waiting,
	 (SELECT count(*) FROM hotels WHERE lifecycle='archived') archived,
	 (SELECT count(*) FROM hotels WHERE phone!='') verified_contacts,
	 (SELECT count(*) FROM hotels WHERE lat_e6 IS NOT NULL) verified_pins,
	 (SELECT count(*) FROM hotels WHERE cover!='') licensed_photos,
	 (SELECT count(*) FROM hotels WHERE claim_state='approved') approved_claims,
	 (SELECT count(*) FROM hotels WHERE tenant_id IS NOT NULL) linked,
	 (SELECT count(*) FROM claims WHERE status='pending') claims_waiting,
	 (SELECT count(*) FROM hotels WHERE address_ok=0 AND lifecycle!='archived') no_address,
	 (SELECT count(*) FROM hotels WHERE state='' AND lifecycle!='archived') no_state,
	 (SELECT count(*) FROM contacts WHERE status='candidate') contacts_waiting,
	 (SELECT count(*) FROM pins WHERE status='candidate') pins_waiting,
	 (SELECT count(*) FROM images WHERE status='staged') images_waiting,
	 (SELECT count(*) FROM duplicates WHERE status='open') duplicates_waiting,
	 (SELECT count(*) FROM reports WHERE status='open') reports_waiting,
	 (SELECT count(*) FROM invites WHERE status='draft') invites_draft,
	 (SELECT count(*) FROM invites WHERE status='sent') invites_sent,
	 (SELECT count(*) FROM opt_outs) opt_outs`)
	if err != nil {
		return nil, err
	}
	r := list[0]
	if r["waits"], err = g.rows(ctx, `SELECT waits why,count(*) n FROM hotels WHERE lifecycle='draft' AND waits!='' GROUP BY 1 ORDER BY 2 DESC`); err != nil {
		return nil, err
	}
	if r["states"], err = g.rows(ctx, `SELECT CASE state WHEN '' THEN 'Not known' ELSE state END state,count(*) imported,sum(lifecycle='published') published,sum(phone!='') contacts,sum(lat_e6 IS NOT NULL) pins,sum(cover!='') photos,sum(claim_state='approved') claims FROM hotels WHERE lifecycle!='archived' GROUP BY 1 ORDER BY 1`); err != nil {
		return nil, err
	}
	return r, nil
}

// Work is what a reviewer asks to see.
type Work struct {
	Queue, State, Q string
	After           int64
}

var queues = map[string]string{
	"":           "1",
	"draft":      "lifecycle='draft'",
	"reviewed":   "lifecycle='reviewed'",
	"published":  "lifecycle='published'",
	"archived":   "lifecycle='archived'",
	"no_address": "address_ok=0 AND lifecycle!='archived'",
	"no_state":   "state='' AND lifecycle!='archived'",
	"contacts":   "EXISTS(SELECT 1 FROM contacts WHERE hotel_id=h.id AND status='candidate')",
	"pins":       "EXISTS(SELECT 1 FROM pins WHERE hotel_id=h.id AND status='candidate')",
	"twins":      "lifecycle='draft' AND waits='" + waitTwin + "'",
	"images":     "EXISTS(SELECT 1 FROM images WHERE hotel_id=h.id AND status='staged')",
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
	list, err := g.rows(ctx, `SELECT id,name,state,city,address,address_ok,lifecycle,claim_state,waits,phone,lat_e6 IS NOT NULL pin,cover!='' photo,source,source_id FROM hotels h WHERE `+c+` AND id>? ORDER BY id LIMIT ?`, append(a, w.After, adminPage)...)
	return map[string]any{"hotels": list, "total": total, "size": adminPage}, err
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
	list, err := g.rows(ctx, `SELECT id,source,source_id,source_url,source_state,reuse,name,state,city,lga,address,address_ok,property_type,reported_rooms,waits,amenities,lifecycle,claim_state,coalesce(tenant_id,0) tenant_id,phone,email,lat_e6,lng_e6,pin_precision,locked,created_at,updated_at FROM hotels WHERE id=?`, id)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	r := list[0]
	for k, q := range map[string]string{
		"contacts": `SELECT c.id,kind,raw,value,source,source_url,status,note,decided_by,decided_at,(SELECT count(DISTINCT hotel_id) FROM contacts x WHERE x.kind=c.kind AND x.value=c.value AND x.hotel_id!=c.hotel_id AND x.status!='rejected') shared FROM contacts c WHERE hotel_id=? ORDER BY id LIMIT 50`,
		"pins":     `SELECT id,lat_e6,lng_e6,source,evidence,precision,warning,status,decided_by FROM pins WHERE hotel_id=? ORDER BY id LIMIT 20`,
		"images":   `SELECT id,room,licence,note,width,height,status,source_url,clear,(SELECT count(DISTINCT x.hotel_id) FROM images x WHERE x.sha256=images.sha256 AND x.hotel_id!=images.hotel_id AND x.status!='rejected') shared FROM images WHERE hotel_id=? ORDER BY id LIMIT 40`,
		"rooms":    `SELECT name,rate_kobo,seen_at FROM observed_rooms WHERE hotel_id=? ORDER BY id LIMIT 40`,
		"audit":    `SELECT who,action,details,created_at FROM audit WHERE hotel_id=? ORDER BY id DESC LIMIT 50`,
	} {
		if r[k], err = g.rows(ctx, q, id); err != nil {
			return nil, err
		}
	}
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

// ImageFile finds a staged photo on disk.
func (g *Store) ImageFile(ctx context.Context, id int64) (path string, err error) {
	err = g.DB.QueryRowContext(ctx, `SELECT sha256 FROM images WHERE id=?`, id).Scan(&path)
	return filepath.Join(g.Dir, "photos", filepath.Base(path)+"-400.jpg"), missing(err)
}

// Invites lists invitations, newest first.
func (g *Store) Invites(ctx context.Context, before int64) ([]Row, error) {
	return g.rows(ctx, `SELECT i.id,i.hotel_id,h.name hotel,h.state,i.phone,i.text,i.basis,i.status,i.error,i.created_by,i.sent_by,i.sent_at,i.created_at FROM invites i JOIN hotels h ON h.id=i.hotel_id WHERE ?=0 OR i.id<? ORDER BY i.id DESC LIMIT ?`, before, before, adminPage)
}

// Imports lists imports and the files waiting in the inbox.
func (g *Store) Imports(ctx context.Context, before int64) (map[string]any, error) {
	list, err := g.rows(ctx, `SELECT id,kind,file,dry,status,position,added,changed,same,skipped,note,asked_by,created_at,started_at,beat_at,finished_at,substr(sha256,1,12) sha,(SELECT count(*) FROM import_problems WHERE import_id=imports.id) problems FROM imports WHERE ?=0 OR id<? ORDER BY id DESC LIMIT ?`, before, before, adminPage)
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

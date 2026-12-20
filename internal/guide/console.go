package guide

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// What the admin console asks of the guide (T88): photos, places and the
// follow-up of hotels that haven't joined. Always a page at a time.

// Categories are the kinds of photo, in the order the console offers them.
var Categories = []string{"exterior", "entrance", "reception", "room_standard", "room_deluxe", "room_executive", "suite", "room", "bathroom", "restaurant", "bar", "pool", "conference", "event", "gym", "parking", "garden", "facility"}

const copies = `i.look!='' AND i.id NOT IN (SELECT min(id) FROM images WHERE look!='' AND status!='rejected' GROUP BY hotel_id,look)`

// repeated is a photo (i) of which the same hotel has an earlier copy.
const repeated = `i.status!='rejected' AND i.look!='' AND EXISTS(SELECT 1 FROM images x WHERE x.hotel_id=i.hotel_id AND x.look=i.look AND x.look!='' AND x.id<i.id AND x.status!='rejected')`

func category(s string) bool {
	for _, c := range Categories {
		if c == s {
			return true
		}
	}
	return s == ""
}

// PhotoAsk is which photos to show.
type PhotoAsk struct {
	Status, State, City, Category, Q string
	Only                             string // "", shared, repeated, poor, graphic, broken, missing, corrupt, plain (no category yet), ready, permitted or bare (no permission)
	Show                             string // "", public or hidden: whether guests can see the hotel
	Hotel, Permission, Import        int64
	Page, Size                       int
}

// query is the photos asked for, as images i. The page, its total and a
// decision about the whole list all use it, so they can't disagree.
func (p PhotoAsk) query() (from, where string, a []any, err error) {
	if p.Status == "" {
		p.Status = "staged"
	}
	if p.Status != "staged" && p.Status != "approved" && p.Status != "rejected" || p.Category != "" && !category(p.Category) {
		return "", "", nil, problem("unknown list")
	}
	from, where, a = `images i`, `i.status=?`, []any{p.Status}
	and := func(c string, v ...any) { where += " AND " + c; a = append(a, v...) }
	// A state has far fewer hotels than there are photos, so start there.
	if p.State != "" && p.City != "" {
		and(`i.hotel_id IN (SELECT id FROM hotels WHERE state=? AND city=? COLLATE NOCASE)`, p.State, p.City)
	} else if p.State != "" {
		and(`i.hotel_id IN (SELECT id FROM hotels WHERE state=?)`, p.State)
	}
	if p.Q != "" {
		from += ` JOIN hotels h ON h.id=i.hotel_id`
	}
	for i, w := range strings.Fields(Key(p.Q)) {
		if i < 6 {
			and(`(instr(h.find_key,?)>0 OR h.source_id=?)`, w, w)
		}
	}
	if p.Category != "" {
		and(`i.category=?`, p.Category)
	}
	if p.Hotel > 0 {
		and(`i.hotel_id=?`, p.Hotel)
	}
	switch p.Only {
	case "":
	case "shared":
		if p.Status == "rejected" {
			and(sharedPhoto)
		} else { // the same answer, read once instead of once for each photo
			and(`i.sha256 IN (SELECT sha256 FROM images WHERE status!='rejected' GROUP BY sha256 HAVING min(hotel_id)!=max(hotel_id))`)
		}
	case "poor":
		and(`i.clear=0`)
	case "broken":
		and(`i.broken=1`)
	case "missing", "corrupt":
		and(`i.broken=1 AND i.damage=?`, p.Only)
	case "repeated": // the same answer as repeated, read once instead of once for each photo
		and(`i.status!='rejected' AND ` + copies)
	case "graphic":
		and(`i.graphic=1`)
	case "bare":
		and(`i.permission_id=0`)
	case "permitted":
		and(`i.permission_id!=0`)
	case "ready": // the few with a permission first, then every other rule
		and(`i.permission_id!=0 AND i.id IN (SELECT i.id FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.permission_id!=0 AND ` + whyBlocked + `='')`)
	case "plain":
		and(`i.category=''`)
	default:
		return "", "", nil, problem("unknown list")
	}
	switch p.Show {
	case "":
	case "public":
		and(`i.hotel_id IN (SELECT id FROM hotels WHERE lifecycle='published')`)
	case "hidden":
		and(`i.hotel_id IN (SELECT id FROM hotels WHERE lifecycle!='published')`)
	default:
		return "", "", nil, problem("unknown list")
	}
	if p.Permission > 0 {
		and(`i.permission_id=? AND i.permission_id!=0`, p.Permission)
	}
	if p.Import > 0 {
		and(`i.import_id=?`, p.Import)
	}
	return from, where, a, nil
}

// Photos is a page of photos with the hotel each one is of.
func (g *Store) Photos(ctx context.Context, p PhotoAsk) (map[string]any, error) {
	from, where, a, err := p.query()
	if err != nil {
		return nil, err
	}
	if p.Size < 1 || p.Size > 60 {
		p.Size = 24
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+from+` WHERE `+where, a...).Scan(&total); err != nil {
		return nil, err
	}
	p.Page = min(max(1, p.Page), max(1, (total+p.Size-1)/p.Size))
	// The page is found first; the rest is looked up only for what is on it.
	list, err := g.rows(ctx, `SELECT i.id,i.hotel_id,i.clear,i.status,i.category,i.category_by!='' category_set,i.main,i.sha256=h.cover cover,i.room,i.licence,i.note,i.source_url,i.width,i.height,i.bytes,i.broken,i.graphic,`+repeated+` again,i.decided_by,i.decided_at,i.import_id,substr(i.sha256,1,12) sha,i.permission_id,h.name hotel,h.city,h.state,h.lifecycle='published' public,`+whyBlocked+` why,
	 (SELECT count(DISTINCT x.hotel_id) FROM images x WHERE x.sha256=i.sha256 AND x.hotel_id!=i.hotel_id AND x.status!='rejected') shared
	 FROM images i JOIN hotels h ON h.id=i.hotel_id WHERE i.id IN (SELECT i.id FROM `+from+` WHERE `+where+` ORDER BY i.id LIMIT ? OFFSET ?) ORDER BY i.id`, append(a, p.Size, (p.Page-1)*p.Size)...)
	return map[string]any{"photos": list, "total": total, "page": p.Page, "size": p.Size}, err
}

const noPhoto = `lifecycle!='archived' AND NOT EXISTS(SELECT 1 FROM images WHERE hotel_id=h.id AND status!='rejected')`

// SetCategory says what up to 100 photos show.
func (g *Store) SetCategory(ctx context.Context, who string, ids []int64, kind string) error {
	if len(ids) == 0 || len(ids) > 100 {
		return problem("choose between 1 and 100 photos")
	}
	if !category(kind) || kind == "" {
		return problem("choose what the photo shows")
	}
	list, _ := json.Marshal(ids)
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE images SET category=?,category_by=? WHERE id IN (SELECT value FROM json_each(?))`, kind, who, string(list))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		return g.log(tx, who, "photos_sorted", 0, strconv.FormatInt(n, 10)+" as "+kind)
	})
}

// SetMain makes an approved photo the hotel's main one.
func (g *Store) SetMain(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, true, func(tx *sql.Tx) error {
		var hotel int64
		var status string
		if err := tx.QueryRow(`SELECT hotel_id,status FROM images WHERE id=?`, id).Scan(&hotel, &status); err != nil {
			return missing(err)
		}
		if status != "approved" {
			return problem("approve the photo first, with the permission to use it")
		}
		if _, err := tx.Exec(`UPDATE images SET main=(id=?) WHERE hotel_id=?`, id, hotel); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE hotels SET updated_at=?,`+setCover+` WHERE id=?`, g.ts(), hotel); err != nil {
			return err
		}
		return g.log(tx, who, "photo_main", hotel, strconv.FormatInt(id, 10))
	})
}

// CheckFiles looks whether the files of the next 2,000 photos are there. It
// returns where to go on, or 0 at the end.
func (g *Store) CheckFiles(ctx context.Context, after int64) (next int64, looked, broken int, err error) {
	list, err := g.rows(ctx, `SELECT id,sha256,broken,damage FROM images WHERE id>? AND status!='rejected' ORDER BY id LIMIT 2000`, after)
	if err != nil {
		return 0, 0, 0, err
	}
	var gone, back []int64
	for _, r := range list {
		id, was := r["id"].(int64), r["broken"].(int64) == 1
		ok := true
		for _, end := range []string{"-400.jpg", "-800.jpg"} {
			if st, err := os.Stat(filepath.Join(g.Dir, "photos", r["sha256"].(string)+end)); err != nil || st.Size() == 0 {
				ok = false
			}
		}
		if !ok {
			broken++
		}
		if !ok && !was {
			gone = append(gone, id)
		} else if ok && was && r["damage"] != "corrupt" {
			back = append(back, id)
		}
		next = id
	}
	if len(list) < 2000 {
		next = 0
	}
	if len(gone)+len(back) > 0 {
		a, _ := json.Marshal(gone)
		b, _ := json.Marshal(back)
		err = g.tx(ctx, false, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`UPDATE images SET broken=1,damage='missing' WHERE id IN (SELECT value FROM json_each(?))`, string(a)); err != nil {
				return err
			}
			_, err := tx.Exec(`UPDATE images SET broken=0,damage='' WHERE id IN (SELECT value FROM json_each(?))`, string(b))
			return err
		})
	}
	return next, len(list), broken, err
}

// Places counts records by state, or by the towns or LGAs of one state.
func (g *Store) Places(ctx context.Context, state, by, q string, page, size int) (map[string]any, error) {
	col, where, a := `state`, `lifecycle!='archived'`, []any{}
	if state != "" {
		col = map[string]string{"": "city", "city": "city", "lga": "lga"}[by]
		if col == "" {
			return nil, problem("choose towns or LGAs")
		}
		where += ` AND state=?`
		a = append(a, map[bool]string{true: "", false: state}[state == "Not known"])
	}
	if size < 1 || size > 100 {
		size = 40
	}
	inner := `SELECT CASE ` + col + ` WHEN '' THEN 'Not known' ELSE ` + col + ` END place,count(*) imported,sum(` + live + `) public,sum(address_ok=1) addressed,
	 sum(phone!='') phones,sum(lat_e6 IS NOT NULL) pins,sum(cover!='') photos,sum(claim_state='approved') owners,sum(tenant_id IS NOT NULL) joined
	 FROM hotels WHERE ` + where + ` GROUP BY ` + col + ` COLLATE NOCASE`
	if q = strings.ToLower(clean(q, 60)); q != "" {
		inner = `SELECT * FROM (` + inner + `) WHERE instr(lower(place),?)>0`
		a = append(a, q)
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM (`+inner+`)`, a...).Scan(&total); err != nil {
		return nil, err
	}
	page = min(max(1, page), max(1, (total+size-1)/size))
	list, err := g.rows(ctx, inner+` ORDER BY imported DESC,place LIMIT ? OFFSET ?`, append(a, size, (page-1)*size)...)
	return map[string]any{"places": list, "total": total, "page": page, "size": size}, err
}

// Towns are the towns of a state, for the choices above a list.
func (g *Store) Towns(ctx context.Context, state string) ([]string, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT DISTINCT city FROM hotels WHERE state=? AND city!='' ORDER BY city COLLATE NOCASE LIMIT 800`, state)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var x string
		if err := rows.Scan(&x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- winning listed hotels as customers ----

// leadStage is how far a listed hotel has come. Each step is read from the
// records, newest first, so nobody can mark a hotel as registered by hand.
const leadStage = `CASE
 WHEN h.tenant_id IS NOT NULL THEN 'registered'
 WHEN h.claim_state='approved' THEN 'approved'
 WHEN EXISTS(SELECT 1 FROM claims WHERE hotel_id=h.id AND status='pending') THEN 'proved'
 WHEN EXISTS(SELECT 1 FROM claims WHERE hotel_id=h.id AND status='code') THEN 'started'
 WHEN l.said='not_interested' THEN 'not_interested'
 WHEN l.said='interested' THEN 'interested'
 WHEN l.said='contacted' OR EXISTS(SELECT 1 FROM invites WHERE hotel_id=h.id AND status='sent') THEN 'contacted'
 WHEN h.phone!='' AND h.lifecycle='published' AND NOT EXISTS(SELECT 1 FROM opt_outs WHERE phone=h.phone) THEN 'ready'
 WHEN h.phone!='' THEN 'checked'
 ELSE 'discovered' END`

// LeadStages in the order a hotel goes through them.
var LeadStages = []string{"discovered", "checked", "ready", "contacted", "interested", "started", "proved", "approved", "registered", "not_interested"}

// LeadAsk is which hotels to follow up.
type LeadAsk struct {
	Stage, State, Q, Who, Due string // Due: "" or late
	Page, Size                int
}

// Leads is a page of listed hotels with how far each has come.
func (g *Store) Leads(ctx context.Context, p LeadAsk, today string) (map[string]any, error) {
	base := ` FROM hotels h LEFT JOIN leads l ON l.hotel_id=h.id WHERE h.lifecycle!='archived'`
	counts := map[string]int64{}
	for _, s := range LeadStages {
		counts[s] = 0
	}
	list, err := g.rows(ctx, `SELECT `+leadStage+` stage,count(*) n`+base+` GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		counts[r["stage"].(string)] = r["n"].(int64)
	}
	var late int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM leads WHERE due!='' AND due<?`, today).Scan(&late); err != nil {
		return nil, err
	}
	where, a := base, []any{}
	and := func(c string, v ...any) { where += " AND " + c; a = append(a, v...) }
	if p.Stage != "" {
		if _, ok := counts[p.Stage]; !ok {
			return nil, problem("unknown step")
		}
		and(leadStage+`=?`, p.Stage)
	}
	if p.State != "" {
		and(`h.state=?`, p.State)
	}
	if p.Who != "" {
		and(`l.who=?`, p.Who)
	}
	if p.Due == "late" {
		and(`l.due!='' AND l.due<?`, today)
	}
	for i, w := range strings.Fields(Key(p.Q)) {
		if i < 6 {
			and(`(instr(h.find_key,?)>0 OR h.source_id=?)`, w, w)
		}
	}
	if p.Size < 1 || p.Size > 100 {
		p.Size = 25
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*)`+where, a...).Scan(&total); err != nil {
		return nil, err
	}
	p.Page = min(max(1, p.Page), max(1, (total+p.Size-1)/p.Size))
	list, err = g.rows(ctx, `SELECT h.id,h.name,h.city,h.state,h.phone,`+leadStage+` stage,coalesce(l.said,'') said,coalesce(l.who,'') who,coalesce(l.due,'') due,
	 coalesce((SELECT note FROM lead_notes WHERE hotel_id=h.id ORDER BY id DESC LIMIT 1),'') note`+where+` ORDER BY coalesce(nullif(l.due,''),'9999'),h.thin,h.id LIMIT ? OFFSET ?`, append(a, p.Size, (p.Page-1)*p.Size)...)
	return map[string]any{"rows": list, "total": total, "page": p.Page, "size": p.Size, "counts": counts, "late": late, "stages": LeadStages}, err
}

// LeadNotes is what was said and done about one hotel, newest first.
func (g *Store) LeadNotes(ctx context.Context, hotel int64) ([]Row, error) {
	return g.rows(ctx, `SELECT id,who,note,created_at FROM lead_notes WHERE hotel_id=? ORDER BY id DESC LIMIT 50`, hotel)
}

// LeadUpdate is what a person writes after a call or visit. It sends nothing.
type LeadUpdate struct{ Said, Who, Due, Note string }

// UpdateLead saves it.
func (g *Store) UpdateLead(ctx context.Context, who string, hotel int64, u LeadUpdate) error {
	u.Note = clean(u.Note, 500)
	switch u.Said {
	case "", "contacted", "interested", "not_interested":
	default:
		return problem("choose contacted, interested or not interested")
	}
	if u.Due != "" {
		if _, err := time.Parse("2006-01-02", u.Due); err != nil {
			return problem("choose a date to follow up")
		}
	}
	if u.Said != "" && len(u.Note) < 5 {
		return problem("write who you spoke to and what they said")
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := one(tx.Exec(`INSERT INTO leads(hotel_id,said,who,due,updated_at) SELECT id,?,?,?,? FROM hotels WHERE id=? AND tenant_id IS NULL AND lifecycle!='archived'
		 ON CONFLICT(hotel_id) DO UPDATE SET said=CASE excluded.said WHEN '' THEN leads.said ELSE excluded.said END,who=excluded.who,due=excluded.due,updated_at=excluded.updated_at`, u.Said, u.Who, u.Due, g.ts(), hotel)); err != nil {
			return problem("this hotel has joined, or is archived")
		}
		if u.Note != "" {
			if _, err := tx.Exec(`INSERT INTO lead_notes(hotel_id,who,note,created_at) VALUES(?,?,?,?)`, hotel, who, u.Note, g.ts()); err != nil {
				return err
			}
		}
		return g.log(tx, who, "follow_up", hotel, strings.Trim(u.Said+" "+u.Due, " "))
	})
}

// ---- imports: stop and go on ----

// StopImport asks a running import to stop at its next safe point, or takes a
// waiting one out of the line.
func (g *Store) StopImport(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE imports SET stop_by=?,status=CASE status WHEN 'queued' THEN 'failed' ELSE status END,note=CASE status WHEN 'queued' THEN ? ELSE note END WHERE id=? AND status IN ('queued','running')`, who, stopped+who, id)
		if err := one(res, err); err != nil {
			return problem("this import is not running")
		}
		return g.log(tx, who, "import_stopped", 0, "import "+strconv.FormatInt(id, 10))
	})
}

const stopped = "Stopped by "

// ResumeImport puts a stopped or failed import back in line. It goes on after
// the last saved group of records; nothing is read twice.
func (g *Store) ResumeImport(ctx context.Context, who string, id int64) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var kind, file string
		var dry bool
		if err := tx.QueryRow(`SELECT kind,file,dry FROM imports WHERE id=? AND status='failed' AND note NOT LIKE '`+undone+`%'`, id).Scan(&kind, &file, &dry); err != nil {
			return problem("only an import that stopped can go on")
		}
		if err := alreadyWaiting(tx, kind, file, dry); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE imports SET status='queued',note='',stop_by='',finished_at='' WHERE id=?`, id); err != nil {
			return err
		}
		return g.log(tx, who, "import_resumed", 0, "import "+strconv.FormatInt(id, 10))
	})
}

func alreadyWaiting(tx *sql.Tx, kind, file string, dry bool) error {
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM imports WHERE kind=? AND file=? AND dry=? AND status IN ('queued','running')`, kind, file, dry).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return problem("this file is already being imported, or waiting its turn")
	}
	return nil
}

// AllProblems calls fn for each record an import couldn't use fully.
func (g *Store) AllProblems(ctx context.Context, id int64, fn func(source, problem string) error) error {
	rows, err := g.DB.QueryContext(ctx, `SELECT source_id,problem FROM import_problems WHERE import_id=? ORDER BY id`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			return err
		}
		if err := fn(a, b); err != nil {
			return err
		}
	}
	return rows.Err()
}

// ---- the review lists, in numbered pages ----

type numbered struct {
	cols, from, where, order string
}

var lists = map[string]numbered{
	"reports": {`r.id,r.hotel_id,r.why,r.note,r.status,r.answer,r.decided_by,r.decided_at,r.created_at,h.name hotel,h.city,h.state,h.lifecycle,(SELECT count(*) FROM reports x WHERE x.hotel_id=r.hotel_id AND x.status='open') open`,
		`reports r JOIN hotels h ON h.id=r.hotel_id`, `r.status='open'`, `r.id`},
	"answered": {`r.id,r.hotel_id,r.why,r.note,r.status,r.answer,r.decided_by,r.decided_at,r.created_at,h.name hotel,h.city,h.state,h.lifecycle,0 open`,
		`reports r JOIN hotels h ON h.id=r.hotel_id`, `r.status!='open'`, `r.id DESC`},
	"doubles": {`d.id,d.reason,a.id a,a.name a_name,a.city a_city,a.address a_address,a.state state,b.id b,b.name b_name,b.city b_city,b.address b_address`,
		`duplicates d JOIN hotels a ON a.id=d.a JOIN hotels b ON b.id=d.b`, `d.status='open' AND (?1='' OR a.state=?1)`, `d.id`},
	"history": {`a.id,a.who,a.action,a.hotel_id,coalesce(h.name,'') hotel,a.details,a.created_at`,
		`audit a LEFT JOIN hotels h ON h.id=a.hotel_id`, `1`, `a.id DESC`},
	"imports": {strings.TrimSuffix(strings.TrimPrefix(importCols, "SELECT "), " FROM imports"), `imports`, `1`, `id DESC`},
	"claims": {`c.id,c.hotel_id,h.name hotel,h.city,h.state,h.address,c.phone,c.name,c.role,c.status,c.verified_at,c.reason,c.evidence_note,c.callback_note,c.decided_by,c.decided_at,c.created_at,coalesce(h.tenant_id,0) tenant_id,
	 (SELECT count(*) FROM claims x WHERE x.hotel_id=c.hotel_id AND x.id!=c.id AND x.status='pending') others`, `claims c JOIN hotels h ON h.id=c.hotel_id`, `c.status=?1`, `c.id DESC`},
	"invites": {`i.id,i.hotel_id,h.name hotel,h.state,i.phone,i.text,i.basis,i.status,i.error,i.created_by,i.sent_by,i.sent_at,i.created_at`,
		`invites i JOIN hotels h ON h.id=i.hotel_id`, `1`, `i.id DESC`},
	"problems": {`id,source_id,problem`, `import_problems`, `import_id=?1`, `id`},
}

// ReviewList is one numbered page of a review list. arg is the state for doubles,
// the status for claims and the import for problems.
func (g *Store) ReviewList(ctx context.Context, what, arg string, page, size int) (map[string]any, error) {
	l, ok := lists[what]
	if !ok {
		return nil, problem("unknown list")
	}
	if size < 1 || size > 100 {
		size = 20
	}
	a := []any{}
	if strings.Contains(l.where, "?1") {
		a = append(a, arg)
	}
	var total int
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM `+l.from+` WHERE `+l.where, a...).Scan(&total); err != nil {
		return nil, err
	}
	page = min(max(1, page), max(1, (total+size-1)/size))
	rows, err := g.rows(ctx, `SELECT `+l.cols+` FROM `+l.from+` WHERE `+l.where+` ORDER BY `+l.order+` LIMIT `+strconv.Itoa(size)+` OFFSET `+strconv.Itoa((page-1)*size), a...)
	if what == "claims" {
		for _, r := range rows {
			if err == nil {
				r["files"], err = g.rows(ctx, `SELECT id,name,bytes,created_at FROM evidence WHERE claim_id=?`, r["id"])
			}
		}
	}
	return map[string]any{"rows": rows, "total": total, "page": page, "size": size}, err
}

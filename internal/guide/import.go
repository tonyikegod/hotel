package guide

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"hms/internal/store"
)

// Imports read finished export files from the inbox folder. The collecting
// programs write there; we never open a database one of them is still using.
//
// Files: .json (a list, or an object holding one list), .jsonl/.ndjson (one
// record a line) or .db/.sqlite (one table). Every record must carry the
// source's hotel ID. Field names are matched by the lists below.

const (
	batchSize  = 250
	maxRecord  = 1 << 20
	maxProblem = 2000 // kept per import; the totals still count all
)

var names = map[string][]string{
	"id":        {"source_hotel_id", "hotel_id", "hotelId", "source_id", "id"},
	"source":    {"source", "source_name", "namespace"},
	"url":       {"source_url", "url", "hotel_url", "link"},
	"reuse":     {"reuse_status", "reuse", "license", "licence", "source_license"},
	"name":      {"name", "hotel_name", "title"},
	"state":     {"state", "state_name", "region", "state_slug"},
	"city":      {"city", "city_name", "town"},
	"lga":       {"lga", "local_government", "local_government_area"},
	"address":   {"address", "physical_address", "full_address", "street_address", "location"},
	"type":      {"property_type", "type", "category"},
	"amenities": {"amenities", "facilities", "features"},
	"lat":       {"latitude", "lat"},
	"lng":       {"longitude", "lng", "lon", "long"},
	"pinsource": {"coordinate_source", "coordinates_source", "geo_source"},
	"rooms":     {"rooms", "room_types", "room_categories"},
	"seen":      {"scraped_at", "observed_at", "collected_at", "updated_at", "observed_utc"},
	"phone":     {"phone", "phones", "phone_number", "phone_numbers", "telephone", "direct_phone", "candidate_phones"},
	"email":     {"email", "emails", "email_address", "direct_email", "candidate_emails"},
	"whatsapp":  {"whatsapp", "candidate_whatsapp"},
	"roomcount": {"reported_room_count", "room_count", "number_of_rooms", "total_rooms"},
	"rate":      {"rate", "price", "price_naira", "rate_naira", "amount"},
	"file":      {"file", "path", "local_path", "filename", "file_path", "image_path"},
	"sha256":    {"sha256", "checksum", "hash"},
	"room":      {"room", "room_name", "room_type"},
	"images":    {"images", "photos"},
	"contacts":  {"contacts", "contact_candidates", "candidates"},
	"kind":      {"kind", "contact_type"},
	"value":     {"value", "contact", "contact_value", "normalized", "e164", "number"},
}

// propertyTypes are the kinds we show. Sources sometimes put something else
// there, such as "Free wi-fi".
var propertyTypes = []string{"hotel", "apartment", "house", "resort", "motel", "lodge", "villa", "hostel", "inn", "cottage", "aparthotel", "suites"}

func propertyType(s string) string {
	for _, t := range propertyTypes {
		if w := strings.ToLower(s); w == t || strings.HasSuffix(w, " "+t) {
			return s
		}
	}
	return ""
}

type record map[string]any

func (r record) any(field string) any {
	for _, n := range names[field] {
		if v, ok := r[n]; ok && v != nil && v != "" {
			return v
		}
	}
	return nil
}

func text(v any) string {
	switch x := v.(type) {
	case string:
		return strings.Join(strings.Fields(x), " ")
	case json.Number:
		return x.String()
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func (r record) str(field string, max int) string {
	s := text(r.any(field))
	if len(s) > max {
		s = strings.ToValidUTF8(s[:max], "")
	}
	return s
}

// list reads a list, a JSON list kept as text (as SQLite does), or one value.
func (r record) list(field string) []any {
	v := r.any(field)
	if s, ok := v.(string); ok {
		if t := strings.TrimSpace(s); strings.HasPrefix(t, "[") {
			d := json.NewDecoder(strings.NewReader(t))
			d.UseNumber()
			var out []any
			if d.Decode(&out) == nil {
				return out
			}
		}
	}
	switch x := v.(type) {
	case nil:
		return nil
	case []any:
		return x
	}
	return []any{v}
}

func (r record) number(field string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.ReplaceAll(text(r.any(field)), ",", ""), 64)
	return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

func safeURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(s) > 500 {
		return ""
	}
	return s
}

// InboxFile checks a name given by a person: a plain file in the inbox.
func (g *Store) InboxFile(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\?`) {
		return "", problem("give the name of a file in the inbox folder, without a path")
	}
	p := filepath.Join(g.Dir, "inbox", name)
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return "", problem("there is no file %q in the inbox folder", name)
	}
	return p, nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), err
}

// each hands over the file's records in order, one at a time.
func each(ctx context.Context, path, table string, fn func(record) error) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		d := json.NewDecoder(bufio.NewReaderSize(f, 1<<16))
		d.UseNumber()
		t, err := d.Token()
		if err != nil {
			return problem("the file isn't JSON: %v", err)
		}
		if t == json.Delim('{') { // an object around the list: take its first list of records
			for t != json.Delim('[') {
				if t, err = d.Token(); err != nil {
					return problem("no list of records in the file")
				}
				if _, isKey := t.(string); isKey {
					if t, err = d.Token(); err != nil {
						return problem("no list of records in the file")
					}
					if t == json.Delim('{') {
						for depth := 1; depth > 0; {
							if t, err = d.Token(); err != nil {
								return problem("no list of records in the file")
							}
							if x, ok := t.(json.Delim); ok {
								if x == '{' || x == '[' {
									depth++
								} else {
									depth--
								}
							}
						}
					}
				}
			}
		} else if t != json.Delim('[') {
			return problem("the file must hold a list of records")
		}
		for d.More() {
			var r record
			if err := d.Decode(&r); err != nil {
				return problem("the file is damaged: %v", err)
			}
			if err := fn(r); err != nil {
				return err
			}
		}
		if _, err := d.Token(); err != nil {
			return problem("the file is cut short")
		}
		return nil
	case ".jsonl", ".ndjson":
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<16), maxRecord)
		for line := 1; sc.Scan(); line++ {
			if strings.TrimSpace(sc.Text()) == "" {
				continue
			}
			d := json.NewDecoder(strings.NewReader(sc.Text()))
			d.UseNumber()
			var r record
			if err := d.Decode(&r); err != nil {
				return problem("line %d is damaged: %v", line, err)
			}
			if err := fn(r); err != nil {
				return err
			}
		}
		return sc.Err()
	case ".db", ".sqlite", ".sqlite3":
		db, err := openExport(path)
		if err != nil {
			return err
		}
		defer db.Close()
		if table == "" {
			if table, err = pickTable(ctx, db); err != nil {
				return err
			}
		}
		rows, err := db.QueryContext(ctx, `SELECT * FROM `+quoteName(table)+` ORDER BY rowid`)
		if err != nil {
			return problem("table %s can't be read: %v", table, err)
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		for rows.Next() {
			vals, at := make([]any, len(cols)), make([]any, len(cols))
			for i := range vals {
				at[i] = &vals[i]
			}
			if err := rows.Scan(at...); err != nil {
				return err
			}
			r := record{}
			for i, c := range cols {
				if b, ok := vals[i].([]byte); ok {
					vals[i] = string(b)
				}
				r[c] = vals[i]
			}
			unpack(r)
			if err := fn(r); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	return problem("use a .json, .jsonl or .sqlite file")
}

// unpack lifts the fields out of a "data" column that holds a whole record as
// JSON, as our collecting programs store it. The record's own fields win.
func unpack(r record) {
	s, ok := r["data"].(string)
	if !ok || !strings.HasPrefix(strings.TrimSpace(s), "{") {
		return
	}
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var in record
	if d.Decode(&in) != nil {
		return
	}
	delete(r, "data")
	for k, v := range in {
		r[k] = v
	}
}

// steady is a record without the fields that change on every visit to the
// source, so a hotel looked at twice isn't taken for a hotel that changed.
func steady(r record) record {
	out := record{}
	for k, v := range r {
		out[k] = v
	}
	for _, k := range append([]string{"listing_page"}, names["seen"]...) {
		delete(out, k)
	}
	return out
}

func quoteName(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func openExport(path string) (*sql.DB, error) {
	// SQLite makes an empty file when there is none, and calls it healthy.
	if st, err := os.Stat(path); err != nil {
		return nil, problem("there is no file at %s", path)
	} else if st.Size() == 0 {
		return nil, problem("the file %s is empty. Copy it here again", filepath.Base(path))
	}
	// A copy that a program still has open comes with a -wal file beside it.
	if st, err := os.Stat(path + "-wal"); err == nil && st.Size() > 0 {
		return nil, problem("this database is still in use. Export a finished copy first (sqlite3 file.db \".backup copy.db\")")
	}
	db, err := sql.Open("sqlite", path+"?_pragma=query_only(1)&_pragma=busy_timeout(2000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var ok string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&ok); err != nil || ok != "ok" {
		db.Close()
		return nil, problem("this isn't a healthy SQLite file")
	}
	return db, nil
}

func tables(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.name, p.name FROM sqlite_master m, pragma_table_info(m.name) p WHERE m.type='table' AND m.name NOT LIKE 'sqlite_%' ORDER BY m.name, p.cid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		out[t] = append(out[t], c)
	}
	return out, rows.Err()
}

// pickTable finds the one table with a hotel ID, or asks.
func pickTable(ctx context.Context, db *sql.DB) (string, error) {
	all, err := tables(ctx, db)
	if err != nil {
		return "", err
	}
	var fit []string
	for t, cols := range all {
		for _, c := range cols {
			if c == "hotel_id" || c == "source_hotel_id" || c == "source_id" || c == "data" { // data: see unpack
				fit = append(fit, t)
				break
			}
		}
	}
	sort.Strings(fit)
	if len(fit) != 1 {
		return "", problem("say which table to read with -table (found: %s)", strings.Join(fit, ", "))
	}
	return fit[0], nil
}

// Inspect describes a file without its contents: tables, field names, how
// often each is filled, and what we would read each one as. No hotel, phone
// or address is printed, so the answer is safe to share.
func (g *Store) Inspect(ctx context.Context, w io.Writer, path, table string) error {
	read := map[string]string{}
	for f, list := range names {
		for _, n := range list {
			read[n] = strings.TrimSpace(read[n] + " " + f)
		}
	}
	if ext := strings.ToLower(filepath.Ext(path)); table == "" && ext != ".json" && ext != ".jsonl" && ext != ".ndjson" {
		db, err := openExport(path)
		if err != nil {
			return err
		}
		all, err := tables(ctx, db)
		if err != nil {
			db.Close()
			return err
		}
		keys := make([]string, 0, len(all))
		for t := range all {
			keys = append(keys, t)
		}
		sort.Strings(keys)
		for _, t := range keys {
			var n int
			db.QueryRowContext(ctx, `SELECT count(*) FROM `+quoteName(t)).Scan(&n)
			fmt.Fprintf(w, "table %s: %d rows\n   %s\n", t, n, strings.Join(all[t], ", "))
		}
		db.Close()
		return nil
	}
	total, filled, kinds := 0, map[string]int{}, map[string]string{}
	err := each(ctx, path, table, func(r record) error {
		total++
		for k, v := range r {
			if text(v) != "" || fmt.Sprintf("%T", v) == "[]interface {}" || fmt.Sprintf("%T", v) == "map[string]interface {}" {
				filled[k]++
				kinds[k] = strings.NewReplacer("[]interface {}", "list", "map[string]interface {}", "object", "json.Number", "number", "int64", "number", "float64", "number", "string", "text").Replace(fmt.Sprintf("%T", v))
			}
		}
		return nil
	})
	keys := make([]string, 0, len(filled))
	for k := range filled {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintf(w, "%d records\n", total)
	for _, k := range keys {
		use := read[k]
		if use == "" {
			use = "kept in the raw copy only"
		}
		fmt.Fprintf(w, "   %-28s %-7s filled in %6d   read as: %s\n", k, kinds[k], filled[k], use)
	}
	return err
}

// Queue asks the worker to import a file.
func (g *Store) Queue(ctx context.Context, kind, file string, dry bool, who string) (int64, error) {
	if kind != "hotels" && kind != "contacts" && kind != "images" {
		return 0, problem("import hotels, contacts or images")
	}
	if _, err := g.InboxFile(file); err != nil {
		return 0, err
	}
	var id int64
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := alreadyWaiting(tx, kind, file, dry); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO imports(kind,file,dry,status,asked_by,created_at) VALUES(?,?,?,'queued',?,?)`, kind, file, dry, who, g.ts())
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
		return g.log(tx, who, "import_queued", 0, kind+" "+file+map[bool]string{true: " (trial run)"}[dry])
	})
	return id, err
}

// WorkOne runs the oldest waiting import, or one that was interrupted. It
// reports false when there is nothing to do.
func (g *Store) WorkOne(ctx context.Context, table string) (bool, error) {
	var id int64
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		// A run that has not been heard of for five minutes was cut off
		// (power, restart): it goes on from its last finished batch.
		if _, err := tx.Exec(`UPDATE imports SET status='queued' WHERE status='running' AND beat_at<?`, g.Now().Add(-5*time.Minute).UTC().Format(time.RFC3339)); err != nil {
			return err
		}
		err := tx.QueryRow(`SELECT id FROM imports WHERE status='queued' AND NOT EXISTS(SELECT 1 FROM imports WHERE status='running') ORDER BY id LIMIT 1`).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			id = 0
			return nil
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE imports SET status='running',beat_at=?,started_at=CASE started_at WHEN '' THEN ? ELSE started_at END WHERE id=?`, g.ts(), g.ts(), id)
		return err
	})
	if err != nil || id == 0 {
		return false, err
	}
	err = g.run(ctx, id, table)
	if errors.Is(err, errStopped) {
		_, err = g.DB.Exec(`UPDATE imports SET status='failed',note=?||stop_by,finished_at=? WHERE id=?`, stopped, g.ts(), id)
		return true, err
	}
	if ctx.Err() != nil { // asked to stop: go on next time
		g.DB.Exec(`UPDATE imports SET status='queued' WHERE id=?`, id)
		return true, ctx.Err()
	}
	if err != nil {
		g.DB.Exec(`UPDATE imports SET status='failed',note=?,finished_at=? WHERE id=?`, err.Error(), g.ts(), id)
	}
	return true, err
}

// tryOut does a whole import on a throwaway copy of the database, so a trial
// changes nothing and holds nobody up, then keeps its totals and problems.
func (g *Store) tryOut(ctx context.Context, id int64, table string) error {
	dir, err := os.MkdirTemp(g.Dir, "trial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "guide.db")
	if _, err := g.DB.ExecContext(ctx, `VACUUM INTO ?`, file); err != nil {
		return err
	}
	db, err := store.Open(file)
	if err != nil {
		return err
	}
	defer db.Close()
	alive, stop := context.WithCancel(ctx)
	defer stop()
	go func() { // still here: see WorkOne
		for t := time.NewTicker(time.Minute); ; {
			select {
			case <-alive.Done():
				t.Stop()
				return
			case <-t.C:
				g.DB.Exec(`UPDATE imports SET beat_at=? WHERE id=?`, g.ts(), id)
			}
		}
	}()
	copyOf := &Store{DB: db, Dir: g.Dir, Now: g.Now, trial: true, tell: func(at, total int) error { // its place shows in the console; what it would do, only at the end
		g.DB.Exec(`UPDATE imports SET tried=?,total=?,beat_at=? WHERE id=?`, at, total, g.ts(), id)
		return g.asked(id)
	}}
	if err := copyOf.run(ctx, id, table); err != nil {
		return err
	}
	var n [5]int
	var note string
	if err := db.QueryRow(`SELECT added,changed,same,skipped,position,note FROM imports WHERE id=?`, id).Scan(&n[0], &n[1], &n[2], &n[3], &n[4], &note); err != nil {
		return err
	}
	rows, err := db.Query(`SELECT source_id,problem FROM import_problems WHERE import_id=? ORDER BY id`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		for rows.Next() {
			var a, b string
			if err := rows.Scan(&a, &b); err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO import_problems(import_id,source_id,problem) VALUES(?,?,?)`, id, a, b); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE imports SET status='done',added=?,changed=?,same=?,skipped=?,position=?,finished_at=?,note=? WHERE id=?`, n[0], n[1], n[2], n[3], n[4], g.ts(), "Trial run, nothing was saved. "+note, id)
		return err
	})
}

// errStopped: a person asked for it. Everything up to here is saved.
var errStopped = errors.New("stopped")

// asked says errStopped once somebody asked this import to stop.
func (g *Store) asked(id int64) error {
	var by string
	if err := g.DB.QueryRow(`SELECT stop_by FROM imports WHERE id=?`, id).Scan(&by); err == nil && by != "" {
		return errStopped
	}
	return nil
}

type job struct {
	g       *Store
	id      int64
	kind    string
	dry     bool
	dir     string // of the file, for images
	tx      *sql.Tx
	root    *os.Root
	n       [4]int // added, changed, same, skipped
	noted   int
	inBatch int
	pos     int
}

const (
	added = iota
	changed
	same
	skipped
)

func (j *job) note(source, what string) {
	if j.noted < maxProblem {
		j.tx.Exec(`INSERT INTO import_problems(import_id,source_id,problem) VALUES(?,?,?)`, j.id, source, what)
	}
	j.noted++
}

func (g *Store) run(ctx context.Context, id int64, table string) error {
	j := &job{g: g, id: id}
	var file, hash string
	var skip int
	if err := g.DB.QueryRowContext(ctx, `SELECT kind,file,dry,sha256,position,added,changed,same,skipped FROM imports WHERE id=?`, id).Scan(&j.kind, &file, &j.dry, &hash, &skip, &j.n[0], &j.n[1], &j.n[2], &j.n[3]); err != nil {
		return err
	}
	if j.dry && !g.trial {
		return g.tryOut(ctx, id, table)
	}
	path, err := g.InboxFile(file)
	if err != nil {
		return err
	}
	now, err := fileHash(path)
	if err != nil {
		return err
	}
	if hash != "" && hash != now {
		return problem("the file changed while it was being imported. Start again with the new file")
	}
	if _, err := g.DB.Exec(`UPDATE imports SET sha256=? WHERE id=?`, now, id); err != nil {
		return err
	}
	if j.kind == "images" {
		// os.Root refuses ".." and links that lead outside the folder.
		if j.root, err = os.OpenRoot(filepath.Join(g.Dir, "inbox")); err != nil {
			return err
		}
		defer j.root.Close()
	}
	g.DB.QueryRow(`SELECT count(*) FROM import_problems WHERE import_id=?`, id).Scan(&j.noted)
	begin := func() (err error) { j.tx, err = g.DB.BeginTx(ctx, nil); return err }
	finish := func() error {
		_, err := j.tx.Exec(`UPDATE imports SET position=?,added=?,changed=?,same=?,skipped=?,beat_at=? WHERE id=?`, j.pos, j.n[0], j.n[1], j.n[2], j.n[3], g.ts(), id)
		if err == nil && j.kind == "hotels" {
			_, err = j.tx.Exec(`UPDATE meta SET v=v+1 WHERE k='rev'`)
		}
		if err == nil {
			err = j.tx.Commit()
		}
		return err
	}
	// Counted first, so the console can say how far it is.
	all := 0
	if err := each(ctx, path, table, func(record) error { all++; return ctx.Err() }); err != nil {
		return err
	}
	if _, err := g.DB.Exec(`UPDATE imports SET total=?,run_at=?,run_from=?,beat_at=? WHERE id=?`, all, g.ts(), skip, g.ts(), id); err != nil {
		return err
	}
	if err := begin(); err != nil {
		return err
	}
	defer func() { j.tx.Rollback() }()
	total := 0
	err = each(ctx, path, table, func(r record) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if total++; total <= skip {
			return nil
		}
		j.pos = total
		what, err := j.one(r)
		if err != nil {
			return err
		}
		j.n[what]++
		if j.inBatch++; j.inBatch < batchSize && (j.kind != "images" || j.inBatch < 25) {
			return nil
		}
		j.inBatch = 0
		if err := finish(); err != nil {
			return err
		}
		if g.tell != nil {
			if err := g.tell(j.pos, all); err != nil {
				return err
			}
		} else if err := g.asked(id); err != nil {
			return err
		}
		return begin()
	})
	if err != nil {
		return err
	}
	if total == 0 {
		return problem("the file has no records")
	}
	if j.n[skipped] == total {
		return problem("none of the %d records could be read. Check the field names with: hms directory -inspect", total)
	}
	if j.kind == "hotels" {
		if err := g.findDuplicates(j.tx); err != nil {
			return err
		}
	}
	if err := finish(); err != nil {
		return err
	}
	_, err = g.DB.Exec(`UPDATE imports SET status='done',finished_at=?,note=? WHERE id=?`, g.ts(), fmt.Sprintf("%d records, %d to check", total, j.noted), id)
	return err
}

func (j *job) one(r record) (int, error) {
	sid := r.str("id", 100)
	if sid == "" {
		j.note("", "no hotel ID")
		return skipped, nil
	}
	source := strings.ToLower(r.str("source", 60))
	if j.kind != "hotels" || source == "" {
		source = "hotels.ng" // contacts and photos name their own sources; the ID is always this one's
	}
	if p, rest, ok := strings.Cut(sid, ":"); ok { // "hotels.ng:123"
		source, sid = strings.ToLower(p), rest
	}
	if j.kind == "hotels" {
		return j.hotel(r, source, sid)
	}
	var hotel int64
	err := j.tx.QueryRow(`SELECT id FROM hotels WHERE source=? AND source_id=?`, source, sid).Scan(&hotel)
	if errors.Is(err, sql.ErrNoRows) {
		j.note(sid, "no hotel with this ID has been imported")
		return skipped, nil
	}
	if err != nil {
		return 0, err
	}
	list := r.list(j.kind)
	if list == nil {
		list = []any{map[string]any(r)}
	}
	best := same
	for _, x := range list {
		var sub record
		switch v := x.(type) {
		case map[string]any:
			sub = v
		case string:
			sub = record{"value": v, "file": v}
		default:
			continue
		}
		n := same
		if j.kind == "images" {
			n, err = j.image(hotel, sid, sub)
		} else {
			n, err = j.contact(hotel, sid, sub)
		}
		if err != nil {
			return 0, err
		}
		if n == added || n == skipped && len(list) == 1 {
			best = n
		}
	}
	return best, nil
}

func (j *job) hotel(r record, source, sid string) (int, error) {
	name := r.str("name", 160)
	key := Key(name)
	if key == "" {
		j.note(sid, "no hotel name")
		return skipped, nil
	}
	raw, _ := json.Marshal(r)
	if len(raw) > maxRecord {
		j.note(sid, "the record is too large")
		return skipped, nil
	}
	plain, _ := json.Marshal(steady(r))
	sum := sha256.Sum256(plain)
	hash := hex.EncodeToString(sum[:])
	was := r.str("state", 80)
	state, city, address := State(was), r.str("city", 80), r.str("address", 300)
	if state == "" {
		j.note(sid, fmt.Sprintf("unknown state %q", was))
	}
	amen := []string{}
	for _, a := range r.list("amenities") {
		if m, ok := a.(map[string]any); ok {
			a = m["name"]
		}
		if s := text(a); s != "" && len(s) <= 80 && len(amen) < 60 {
			amen = append(amen, s)
		}
	}
	amenities, _ := json.Marshal(amen)
	reuse := r.str("reuse", 60)
	if reuse == "" {
		reuse = "unknown"
	}
	rooms := 0
	if f, ok := r.number("roomcount"); ok && f >= 1 && f <= 2000 {
		rooms = int(f)
	}
	g, now := j.g, j.g.ts()
	var id int64
	var old string
	var joined bool
	err := j.tx.QueryRow(`SELECT id,source_hash,tenant_id IS NOT NULL OR claim_state IN ('approved','suspended') FROM hotels WHERE source=? AND source_id=?`, source, sid).Scan(&id, &old, &joined)
	result := changed
	switch {
	case errors.Is(err, sql.ErrNoRows):
		result = added
		res, err := j.tx.Exec(`INSERT INTO hotels(source,source_id,source_url,source_state,reuse,name,name_key,name_ok,state,city,lga,address,address_ok,property_type,amenities,reported_rooms,source_hash,import_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			source, sid, safeURL(r.str("url", 500)), was, reuse, name, key, !oddName(name), state, city, r.str("lga", 80), address, StreetAddress(address, city, state), propertyType(r.str("type", 60)), string(amenities), rooms, hash, j.id, now, now)
		if err != nil {
			return 0, err
		}
		id, _ = res.LastInsertId()
	case err != nil:
		return 0, err
	case old == hash:
		return same, nil
	case joined: // the owner's record now
		j.note(sid, "the source changed, but this hotel has an approved owner. Their version was kept")
		if _, err := j.tx.Exec(`UPDATE hotels SET source_hash=? WHERE id=?`, hash, id); err != nil {
			return 0, err
		}
	default:
		// A source that has lost something hasn't shown it was wrong: a page
		// read only half way must not empty a listing guests can see.
		var had struct {
			name, state, city, lga, address, kind, amenities, fixed string
			rooms                                                   int
		}
		if err := j.tx.QueryRow(`SELECT name,state,city,lga,address,property_type,amenities,reported_rooms,fixed FROM hotels WHERE id=?`, id).Scan(&had.name, &had.state, &had.city, &had.lga, &had.address, &had.kind, &had.amenities, &had.rooms, &had.fixed); err != nil {
			return 0, err
		}
		if oddName(name) {
			name = had.name
		}
		if state == "" {
			state = had.state
		}
		if city == "" {
			city = had.city
		}
		if address == "" || StreetAddress(had.address, city, state) && !StreetAddress(address, city, state) {
			address = had.address
		}
		if len(amen) == 0 {
			amenities = []byte(had.amenities)
		}
		if rooms == 0 {
			rooms = had.rooms
		}
		lga := r.str("lga", 80)
		if lga == "" {
			lga = had.lga
		}
		kind := propertyType(r.str("type", 60))
		if kind == "" {
			kind = had.kind
		}
		// What a person set here stays, fact by fact.
		var kept []string
		for _, f := range []struct {
			name string
			now  *string
			was  string
		}{{"name", &name, had.name}, {"state", &state, had.state}, {"city", &city, had.city}, {"lga", &lga, had.lga}, {"address", &address, had.address}, {"type", &kind, had.kind}} {
			if strings.Contains(had.fixed, ","+f.name+",") && *f.now != f.was {
				*f.now = f.was
				kept = append(kept, f.name)
			}
		}
		if len(kept) > 0 {
			j.note(sid, "the source changed a fact that was checked here. Ours was kept: "+strings.Join(kept, ", "))
		}
		key = Key(name)
		if _, err := j.tx.Exec(`UPDATE hotels SET source_url=?,source_state=?,reuse=?,name=?,name_key=?,name_ok=?,state=?,city=?,lga=?,address=?,address_ok=?,property_type=?,amenities=?,reported_rooms=?,source_hash=?,import_id=?,updated_at=?,lifecycle=CASE WHEN source_hash='' THEN 'draft' ELSE lifecycle END WHERE id=?`,
			safeURL(r.str("url", 500)), was, reuse, name, key, !oddName(name), state, city, lga, address, StreetAddress(address, city, state), kind, string(amenities), rooms, hash, j.id, now, id); err != nil {
			return 0, err
		}
	}
	if _, err := j.tx.Exec(`INSERT OR IGNORE INTO raw_records(hotel_id,import_id,hash,body,created_at) VALUES(?,?,?,?,?)`, id, j.id, hash, string(raw), now); err != nil {
		return 0, err
	}
	seen := r.str("seen", 40)
	for i, x := range r.list("rooms") {
		room, ok := x.(map[string]any)
		if !ok || i >= 40 {
			continue
		}
		m := record(room)
		title := m.str("name", 120)
		if title == "" {
			title = m.str("room", 120)
		}
		if title == "" {
			continue
		}
		var rate any
		if f, ok := m.number("rate"); ok && f > 0 && f < 1e8 {
			rate = int64(math.Round(f * 100))
		}
		if _, err := j.tx.Exec(`INSERT INTO observed_rooms(hotel_id,name,rate_kobo,seen_at,import_id) VALUES(?,?,?,?,?) ON CONFLICT(hotel_id,name) DO UPDATE SET rate_kobo=excluded.rate_kobo,seen_at=excluded.seen_at,import_id=excluded.import_id`, id, title, rate, seen, j.id); err != nil {
			return 0, err
		}
	}
	if _, err := j.tx.Exec(`UPDATE hotels SET room_names=coalesce((SELECT group_concat(name,' · ') FROM (SELECT name FROM observed_rooms WHERE hotel_id=?1 ORDER BY id LIMIT 4)),'') WHERE id=?1`, id); err != nil {
		return 0, err
	}
	if lat, ok := r.number("lat"); ok {
		if lng, ok := r.number("lng"); ok && math.Abs(lat) <= 90 && math.Abs(lng) <= 180 {
			from := r.str("pinsource", 80)
			if from == "" {
				from = source
			}
			if err := g.addPin(j.tx, id, state, lat, lng, from, "", "unknown"); err != nil {
				return 0, err
			}
		}
	}
	for _, kind := range []string{"phone", "email"} {
		for _, v := range r.list(kind) {
			if _, err := j.addContact(id, sid, kind, text(v), source, r.str("url", 500)); err != nil {
				return 0, err
			}
		}
	}
	return result, nil
}

func (g *Store) addPin(tx *sql.Tx, hotel int64, state string, lat, lng float64, source, evidence, precision string) error {
	_, err := tx.Exec(`INSERT OR IGNORE INTO pins(hotel_id,lat_e6,lng_e6,source,evidence,precision,warning,created_at) VALUES(?,?,?,?,?,?,?,?)`,
		hotel, int64(math.Round(lat*1e6)), int64(math.Round(lng*1e6)), source, evidence, precision, CheckPin(state, lat, lng), g.ts())
	return err
}

func (j *job) contact(hotel int64, sid string, r record) (int, error) {
	from := r.str("source", 80)
	if from == "" {
		from = "contact file"
	}
	link, best := r.str("url", 500), skipped
	try := func(kind, v string) error {
		n, err := j.addContact(hotel, sid, kind, v, from, link)
		if n < best {
			best = n
		}
		return err
	}
	if v := r.str("value", 200); v != "" {
		kind := "phone"
		if strings.Contains(v, "@") {
			kind = "email"
		}
		err := try(kind, v)
		return best, err
	}
	// A contact file may know where the hotel is too, as OpenStreetMap does.
	if lat, ok := r.number("lat"); ok {
		if lng, ok := r.number("lng"); ok && math.Abs(lat) <= 90 && math.Abs(lng) <= 180 {
			var state string
			if err := j.tx.QueryRow(`SELECT state FROM hotels WHERE id=?`, hotel).Scan(&state); err != nil {
				return 0, err
			}
			if err := j.g.addPin(j.tx, hotel, state, lat, lng, from, safeURL(link), "unknown"); err != nil {
				return 0, err
			}
			var n int
			if err := j.tx.QueryRow(`SELECT changes()`).Scan(&n); err != nil {
				return 0, err
			}
			best = same
			if n > 0 {
				best = added
			}
		}
	}
	// WhatsApp numbers are phone numbers; the source says where one came from.
	for _, list := range []string{"phone", "email", "whatsapp"} {
		kind := list
		if list == "whatsapp" {
			kind, from = "phone", from+", WhatsApp"
		}
		for _, v := range r.list(list) {
			was, at := from, link
			if m, ok := v.(map[string]any); ok { // {"value": ..., "source": ..., "source_url": ...}
				c := record(m)
				if v = c.any("value"); v == nil {
					v = c.any(list)
				}
				if s := c.str("source", 80); s != "" {
					from = s
				}
				if s := c.str("url", 500); s != "" {
					link = s
				}
				if text(v) == "" {
					j.note(sid, "a "+kind+" whose fields we don't know")
				}
			}
			err := try(kind, text(v))
			from, link = was, at
			if err != nil {
				return 0, err
			}
		}
	}
	return best, nil
}

func (j *job) addContact(hotel int64, sid, kind, raw, source, link string) (int, error) {
	if raw == "" {
		return same, nil
	}
	v := Phone(raw)
	if kind == "email" {
		v = strings.ToLower(raw)
		if at := strings.IndexByte(v, '@'); at < 1 || !strings.Contains(v[at:], ".") || strings.ContainsAny(v, " <>\"'") || len(v) > 120 {
			v = ""
		}
	}
	if v == "" {
		j.note(sid, "a "+kind+" that can't be read")
		return skipped, nil
	}
	res, err := j.tx.Exec(`INSERT OR IGNORE INTO contacts(hotel_id,kind,raw,value,source,source_url,import_id,created_at) VALUES(?,?,?,?,?,?,?,?)`, hotel, kind, raw, v, source, safeURL(link), j.id, j.g.ts())
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if back, err := j.again("contacts", "candidate", "hotel_id=? AND kind=? AND value=?", hotel, kind, v); back || err != nil {
			return added, err
		}
		return same, nil
	}
	return added, nil
}

// findDuplicates lists pairs that may be one hotel, for a person to decide:
// the same plain name in the same state, or the same phone with a like name.
func (g *Store) findDuplicates(tx *sql.Tx) error {
	rows, err := tx.Query(`SELECT id,name,state,city FROM hotels WHERE lifecycle!='archived' ORDER BY id`)
	if err != nil {
		return err
	}
	type h struct {
		id   int64
		city string
	}
	seen := map[string][]h{}
	for rows.Next() {
		var x h
		var name, state string
		if err := rows.Scan(&x.id, &name, &state, &x.city); err != nil {
			rows.Close()
			return err
		}
		if l := loose(name); len(l) >= 3 && state != "" {
			seen[state+"|"+l] = append(seen[state+"|"+l], x)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	pair := func(a, b h, why string) error {
		_, err := tx.Exec(`INSERT OR IGNORE INTO duplicates(a,b,reason,created_at) VALUES(?,?,?,?)`, a.id, b.id, why, g.ts())
		return err
	}
	// Each is paired with the first of its name in the state, and with every
	// other in its own town: two towns being settled says nothing about two
	// records in one of them.
	for _, list := range seen {
		for i := 1; i < len(list); i++ {
			town := strings.EqualFold(list[0].city, list[i].city)
			why := "like names in the same state"
			if town {
				why = "like names in the same city"
			}
			if err := pair(list[0], list[i], why); err != nil {
				return err
			}
			for k := max(1, i-30); k < i; k++ {
				if strings.EqualFold(list[k].city, list[i].city) {
					if err := pair(list[k], list[i], "like names in the same city"); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// Report prints how an import went.
func (g *Store) Report(ctx context.Context, w io.Writer, id int64) error {
	var kind, file, status, note string
	var n [4]int
	if err := g.DB.QueryRowContext(ctx, `SELECT kind,file,status,note,added,changed,same,skipped FROM imports WHERE id=?`, id).Scan(&kind, &file, &status, &note, &n[0], &n[1], &n[2], &n[3]); err != nil {
		return err
	}
	fmt.Fprintf(w, "%s from %s: %s. %s\n  new %d, changed %d, same %d, skipped %d\n", kind, file, status, note, n[0], n[1], n[2], n[3])
	rows, err := g.DB.QueryContext(ctx, `SELECT count(*),problem FROM import_problems WHERE import_id=? GROUP BY problem ORDER BY 1 DESC LIMIT 25`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var c int
		var p string
		if err := rows.Scan(&c, &p); err != nil {
			return err
		}
		fmt.Fprintf(w, "  %6d × %s\n", c, p)
	}
	return rows.Err()
}

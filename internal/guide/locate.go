package guide

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"hms/internal/geoindex"
)

// Runs of the position finder (T111): a lasting line of hotels that any
// number of workers take from, that goes on after a restart, and whose
// results only become candidate pins when a person applies the run. Applying
// copies the directory first and can be taken back.

// LocateScope says which hotels a run looks for.
type LocateScope struct {
	State   string  // one state, or all
	Limit   int     // at most this many; 0 for all
	Pilot   bool    // 50 hotels with a street address from each of Delta, FCT, Lagos and Rivers
	IDs     []int64 // these hotels only
	Workers int
}

// PilotStates are the states of the pilot run.
var PilotStates = []string{"Delta", "FCT", "Lagos", "Rivers"}

const locateTries = 3

// StartLocate makes a run. Hotels that are archived, already have an approved
// position or still have a proposal waiting from an earlier run are left out.
func (g *Store) StartLocate(ctx context.Context, who string, sc LocateScope) (id int64, n int, err error) {
	sc.Workers = min(max(sc.Workers, 1), 8)
	picked, label, err := g.pickHotels(ctx, sc, osmSource)
	if err != nil {
		return 0, 0, err
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := noOpenRun(tx); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO locate_runs(label,status,workers,asked_by,created_at) VALUES(?,?,?,?,?)`, label, "waiting", sc.Workers, who, g.ts())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		st, err := tx.Prepare(`INSERT OR IGNORE INTO locate_items(run_id,hotel_id,asked) VALUES(?,?,?)`)
		if err != nil {
			return err
		}
		defer st.Close()
		for _, s := range picked {
			if _, err := st.Exec(id, s.ID, s.Asked()); err != nil {
				return err
			}
		}
		n = len(picked)
		return g.log(tx, who, "locate_started", 0, fmt.Sprintf("run %d: %s, %d hotels", id, label, n))
	})
	return id, n, err
}

func noOpenRun(tx *sql.Tx) error {
	var busy int
	if err := tx.QueryRow(`SELECT count(*) FROM locate_runs WHERE status IN ('waiting','working','paused')`).Scan(&busy); err != nil {
		return err
	}
	if busy > 0 {
		return problem("a run has not finished yet. Let it finish, or stop it, first")
	}
	return nil
}

// osmSource is the source of positions from our own copy of OpenStreetMap.
const osmSource = "OpenStreetMap"

// pickHotels are the hotels of a scope to look for in a source: those with no
// approved position, and none of that source's waiting for a person.
func (g *Store) pickHotels(ctx context.Context, sc LocateScope, source string) (picked []Seeking, label string, err error) {
	if sc.State != "" && !isState(sc.State) {
		return nil, "", problem("choose one of the states")
	}
	if sc.Limit < 0 || sc.Limit > 100000 || len(sc.IDs) > 5000 {
		return nil, "", problem("that is too many for one run")
	}
	base := `SELECT id,name,address,city,state,lga FROM hotels h WHERE lifecycle!='archived' AND tenant_id IS NULL AND name!='' AND state!='' AND lat_e6 IS NULL
	 AND NOT EXISTS(SELECT 1 FROM pins p WHERE p.hotel_id=h.id AND (p.status='approved' OR p.run_id>0 AND p.status='candidate' AND p.source=?))`
	add := func(q string, a ...any) error {
		rows, err := g.DB.QueryContext(ctx, q, append([]any{source}, a...)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s Seeking
			if err := rows.Scan(&s.ID, &s.Name, &s.Address, &s.City, &s.State, &s.LGA); err != nil {
				return err
			}
			picked = append(picked, s)
		}
		return rows.Err()
	}
	label = "All hotels without a position"
	switch {
	case sc.Pilot:
		label = "Pilot: 50 each from " + strings.Join(PilotStates, ", ")
		for _, st := range PilotStates {
			// spread over the list, the same hotels each time
			if err := add(base+` AND state=? AND address_ok=1 ORDER BY (id*2654435761)%1000003 LIMIT 50`, st); err != nil {
				return nil, "", err
			}
		}
	case len(sc.IDs) > 0:
		label = fmt.Sprintf("%d chosen hotels", len(sc.IDs))
		want := map[int64]bool{}
		for _, i := range sc.IDs {
			want[i] = true
		}
		if err := add(base + ` ORDER BY id`); err != nil {
			return nil, "", err
		}
		keep := picked[:0]
		for _, s := range picked {
			if want[s.ID] {
				keep = append(keep, s)
			}
		}
		picked = keep
	default:
		q, a := base, []any{}
		if sc.State != "" {
			q, a, label = q+` AND state=?`, append(a, sc.State), "All hotels without a position in "+sc.State
		}
		q += ` ORDER BY address_ok DESC, id`
		if sc.Limit > 0 {
			q, a = q+` LIMIT ?`, append(a, sc.Limit)
			label = fmt.Sprintf("%s (first %d)", label, sc.Limit)
		}
		if err := add(q, a...); err != nil {
			return nil, "", err
		}
	}
	if len(picked) == 0 {
		return nil, "", problem("no hotel needs looking for: each has a position, a proposal waiting, or no state")
	}
	return picked, label, nil
}

func isState(s string) bool {
	for _, x := range States {
		if x == s {
			return true
		}
	}
	return false
}

// PauseLocate stops or restarts the workers of the open run.
func (g *Store) PauseLocate(ctx context.Context, who string, pause bool) error {
	from, to := "('waiting','working')", "paused"
	if !pause {
		from, to = "('paused')", "waiting"
	}
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE locate_runs SET status=? WHERE status IN `+from, to)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return problem("there is no run to %s", map[bool]string{true: "pause", false: "go on with"}[pause])
		}
		return g.log(tx, who, "locate_"+to, 0, "")
	})
}

// StopLocate ends the open run where it is. What was found stays and can be
// applied; hotels not reached are not looked for.
func (g *Store) StopLocate(ctx context.Context, who string) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRow(`SELECT id FROM locate_runs WHERE status IN ('waiting','working','paused')`).Scan(&id); err != nil {
			return problem("there is no run to stop")
		}
		if _, err := tx.Exec(`UPDATE locate_items SET status='failed',error='The run was stopped before this hotel was reached' WHERE run_id=? AND status IN ('waiting','working')`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE locate_runs SET status='done',finished_at=?,note='Stopped by '||? WHERE id=?`, g.ts(), who, id); err != nil {
			return err
		}
		return g.log(tx, who, "locate_stopped", 0, fmt.Sprintf("run %d", id))
	})
}

// LocateWork works through the open run with this many workers until it is
// done, paused or ctx ends. It is safe to run twice at once, from the
// website and the command line: each takes its own hotels from the line.
// pace is a rest between batches, to leave the server's CPU to guests.
func (g *Store) LocateWork(ctx context.Context, x *geoindex.Index, workers int, pace time.Duration) (done int, err error) {
	workers = min(max(workers, 1), runtime.NumCPU(), 8)
	var run int64
	if err := g.DB.QueryRowContext(ctx, `SELECT id FROM locate_runs WHERE status IN ('waiting','working') ORDER BY id LIMIT 1`).Scan(&run); err == sql.ErrNoRows {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	// Hotels taken by a worker that stopped (a restart) go back in line.
	stale := g.Now().Add(-5 * time.Minute).UTC().Format(time.RFC3339)
	if _, err := g.DB.ExecContext(ctx, `UPDATE locate_items SET status='waiting' WHERE run_id=? AND status='working' AND claimed_at<?`, run, stale); err != nil {
		return 0, err
	}
	if _, err := g.DB.ExecContext(ctx, `UPDATE locate_runs SET status='working',map=?,started_at=CASE started_at WHEN '' THEN ? ELSE started_at END WHERE id=? AND status='waiting'`, x.Label(), g.ts(), run); err != nil {
		return 0, err
	}
	for ctx.Err() == nil {
		var status string
		if err := g.DB.QueryRowContext(ctx, `SELECT status FROM locate_runs WHERE id=?`, run).Scan(&status); err != nil {
			return done, err
		}
		if status != "working" {
			return done, nil // paused or stopped
		}
		batch, err := g.claim(ctx, run, workers*8)
		if err != nil {
			return done, err
		}
		if len(batch) == 0 {
			var open int
			if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM locate_items WHERE run_id=? AND status IN ('waiting','working')`, run).Scan(&open); err != nil {
				return done, err
			}
			if open == 0 {
				_, err := g.DB.ExecContext(ctx, `UPDATE locate_runs SET status='done',finished_at=? WHERE id=? AND status='working'`, g.ts(), run)
				return done, err
			}
			select { // another worker has the last ones
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
			continue
		}
		results := make([]locateResult, len(batch))
		var wg sync.WaitGroup
		next := make(chan int)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range next {
					results[i] = g.locateOne(ctx, x, batch[i])
				}
			}()
		}
		for i := range batch {
			next <- i
		}
		close(next)
		wg.Wait()
		if ctx.Err() != nil {
			return done, nil // the claimed hotels go back in line on the next start
		}
		if err := g.keepResults(context.WithoutCancel(ctx), run, batch, results); err != nil {
			return done, err
		}
		done += len(batch)
		if pace > 0 {
			select {
			case <-ctx.Done():
			case <-time.After(pace):
			}
		}
	}
	return done, nil
}

type locateItem struct {
	Seeking
	asked string
	tries int
}

type locateResult struct {
	found Located
	err   error
	asked string
}

// claim takes up to n waiting hotels of a run.
func (g *Store) claim(ctx context.Context, run int64, n int) ([]locateItem, error) {
	var out []locateItem
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT i.hotel_id,i.asked,i.tries,h.name,h.address,h.city,h.state,h.lga FROM locate_items i JOIN hotels h ON h.id=i.hotel_id
		 WHERE i.run_id=? AND i.status='waiting' ORDER BY i.hotel_id LIMIT ?`, run, n)
		if err != nil {
			return err
		}
		for rows.Next() {
			var it locateItem
			if err := rows.Scan(&it.ID, &it.asked, &it.tries, &it.Name, &it.Address, &it.City, &it.State, &it.LGA); err != nil {
				rows.Close()
				return err
			}
			out = append(out, it)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, it := range out {
			if _, err := tx.Exec(`UPDATE locate_items SET status='working',tries=tries+1,claimed_at=? WHERE run_id=? AND hotel_id=?`, g.ts(), run, it.ID); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func (g *Store) locateOne(ctx context.Context, x *geoindex.Index, it locateItem) (r locateResult) {
	defer func() {
		if p := recover(); p != nil {
			r.err = fmt.Errorf("the finder failed on this hotel: %v", p)
		}
	}()
	web, err := g.webSpots(ctx, it.ID)
	if err != nil {
		return locateResult{err: err}
	}
	f, err := Locate(ctx, x, it.Seeking, web)
	return locateResult{found: f, err: err, asked: it.Seeking.Asked()}
}

// webSpots are the positions the web check proposed for a hotel.
func (g *Store) webSpots(ctx context.Context, hotel int64) ([]MapSpot, error) {
	rows, err := g.DB.QueryContext(ctx, `SELECT lat_e6,lng_e6,source FROM pins WHERE hotel_id=? AND source LIKE 'Web check:%' AND status!='rejected' LIMIT 5`, hotel)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MapSpot
	for rows.Next() {
		var la, lo int64
		var src string
		if err := rows.Scan(&la, &lo, &src); err != nil {
			return nil, err
		}
		out = append(out, MapSpot{Lat: float64(la) / 1e6, Lng: float64(lo) / 1e6, Label: src})
	}
	return out, rows.Err()
}

func e6(v float64) any {
	if v == 0 {
		return nil
	}
	return int64(math.Round(v * 1e6))
}

func (g *Store) keepResults(ctx context.Context, run int64, batch []locateItem, results []locateResult) error {
	return g.tx(ctx, false, func(tx *sql.Tx) error {
		for i, it := range batch {
			r := results[i]
			if r.err != nil {
				status := "waiting"
				if it.tries+1 >= locateTries {
					status = "failed"
				}
				if _, err := tx.Exec(`UPDATE locate_items SET status=?,error=? WHERE run_id=? AND hotel_id=?`, status, clean(r.err.Error(), 300), run, it.ID); err != nil {
					return err
				}
				continue
			}
			others, _ := json.Marshal(r.found.Others)
			if r.found.Others == nil {
				others = []byte("[]")
			}
			if _, err := tx.Exec(`UPDATE locate_items SET status='done',asked=?,class=?,lat_e6=?,lng_e6=?,precision=?,score=?,evidence=?,others=?,error='',done_at=? WHERE run_id=? AND hotel_id=?`,
				r.asked, r.found.Class, e6(r.found.Lat), e6(r.found.Lng), r.found.Precision, r.found.Score, clean(r.found.Evidence, 600), string(others), g.ts(), run, it.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// LocateReport is what applying a run did, or would do.
type LocateReport struct {
	Run       int64          `json:"run"`
	Added     map[string]int `json:"added"` // candidate positions, by class
	Unmatched int            `json:"unmatched"`
	Skipped   map[string]int `json:"skipped"` // why, how many
	Backup    string         `json:"backup,omitempty"`
	Dry       bool           `json:"dry"`
}

func (r LocateReport) String() string {
	var b strings.Builder
	verb := "Added"
	if r.Dry {
		verb = "Would add"
	}
	fmt.Fprintf(&b, "%s candidate positions: %d high-confidence hotel matches, %d streets, %d areas, %d conflicts (%d positions to choose from). %d not found.\n",
		verb, r.Added[ClassHigh], r.Added[ClassStreet], r.Added[ClassArea], r.Added["conflict_hotels"], r.Added[ClassConflict], r.Unmatched)
	if r.Added[ClassWeak] > 0 {
		fmt.Fprintf(&b, "%s for a closer look: %d hotels with thin proof (%d positions).\n", verb, r.Added["weak_hotels"], r.Added[ClassWeak])
	}
	keys := make([]string, 0, len(r.Skipped))
	for k := range r.Skipped {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "Left out, %s: %d\n", k, r.Skipped[k])
	}
	if r.Backup != "" {
		fmt.Fprintf(&b, "A copy of the directory from before is at %s\n", r.Backup)
	}
	return b.String()
}

// ApplyLocate turns a finished run's results into candidate pins, after
// checking each one again. Nothing else in a record changes: not its name,
// address, photos, publication or owner, and no position is approved. With
// dry, it only reports. Otherwise the directory is copied first.
func (g *Store) ApplyLocate(ctx context.Context, who string, run int64, dry bool) (LocateReport, error) {
	rep := LocateReport{Run: run, Added: map[string]int{}, Skipped: map[string]int{}, Dry: dry}
	var status, source string
	if err := g.DB.QueryRowContext(ctx, `SELECT status,source FROM locate_runs WHERE id=?`, run).Scan(&status, &source); err != nil {
		return rep, missing(err)
	}
	if status != "done" {
		return rep, problem("only a finished run that wasn't applied yet can be applied (this one is %s)", status)
	}
	if !dry {
		var err error
		if rep.Backup, err = g.Backup(ctx, fmt.Sprintf("before-locate-run-%d", run)); err != nil {
			return rep, fmt.Errorf("copying the directory first: %w", err)
		}
	}
	err := g.tx(ctx, false, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT i.hotel_id,i.asked,i.class,coalesce(i.lat_e6,0),coalesce(i.lng_e6,0),i.precision,i.score,i.evidence,i.others,
		 h.name,h.address,h.city,h.state,h.lga,h.lifecycle,coalesce(h.tenant_id,0),h.lat_e6 IS NOT NULL
		 FROM locate_items i JOIN hotels h ON h.id=i.hotel_id WHERE i.run_id=? AND i.status='done' ORDER BY i.hotel_id`, run)
		if err != nil {
			return err
		}
		type row struct {
			s                       Seeking
			asked, class, prec, why string
			others                  string
			lat, lng                int64
			score                   int
			life                    string
			tenant                  int64
			pinned                  bool
		}
		var list []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.s.ID, &r.asked, &r.class, &r.lat, &r.lng, &r.prec, &r.score, &r.why, &r.others, &r.s.Name, &r.s.Address, &r.s.City, &r.s.State, &r.s.LGA, &r.life, &r.tenant, &r.pinned); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		add := func(r row, lat, lng float64, class, prec, why string, score int) (bool, error) {
			if w := CheckPin(r.s.State, lat, lng); w != "" {
				rep.Skipped["the position fails a check ("+w+")"]++
				return false, nil
			}
			if prec == "" || prec == "unknown" && class != ClassConflict {
				prec = "unknown"
			}
			if dry {
				return true, nil
			}
			res, err := tx.Exec(`INSERT OR IGNORE INTO pins(hotel_id,lat_e6,lng_e6,source,evidence,precision,warning,class,run_id,score,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				r.s.ID, int64(math.Round(lat*1e6)), int64(math.Round(lng*1e6)), source, clean(why, 400), prec, "", class, run, score, g.ts())
			if err != nil {
				return false, err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				rep.Skipped["the same position was proposed already"]++
				return false, nil
			}
			return true, nil
		}
		for _, r := range list {
			switch {
			case r.class == ClassUnmatched:
				rep.Unmatched++
				continue
			case r.life == "archived" || r.tenant != 0:
				rep.Skipped["archived or registered since"]++
				continue
			case r.pinned:
				rep.Skipped["a person approved a position since"]++
				continue
			case r.asked != r.s.Asked():
				rep.Skipped["the name or address changed since it was looked for"]++
				continue
			}
			if r.class == ClassConflict || r.class == ClassWeak && r.lat == 0 {
				var others []MapSpot
				if json.Unmarshal([]byte(r.others), &others) != nil || len(others) == 0 {
					rep.Skipped["a conflict without positions"]++
					continue
				}
				any := false
				for _, o := range others[:min(4, len(others))] {
					lead := "Conflicting evidence: "
					if r.class == ClassWeak {
						lead = ""
					}
					ok, err := add(r, o.Lat, o.Lng, r.class, "unknown", lead+r.why+". This one: "+o.Label+" "+o.URL, r.score)
					if err != nil {
						return err
					}
					if ok {
						rep.Added[r.class]++
						any = true
					}
				}
				if any {
					rep.Added[r.class+"_hotels"]++
				}
				continue
			}
			ok, err := add(r, float64(r.lat)/1e6, float64(r.lng)/1e6, r.class, r.prec, r.why, r.score)
			if err != nil {
				return err
			}
			if ok {
				rep.Added[r.class]++
				if r.class == ClassWeak {
					rep.Added["weak_hotels"]++
				}
			}
		}
		if dry {
			return nil
		}
		if _, err := tx.Exec(`UPDATE locate_runs SET status='applied',applied_by=?,applied_at=?,backup=? WHERE id=?`, who, g.ts(), rep.Backup, run); err != nil {
			return err
		}
		return g.log(tx, who, "locate_applied", 0, fmt.Sprintf("run %d: %s", run, strings.TrimSpace(rep.String())))
	})
	return rep, err
}

// UndoLocate takes back the candidate positions an applied run added. Those a
// person has already approved or rejected stay: that was a person's decision.
func (g *Store) UndoLocate(ctx context.Context, who string, run int64) (removed, kept int, err error) {
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRow(`SELECT status FROM locate_runs WHERE id=?`, run).Scan(&status); err != nil {
			return missing(err)
		}
		if status != "applied" {
			return problem("only an applied run can be taken back")
		}
		res, err := tx.Exec(`DELETE FROM pins WHERE run_id=? AND status='candidate'`, run)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		removed = int(n)
		if err := tx.QueryRow(`SELECT count(*) FROM pins WHERE run_id=?`, run).Scan(&kept); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE locate_runs SET status='undone',undone_by=?,undone_at=? WHERE id=?`, who, g.ts(), run); err != nil {
			return err
		}
		return g.log(tx, who, "locate_undone", 0, fmt.Sprintf("run %d: %d proposals removed, %d decided by a person kept", run, removed, kept))
	})
	return removed, kept, err
}

// Backup copies the directory database into backups/, whole and consistent,
// and says where.
func (g *Store) Backup(ctx context.Context, why string) (string, error) {
	dir := filepath.Join(g.Dir, "backups")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	p := filepath.Join(dir, why+"-"+g.Now().UTC().Format("20060102-150405")+".db")
	return p, g.CopyTo(ctx, p)
}

// CopyTo writes a whole, consistent copy of the directory database to a new
// file, while the website goes on using it.
func (g *Store) CopyTo(ctx context.Context, path string) error {
	if _, err := os.Stat(path); err == nil {
		return problem("%s is there already", path)
	}
	_, err := g.DB.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// ---- moving results between servers ----

type locateLine struct {
	Hotel     int64     `json:"hotel_id"`
	Asked     string    `json:"asked"`
	Status    string    `json:"status"`
	Class     string    `json:"class,omitempty"`
	Lat       float64   `json:"lat,omitempty"`
	Lng       float64   `json:"lng,omitempty"`
	Precision string    `json:"precision,omitempty"`
	Score     int       `json:"score,omitempty"`
	Evidence  string    `json:"evidence,omitempty"`
	Others    []MapSpot `json:"others,omitempty"`
	Error     string    `json:"error,omitempty"`
}

type locateHead struct {
	Format int    `json:"ghms_locate"`
	Run    int64  `json:"run"`
	Label  string `json:"label"`
	Map    string `json:"map"`
	Source string `json:"source,omitempty"` // none in files made before T141: OpenStreetMap
}

// ExportLocate writes a finished run's results as JSON lines, to carry from
// the server that matched them to the one that keeps the directory.
func (g *Store) ExportLocate(ctx context.Context, run int64, w io.Writer) (n int, err error) {
	var h locateHead
	var status string
	if err := g.DB.QueryRowContext(ctx, `SELECT id,label,map,status,source FROM locate_runs WHERE id=?`, run).Scan(&h.Run, &h.Label, &h.Map, &status, &h.Source); err != nil {
		return 0, missing(err)
	}
	if status != "done" && status != "applied" {
		return 0, problem("the run hasn't finished yet")
	}
	h.Format = 1
	enc := json.NewEncoder(w)
	if err := enc.Encode(h); err != nil {
		return 0, err
	}
	rows, err := g.DB.QueryContext(ctx, `SELECT hotel_id,asked,status,class,coalesce(lat_e6,0),coalesce(lng_e6,0),precision,score,evidence,others,error FROM locate_items WHERE run_id=? AND status IN ('done','failed') ORDER BY hotel_id`, run)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var l locateLine
		var la, lo int64
		var others string
		if err := rows.Scan(&l.Hotel, &l.Asked, &l.Status, &l.Class, &la, &lo, &l.Precision, &l.Score, &l.Evidence, &others, &l.Error); err != nil {
			return n, err
		}
		l.Lat, l.Lng = float64(la)/1e6, float64(lo)/1e6
		json.Unmarshal([]byte(others), &l.Others)
		if err := enc.Encode(l); err != nil {
			return n, err
		}
		n++
	}
	return n, rows.Err()
}

// ImportLocate reads results written by ExportLocate into a new finished
// run, ready to be applied. Each line is checked: the hotel must exist, and
// a position must be in Nigeria and in a known state.
func (g *Store) ImportLocate(ctx context.Context, who, name string, r io.Reader) (run int64, bad map[string]int, err error) {
	bad = map[string]int{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	if !sc.Scan() {
		return 0, bad, problem("the file is empty")
	}
	var head locateHead
	if json.Unmarshal(sc.Bytes(), &head) != nil || head.Format != 1 {
		return 0, bad, problem("this is not a results file of the position finder")
	}
	if head.Source == "" {
		head.Source = osmSource
	}
	if head.Source != osmSource && head.Source != overtureSource {
		return 0, bad, problem("the results are from a source we don't know: %s", clean(head.Source, 60))
	}
	var lines []locateLine
	seen := map[int64]bool{}
	for sc.Scan() {
		if len(lines) > 200000 {
			return 0, bad, problem("the file has too many lines")
		}
		var l locateLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			bad["a line that can't be read"]++
			continue
		}
		switch {
		case seen[l.Hotel]:
			bad["the same hotel twice"]++
			continue
		case l.Status != "done" && l.Status != "failed":
			bad["unknown status"]++
			continue
		case l.Status == "done" && !strings.Contains(" high street area unmatched conflict weak ", " "+l.Class+" "):
			bad["unknown class"]++
			continue
		case (l.Class == ClassHigh || l.Class == ClassStreet || l.Class == ClassArea || l.Class == ClassWeak && l.Lat != 0) && !InNigeria(l.Lat, l.Lng):
			bad["a position outside Nigeria"]++
			continue
		}
		seen[l.Hotel] = true
		lines = append(lines, l)
	}
	if err := sc.Err(); err != nil {
		return 0, bad, problem("the file can't be read: %v", err)
	}
	err = g.tx(ctx, false, func(tx *sql.Tx) error {
		if err := noOpenRun(tx); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO locate_runs(label,map,status,from_file,asked_by,created_at,started_at,finished_at,note,source) VALUES(?,?,?,?,?,?,?,?,?,?)`,
			clean(head.Label, 200), clean(head.Map, 300), "done", clean(name, 200), who, g.ts(), g.ts(), g.ts(), fmt.Sprintf("Run %d of the other server", head.Run), head.Source)
		if err != nil {
			return err
		}
		if run, err = res.LastInsertId(); err != nil {
			return err
		}
		exists, err := tx.Prepare(`SELECT 1 FROM hotels WHERE id=?`)
		if err != nil {
			return err
		}
		defer exists.Close()
		ins, err := tx.Prepare(`INSERT INTO locate_items(run_id,hotel_id,status,asked,class,lat_e6,lng_e6,precision,score,evidence,others,error,done_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer ins.Close()
		kept := 0
		for _, l := range lines {
			var one int
			if exists.QueryRow(l.Hotel).Scan(&one) != nil {
				bad["no such hotel here"]++
				continue
			}
			others, _ := json.Marshal(l.Others)
			if l.Others == nil {
				others = []byte("[]")
			}
			prec := l.Precision
			if prec != "building" && prec != "street" && prec != "area" {
				prec = ""
			}
			if _, err := ins.Exec(run, l.Hotel, l.Status, clean(l.Asked, 40), l.Class, e6(l.Lat), e6(l.Lng), prec, min(max(l.Score, 0), 100), clean(l.Evidence, 600), string(others), clean(l.Error, 300), g.ts()); err != nil {
				return err
			}
			kept++
		}
		if kept == 0 {
			return problem("no line of the file can be used")
		}
		return g.log(tx, who, "locate_imported", 0, fmt.Sprintf("run %d from %s: %d hotels", run, clean(name, 100), kept))
	})
	return run, bad, err
}

// ---- what the console shows ----

// LocateProgress is where the finder stands: every hotel, the open or last
// run, its speed and when it should finish.
func (g *Store) LocateProgress(ctx context.Context) (Row, error) {
	p, err := keep(ctx, g, "locate progress", g.locateProgress)
	return maps.Clone(p), err // the console adds to it
}

func (g *Store) locateProgress(ctx context.Context) (Row, error) {
	all, err := g.rows(ctx, `SELECT count(*) hotels,
	 coalesce(sum(lat_e6 IS NOT NULL),0) verified,
	 coalesce(sum(lat_e6 IS NOT NULL AND pin_precision='building' AND pin_stale=0),0) verified_exact,
	 coalesce(sum(lat_e6 IS NULL AND address_ok=1),0) addressed_without
	 FROM hotels WHERE lifecycle!='archived' AND tenant_id IS NULL`)
	if err != nil {
		return nil, err
	}
	out := all[0]
	const waits = ` FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.status='candidate' AND p.class!='' AND h.lat_e6 IS NULL AND h.lifecycle!='archived' AND +h.tenant_id IS NULL`
	// A hotel can wait in several classes, so they don't add up to the hotels.
	var hotels int64
	if err := g.DB.QueryRowContext(ctx, `SELECT count(DISTINCT p.hotel_id)`+waits).Scan(&hotels); err != nil {
		return nil, err
	}
	out["waiting_hotels"] = hotels
	pins, err := g.rows(ctx, `SELECT p.class,count(DISTINCT p.hotel_id) n`+waits+` GROUP BY p.class`)
	if err != nil {
		return nil, err
	}
	waiting := Row{ClassHigh: int64(0), ClassStreet: int64(0), ClassArea: int64(0), ClassConflict: int64(0), ClassWeak: int64(0), ClassOwner: int64(0)}
	for _, p := range pins {
		waiting[p["class"].(string)] = p["n"]
	}
	out["waiting_review"] = waiting
	runs, err := g.rows(ctx, `SELECT r.id,r.label,r.map,r.source,r.status,r.workers,r.from_file,r.backup,r.note,r.asked_by,r.created_at,r.started_at,r.finished_at,r.applied_by,r.applied_at,r.undone_by,r.undone_at,
	 count(i.hotel_id) total,coalesce(sum(i.status='waiting'),0) waiting,coalesce(sum(i.status='working'),0) working,coalesce(sum(i.status='done'),0) done,coalesce(sum(i.status='failed'),0) failed,
	 coalesce(sum(i.class='high'),0) high,coalesce(sum(i.class='street'),0) street,coalesce(sum(i.class='area'),0) area,coalesce(sum(i.class='conflict'),0) conflict,coalesce(sum(i.class='weak'),0) weak,coalesce(sum(i.class='unmatched'),0) unmatched
	 FROM locate_runs r LEFT JOIN locate_items i ON i.run_id=r.id GROUP BY r.id ORDER BY r.id DESC LIMIT 10`)
	if err != nil {
		return nil, err
	}
	out["runs"] = runs
	if len(runs) > 0 {
		r := runs[0]
		// speed over the last ten minutes of work
		var recent int64
		since := g.Now().Add(-10 * time.Minute).UTC().Format(time.RFC3339)
		if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM locate_items WHERE run_id=? AND done_at>=?`, r["id"], since).Scan(&recent); err != nil {
			return nil, err
		}
		perMin := float64(recent) / 10
		if started, _ := time.Parse(time.RFC3339, r["started_at"].(string)); !started.IsZero() {
			if mins := g.Now().Sub(started).Minutes(); mins > 0 && mins < 10 {
				perMin = float64(recent) / math.Max(mins, 0.5)
			}
		}
		out["per_minute"] = math.Round(perMin*10) / 10
		left := r["waiting"].(int64) + r["working"].(int64)
		if perMin > 0 && left > 0 && (r["status"] == "working") {
			out["eta"] = g.Now().Add(time.Duration(float64(left) / perMin * float64(time.Minute))).UTC().Format(time.RFC3339)
		}
	}
	return out, nil
}

// statesSQL goes through the proposals once and joins them. Looking them up
// again for each hotel took over 10 s with 3,000 of them and 10,935 hotels
// (T146); a test keeps it from coming back.
const statesSQL = `WITH w AS (SELECT hotel_id,max(class='high') high,max(class='street') street,max(class='area') area,max(class='conflict') conflict,max(class='weak') weak
	  FROM pins WHERE status='candidate' AND class!='' GROUP BY hotel_id),
	 u AS (SELECT hotel_id FROM locate_items WHERE class='unmatched' AND run_id=(SELECT max(id) FROM locate_runs WHERE status IN ('done','applied') AND source='OpenStreetMap'))
	 SELECT CASE h.state WHEN '' THEN '` + NoState + `' ELSE h.state END state, count(*) hotels,
	 coalesce(sum(h.lat_e6 IS NOT NULL),0) verified,
	 coalesce(sum(h.lat_e6 IS NOT NULL AND h.pin_precision='building' AND h.pin_stale=0),0) verified_exact,
	 coalesce(sum(w.high),0) high,coalesce(sum(w.street),0) street,coalesce(sum(w.area),0) area,coalesce(sum(w.conflict),0) conflict,coalesce(sum(w.weak),0) weak,
	 count(u.hotel_id) unmatched
	 FROM hotels h LEFT JOIN w ON w.hotel_id=h.id AND h.lat_e6 IS NULL LEFT JOIN u ON u.hotel_id=h.id
	 WHERE h.lifecycle!='archived' AND h.tenant_id IS NULL GROUP BY 1 ORDER BY 1`

// LocateStates is how much of each state has a position: approved, waiting
// for a person by class, and not found by the last run.
func (g *Store) LocateStates(ctx context.Context) ([]Row, error) {
	return keep(ctx, g, "locate states", func(ctx context.Context) ([]Row, error) { return g.rows(ctx, statesSQL) })
}

// toCheck is a proposed position a person may still decide. The + keeps SQLite
// from starting at every unregistered hotel: there are thousands (T155).
const toCheck = `p.status='candidate' AND p.class!='' AND h.lifecycle!='archived' AND +h.tenant_id IS NULL AND h.lat_e6 IS NULL`

// LocateCandidates lists positions the finder proposed that wait for a
// person, best first. Once a person has approved a position for a hotel, what
// the other sources proposed for it no longer waits.
func (g *Store) LocateCandidates(ctx context.Context, class, state string, page, size int) (Row, error) {
	size = min(max(size, 1), 50)
	page = max(page, 1)
	return keep(ctx, g, fmt.Sprintf("candidates|%q|%q|%d|%d", class, state, page, size), func(ctx context.Context) (Row, error) {
		return g.locateCandidates(ctx, class, state, page, size)
	})
}

func (g *Store) locateCandidates(ctx context.Context, class, state string, page, size int) (Row, error) {
	where, args := toCheck, []any{}
	if class != "" {
		where, args = where+` AND p.class=?`, append(args, class)
	}
	if state != "" {
		if state == NoState {
			state = ""
		}
		where, args = where+` AND h.state=?`, append(args, state)
	}
	var total int64
	if err := g.DB.QueryRowContext(ctx, `SELECT count(*) FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE `+where, args...).Scan(&total); err != nil {
		return nil, err
	}
	page = min(page, lastPage(total, size)) // the last page may just have been decided
	rows, err := g.rows(ctx, `SELECT p.id,p.hotel_id,h.name,h.address,h.city,h.state,h.address_ok,p.lat_e6,p.lng_e6,p.class,p.score,p.precision,p.evidence,p.warning,p.run_id,p.source,`+versionSQL+`,
	 (SELECT count(*) FROM pins q WHERE q.hotel_id=p.hotel_id AND +q.status='candidate') positions
	 FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE `+where+` ORDER BY CASE p.class WHEN 'owner' THEN -1 WHEN 'high' THEN 0 WHEN 'street' THEN 1 WHEN 'weak' THEN 2 WHEN 'conflict' THEN 3 ELSE 4 END, p.score DESC, p.hotel_id, p.id LIMIT ? OFFSET ?`,
		append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	return Row{"rows": shortVersions(rows), "total": total, "page": page, "size": size}, nil
}

// DecidePins approves or rejects many proposed positions at once. Each is
// checked as if decided alone (DecidePin). For each approval the person says
// what they saw there, the building or only the street: it is never taken
// from the source. Two positions of one hotel can't both be right, so when a
// hotel is ticked twice neither is approved.
func (g *Store) DecidePins(ctx context.Context, who string, list []PinChoice, approve bool, note string) (done int, problems []string, err error) {
	if len(list) == 0 || len(list) > 100 {
		return 0, nil, problem("choose between 1 and 100 positions")
	}
	if note = clean(note, 400); approve && len(note) < 10 {
		return 0, nil, problem("write how you checked these positions")
	}
	type item struct {
		PinChoice
		hotel       int64
		class, name string
	}
	var items []item
	times, ids := map[int64]int{}, map[int64]bool{}
	for _, c := range list {
		if c.Exact != "" && c.Exact != "building" && c.Exact != "street" {
			return 0, nil, problem("say whether you saw the building, or only the right street")
		}
		if ids[c.ID] {
			continue
		}
		ids[c.ID] = true
		x := item{PinChoice: c}
		if err := g.DB.QueryRowContext(ctx, `SELECT p.hotel_id,p.class,h.name FROM pins p JOIN hotels h ON h.id=p.hotel_id WHERE p.id=? AND p.status='candidate'`, c.ID).Scan(&x.hotel, &x.class, &x.name); err != nil {
			problems = append(problems, fmt.Sprintf("position %d: already decided or gone", c.ID))
			continue
		}
		times[x.hotel]++
		items = append(items, x)
	}
	told := map[int64]bool{}
	for _, x := range items {
		why := ""
		switch {
		case !approve:
		case times[x.hotel] > 1:
			if told[x.hotel] {
				continue
			}
			told[x.hotel] = true
			why = "choose only one of its positions"
		case x.class == ClassArea:
			why = "only the area is known, so it can't be approved"
		case x.Exact == "":
			why = "say whether you saw the building, or only the right street"
		}
		if why != "" {
			problems = append(problems, x.name+": "+why)
			continue
		}
		if err := g.DecideSeen(ctx, who, x.PinChoice, approve, note); err != nil {
			var p Problem
			if !errors.As(err, &p) && !errors.Is(err, ErrNotFound) {
				return done, problems, err
			}
			problems = append(problems, x.name+": "+err.Error())
			continue
		}
		done++
	}
	return done, problems, nil
}

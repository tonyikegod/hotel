package cloud

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"hms/internal/geoindex"
	"hms/internal/guide"
)

// The position finder in the hotel checker (T111). The index of the map is
// made on another server from the OpenStreetMap extract and copied here; a
// run then looks each hotel up in it. Results only become candidate pins when
// a super administrator applies the run, and a person approves each pin.

// locateIndex is the index file, opened when first needed and again when the
// file is replaced.
type locateIndex struct {
	mu   sync.Mutex
	x    *geoindex.Index
	path string
	mod  time.Time
	err  string
}

// locatePath is where the index is: HMS_OSM_INDEX, or osm-index.db beside
// the directory.
func (s *Server) locatePath() string {
	if p := strings.TrimSpace(os.Getenv("HMS_OSM_INDEX")); p != "" {
		return p
	}
	return filepath.Join(s.guide.Dir, "osm-index.db")
}

func (s *Server) locateMap() (*geoindex.Index, string) {
	l := &s.locate
	l.mu.Lock()
	defer l.mu.Unlock()
	p := s.locatePath()
	st, err := os.Stat(p)
	if err != nil {
		if l.x != nil {
			l.x.Close()
			l.x = nil
		}
		return nil, "There is no map index on this server yet. Make it from the OpenStreetMap file with “hms locate index” and copy it to " + p
	}
	if l.x != nil && l.path == p && st.ModTime().Equal(l.mod) {
		return l.x, ""
	}
	if l.x != nil {
		l.x.Close()
		l.x = nil
	}
	x, err := geoindex.Open(p)
	if err != nil {
		l.err = err.Error()
		return nil, "The map index can't be opened: " + l.err
	}
	l.x, l.path, l.mod = x, p, st.ModTime()
	return x, ""
}

func (s *Server) wakeLocate() {
	select {
	case s.locateNow <- struct{}{}:
	default:
	}
}

// locateLoop works through an open run. One goroutine for the platform; it
// sleeps while there is nothing to do, and rests between batches so guests
// come first.
func (s *Server) locateLoop(ctx context.Context) {
	for {
		var open int
		s.guide.DB.QueryRowContext(ctx, `SELECT count(*) FROM locate_runs WHERE status IN ('waiting','working')`).Scan(&open)
		if open > 0 {
			if x, _ := s.locateMap(); x != nil {
				var workers int
				s.guide.DB.QueryRowContext(ctx, `SELECT workers FROM locate_runs WHERE status IN ('waiting','working') ORDER BY id LIMIT 1`).Scan(&workers)
				if _, err := s.guide.LocateWork(ctx, x, workers, 50*time.Millisecond); err != nil && ctx.Err() == nil {
					s.log.Error("position finder", "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			s.locate.mu.Lock()
			if s.locate.x != nil {
				s.locate.x.Close()
				s.locate.x = nil
			}
			s.locate.mu.Unlock()
			return
		case <-s.locateNow:
		case <-time.After(time.Minute):
		}
	}
}

func (s *Server) locateRoutes(m *http.ServeMux) {
	on := func(area, route string, h func(*http.Request, Admin) (any, error)) {
		m.HandleFunc(route, s.adminMay(area, s.answer(h)))
	}
	sure := func(route string, h func(*http.Request, Admin) (any, error)) { // super administrators, password typed again lately
		m.HandleFunc(route, s.adminMay("all", s.sure(s.answer(h))))
	}
	body := func(r *http.Request) (map[string]any, error) {
		in := map[string]any{}
		return in, readJSON(nil, r, &in, 64<<10)
	}
	run := func(r *http.Request) int64 { n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return n }

	on("guide", "GET /admin/api/guide/locate", func(r *http.Request, a Admin) (any, error) {
		p, err := s.guide.LocateProgress(r.Context())
		if err != nil {
			return nil, err
		}
		if p["states"], err = s.guide.LocateStates(r.Context()); err != nil {
			return nil, err
		}
		x, problem := s.locateMap()
		p["map_problem"] = problem
		if x != nil {
			p["map"] = map[string]string{"source": x.Meta["source"], "built_at": x.Meta["built_at"], "stats": x.Meta["stats"], "licence": x.Meta["licence"]}
		}
		return p, nil
	})
	on("guide", "GET /admin/api/guide/locate/candidates", func(r *http.Request, a Admin) (any, error) {
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("size"))
		return s.guide.LocateCandidates(r.Context(), q.Get("class"), q.Get("state"), page, size)
	})
	// Where every hotel stands, each counted once, and the hotels behind a
	// number (T148).
	on("guide", "GET /admin/api/guide/coverage", func(r *http.Request, a Admin) (any, error) {
		return s.guide.Coverage(r.Context(), r.URL.Query().Get("scope"))
	})
	on("guide", "GET /admin/api/guide/coverage/hotels", func(r *http.Request, a Admin) (any, error) {
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		return s.guide.CoverageHotels(r.Context(), q.Get("scope"), q.Get("outcome"), q.Get("state"), page, 20)
	})
	// What the directory really knows, place by place, and the lists of work
	// behind the numbers (T233).
	on("guide", "GET /admin/api/guide/truth", func(r *http.Request, a Admin) (any, error) {
		t, err := s.guide.TruthOf(r.Context(), r.URL.Query().Get("state"), r.URL.Query().Get("by"))
		if err != nil {
			return nil, err
		}
		book := map[string]int{} // only the platform's own records know who takes bookings
		for _, h := range s.current() {
			if h.Open {
				book[h.State]++
			}
		}
		return struct {
			guide.Truth
			Book  map[string]int `json:"book"`
			Kinds any            `json:"kinds"`
		}{t, book, guide.WorkKinds}, nil
	})
	on("guide", "GET /admin/api/guide/truth/work", func(r *http.Request, a Admin) (any, error) {
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("size"))
		return s.guide.Work(r.Context(), q.Get("kind"), q.Get("state"), q.Get("town"), page, size)
	})
	on("guide", "POST /admin/api/guide/locate/decide", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		pins, err := pinChoices(in)
		if err != nil {
			return nil, err
		}
		done, problems, err := s.guide.DecidePins(r.Context(), a.Email, pins, in["approve"] == true, str(in, "evidence"))
		if problems == nil {
			problems = []string{}
		}
		return map[string]any{"done": done, "problems": problems}, err
	})
	// The audit of exact positions (T220). People who check hotels answer;
	// only super administrators draw, finish or give one up.
	on("guide", "GET /admin/api/guide/map-audits", func(r *http.Request, a Admin) (any, error) {
		return s.guide.Audits(r.Context(), a.Email)
	})
	on("guide", "POST /admin/api/guide/map-audits/next", func(r *http.Request, a Admin) (any, error) {
		p, err := s.guide.AuditNext(r.Context(), a.Email)
		if err != nil {
			return nil, err
		}
		return map[string]any{"pin": p, "verdicts": guide.AuditVerdicts, "proofs": guide.AuditProofs, "map": s.deskMap()}, nil
	})
	on("guide", "POST /admin/api/guide/map-audit-positions/{id}", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		if str(in, "pass") != "" {
			return map[string]bool{"ok": true}, s.guide.PassAudit(r.Context(), a.Email, run(r), str(in, "pass"))
		}
		l := guide.AuditLook{Verdict: str(in, "verdict"), Proof: str(in, "proof"), Note: str(in, "note")}
		if at := str(in, "found"); at != "" { // "6.4598, 7.5380", as people copy it
			la, lo, err := parsePin("", "", at)
			if err != nil {
				return nil, errDeskSpot
			}
			lat, lng := float64(la)/1e6, float64(lo)/1e6
			l.Lat, l.Lng = &lat, &lng
		}
		return map[string]bool{"ok": true}, s.guide.AnswerAudit(r.Context(), a.Email, run(r), l)
	})
	on("guide", "GET /admin/api/guide/map-audits/{id}/faults", func(r *http.Request, a Admin) (any, error) {
		list, err := s.guide.AuditFaults(r.Context(), run(r))
		return map[string]any{"rows": list}, err
	})
	on("guide", "GET /admin/api/guide/doubts", func(r *http.Request, a Admin) (any, error) {
		list, err := s.guide.PinDoubts(r.Context())
		if err != nil {
			return nil, err
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		size = min(max(size, 10), 100)
		page = max(1, min(page, (len(list)+size-1)/size))
		from := min((page-1)*size, len(list))
		return map[string]any{"rows": append([]guide.PinDoubt{}, list[from:min(from+size, len(list))]...), "total": len(list), "page": page, "size": size}, nil
	})
	on("all", "POST /admin/api/guide/map-audits", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		n := guide.NewAudit{Size: int(whole0(in["size"])), Purpose: str(in, "purpose"), Again: in["again"] == true}
		for _, w := range strings.FieldsFunc(str(in, "left_out"), func(c rune) bool { return c < '0' || c > '9' }) {
			if id, err := strconv.ParseInt(w, 10, 64); err == nil {
				n.LeftOut = append(n.LeftOut, id)
			}
		}
		id, err := s.guide.StartAudit(r.Context(), a.Email, n)
		return map[string]int64{"id": id}, err
	})
	sure("POST /admin/api/guide/map-audits/{id}/finish", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		return s.guide.FinishAudit(r.Context(), a.Email, run(r), str(in, "statement"), in["early"] == true)
	})
	sure("POST /admin/api/guide/map-audits/{id}/give-up", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, s.guide.GiveUpAudit(r.Context(), a.Email, run(r), str(in, "why"))
	})
	file := func(area, route, name string, write func(*http.Request, io.Writer) error) {
		m.HandleFunc(route, s.adminMay(area, func(w http.ResponseWriter, r *http.Request, a Admin) {
			var b bytes.Buffer // whole first, so a problem is said and never a cut file sent
			if err := write(r, &b); err != nil {
				s.guideErr(w, err)
				return
			}
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
			w.Header().Set("Cache-Control", "no-store")
			w.Write(b.Bytes())
		}))
	}
	file("guide", "GET /admin/api/guide/map-audits/{id}/file", "map-audit.csv", func(r *http.Request, w io.Writer) error { return s.guide.WriteAudit(r.Context(), w, run(r)) })
	file("guide", "GET /admin/api/guide/truth/file", "hotels-to-check.csv", func(r *http.Request, w io.Writer) error {
		q := r.URL.Query()
		return s.guide.WriteWork(r.Context(), w, q.Get("kind"), q.Get("state"), q.Get("town"))
	})
	file("all", "GET /admin/api/guide/positions-file", "hotel-positions.csv", func(r *http.Request, w io.Writer) error {
		_, err := s.guide.WritePositions(r.Context(), w)
		return err
	})
	on("all", "POST /admin/api/guide/locate/start", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		if x, problem := s.locateMap(); x == nil {
			return nil, bad("%s", problem)
		}
		id, n, err := s.guide.StartLocate(r.Context(), a.Email, guide.LocateScope{State: str(in, "state"), Limit: int(whole0(in["limit"])), Pilot: in["pilot"] == true, Workers: int(whole0(in["workers"]))})
		s.wakeLocate()
		return map[string]int64{"run": id, "hotels": int64(n)}, err
	})
	on("all", "POST /admin/api/guide/locate/pause", func(r *http.Request, a Admin) (any, error) {
		in, err := body(r)
		if err != nil {
			return nil, err
		}
		err = s.guide.PauseLocate(r.Context(), a.Email, in["pause"] == true)
		s.wakeLocate()
		return map[string]bool{"ok": err == nil}, err
	})
	on("all", "POST /admin/api/guide/locate/stop", func(r *http.Request, a Admin) (any, error) {
		return map[string]bool{"ok": true}, s.guide.StopLocate(r.Context(), a.Email)
	})
	on("all", "POST /admin/api/guide/locate/{id}/trial", func(r *http.Request, a Admin) (any, error) {
		return s.guide.ApplyLocate(r.Context(), a.Email, run(r), true)
	})
	sure("POST /admin/api/guide/locate/{id}/apply", func(r *http.Request, a Admin) (any, error) {
		return s.guide.ApplyLocate(r.Context(), a.Email, run(r), false)
	})
	sure("POST /admin/api/guide/locate/{id}/undo", func(r *http.Request, a Admin) (any, error) {
		removed, kept, err := s.guide.UndoLocate(r.Context(), a.Email, run(r))
		return map[string]int{"removed": removed, "kept": kept}, err
	})
}

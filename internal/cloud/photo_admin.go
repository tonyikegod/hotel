package cloud

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"hms/internal/disk"
	"hms/internal/guide"
)

// The photo centre's routes and its worker (T89). What may be shown, and why,
// is decided in internal/guide/photos.go.

type (
	guideGet = func(string, func(*http.Request) (any, error))
	guideDo  = func(bool, string, func(*http.Request, Admin, map[string]any) (any, error))
)

func (s *Server) photoRoutes(m *http.ServeMux, get guideGet, do guideDo) {
	id := func(r *http.Request) int64 { n, _ := strconv.ParseInt(r.PathValue("id"), 10, 64); return n }
	page := func(r *http.Request) int { n, _ := strconv.Atoi(r.URL.Query().Get("page")); return n }
	get("/photos", func(r *http.Request) (any, error) {
		q := map[string]any{}
		for k := range r.URL.Query() {
			q[k] = r.URL.Query().Get(k)
		}
		ask := photoAsk(q)
		ask.Page = page(r)
		ask.Size, _ = strconv.Atoi(r.URL.Query().Get("size"))
		return s.guide.Photos(r.Context(), ask)
	})
	get("/permissions", func(r *http.Request) (any, error) {
		page, size := paging(r.URL.Query(), 20)
		return s.guide.Permissions(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("ended") != "", page, size)
	})
	m.HandleFunc("GET /admin/api/guide/permissions/{id}/file", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		path, mime, err := s.guide.PermissionFile(r.Context(), id(r))
		if err == nil {
			err = s.guide.Tell(r.Context(), a.Email, "document_opened", 0, "permission "+r.PathValue("id"))
		}
		s.privateFile(w, r, path, mime, err)
	}))
	// With a document, so not JSON. The session is in a header, so another
	// website can't send this form.
	add := func(whole bool) func(http.ResponseWriter, *http.Request, Admin) {
		return func(w http.ResponseWriter, r *http.Request, a Admin) {
			w.Header().Set("Cache-Control", "no-store")
			p, err := readPermission(w, r)
			if err == nil && whole != (p.Scope == "import") {
				err = guide.Problem("say what the permission covers")
			}
			var n, photos int64
			if err == nil {
				n, photos, err = s.guide.AddPermission(r.Context(), a.Email, p)
			}
			if err != nil {
				s.guideErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"id": n, "photos": photos})
		}
	}
	m.HandleFunc("POST /admin/api/guide/permissions", s.reviewerAuth(add(false)))
	// For everything one source gave us: a super administrator, asked again.
	m.HandleFunc("POST /admin/api/guide/permissions/import", s.adminAuth(s.sure(add(true))))
	do(false, "/permissions/{id}/end", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		n, err := s.guide.EndPermission(r.Context(), a.Email, id(r), str(in, "why"))
		return map[string]int64{"hidden": n}, err
	})

	choice := func(in map[string]any) guide.Choice {
		if list, ok := in["list"].(map[string]any); ok {
			ask := photoAsk(list)
			return guide.Choice{List: &ask}
		}
		return guide.Choice{IDs: idList(in)}
	}
	do(false, "/photo-move", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		to, _ := in["to"].(float64)
		n, err := s.guide.MovePhotos(r.Context(), a.Email, idList(in), int64(to))
		return map[string]int{"moved": n}, err
	})
	do(false, "/images/{id}/keep", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		n, err := s.guide.KeepHere(r.Context(), a.Email, id(r))
		return map[string]int{"others": n}, err
	})
	get("/photo-places", func(r *http.Request) (any, error) {
		size, _ := strconv.Atoi(r.URL.Query().Get("size"))
		return s.guide.PhotoPlaces(r.Context(), r.URL.Query().Get("state"), page(r), size)
	})
	get("/photo-space", func(r *http.Request) (any, error) { return s.photoSpace(r.Context()) })
	do(false, "/photo-check", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return s.guide.Check(r.Context(), choice(in))
	})
	get("/photo-jobs", func(r *http.Request) (any, error) {
		page, size := paging(r.URL.Query(), 15)
		return s.guide.PhotoJobs(r.Context(), page, size)
	})
	get("/photo-jobs/{id}", func(r *http.Request) (any, error) { return s.guide.PhotoJob(r.Context(), id(r), page(r)) })
	// began gives the worker its job, and the answer a moment later: a few
	// photos are done before the person looks up.
	began := func(r *http.Request, n int64) (any, error) {
		s.workPhotos()
		for wait := time.Now().Add(1500 * time.Millisecond); ; {
			out, err := s.guide.PhotoJob(r.Context(), n, 1)
			if err != nil {
				return nil, err
			}
			st := out["job"].(guide.Row)["status"]
			if st != "queued" && st != "running" || time.Now().After(wait) {
				return out, nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	do(false, "/photo-jobs", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		expect, _ := in["expect"].(float64)
		c := choice(in)
		if c.List != nil && c.List.Hotel == 0 && c.List.State == "" && c.List.Permission == 0 && str(in, "action") != "reject" && !a.may("all") {
			return nil, guide.Problem("only a super administrator publishes or hides photos of the whole country at once. Choose a hotel or a state")
		}
		n, err := s.guide.StartPhotoJob(r.Context(), a.Email, str(in, "action"), str(in, "what"), c, int(expect))
		if err != nil {
			return nil, err
		}
		return began(r, n)
	})
	do(false, "/photo-jobs/{id}/undo", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		size, err := s.guide.JobSize(r.Context(), id(r))
		if err != nil {
			return nil, err
		}
		if size > 1000 && !a.may("all") {
			return nil, guide.Problem("only a super administrator undoes a job of more than 1,000 photos")
		}
		n, err := s.guide.UndoPhotoJob(r.Context(), a.Email, id(r))
		if err != nil {
			return nil, err
		}
		return began(r, n)
	})
	m.HandleFunc("GET /admin/api/guide/photo-jobs/{id}/record.csv", s.reviewerAuth(func(w http.ResponseWriter, r *http.Request, a Admin) {
		w.Header().Set("Cache-Control", "no-store")
		if _, err := s.guide.PhotoJob(r.Context(), id(r), 1); err != nil {
			s.guideErr(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Write([]byte("\ufeff"))
		out := csv.NewWriter(w)
		out.Write([]string{"Job", "Photo", "Hotel ID", "Hotel", "Before", "After", "Permission record", "When", "Who"})
		err := s.guide.EachJobPhoto(r.Context(), id(r), func(x guide.Row) error {
			line := []string{r.PathValue("id")}
			for _, k := range []string{"image_id", "hotel_id", "hotel", "was", "now", "permission_id", "at", "who"} {
				line = append(line, safeCell(fmt.Sprint(x[k])))
			}
			return out.Write(line)
		})
		out.Flush()
		if err != nil {
			s.log.Error("photo job file", "err", err)
		}
	}))
	do(false, "/photo-jobs/{id}/stop", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		defer s.workPhotos() // one that only waits is stopped by the worker too
		return nil, s.guide.StopPhotoJob(r.Context(), a.Email, id(r))
	})
	do(false, "/photo-jobs/{id}/resume", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		defer s.workPhotos()
		return nil, s.guide.ResumePhotoJob(r.Context(), a.Email, id(r))
	})
}

// photoSpace is the room the photos take, counted at most every ten minutes,
// and the room that is left.
func (s *Server) photoSpace(ctx context.Context) (any, error) {
	s.spaceMu.Lock()
	defer s.spaceMu.Unlock()
	if s.spaceKept == nil || time.Since(s.spaceAt) > 10*time.Minute {
		out := map[string]any{}
		for k, dir := range map[string]string{"originals": "guide/originals", "photos": "guide/photos"} {
			n, files, err := weigh(ctx, filepath.Join(s.cfg.DataDir, dir))
			if err != nil {
				return nil, err
			}
			out[k], out[k+"_files"] = n, files
		}
		if free, ok := disk.Free(s.cfg.DataDir); ok {
			out["free"] = free
		}
		s.spaceKept, s.spaceAt = out, time.Now()
	}
	return s.spaceKept, nil
}

// photoAsk reads the filters of the photo list, from an address or from JSON.
func photoAsk(q map[string]any) guide.PhotoAsk {
	num := func(k string) int64 { n, _ := strconv.ParseInt(fmt.Sprint(q[k]), 10, 64); return n }
	return guide.PhotoAsk{Status: str(q, "status"), State: str(q, "state"), City: str(q, "city"), Category: str(q, "category"), Only: str(q, "only"), Show: str(q, "show"),
		Q: clip(str(q, "q"), 100), Hotel: num("hotel"), Permission: num("permission"), Import: num("import")}
}

func readPermission(w http.ResponseWriter, r *http.Request) (p guide.Permission, err error) {
	r.Body = http.MaxBytesReader(w, r.Body, 5<<20+256<<10)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return p, guide.Problem("the document is too large. Send a PDF, JPG or PNG of up to 5 MB")
	}
	defer r.MultipartForm.RemoveAll()
	v := r.PostFormValue
	if v("seen") != "yes" {
		return p, guide.Problem("tick that you have seen the permission yourself")
	}
	p = guide.Permission{Scope: v("scope"), Giver: v("giver"), How: v("how"), GivenOn: v("given_on"), Details: v("details")}
	p.Import, _ = strconv.ParseInt(v("import"), 10, 64)
	for k, to := range map[string]*[]int64{"hotels": &p.Hotels, "photos": &p.Photos} {
		if v(k) != "" && json.Unmarshal([]byte(v(k)), to) != nil {
			return p, guide.Problem("choose the hotels or photos again")
		}
	}
	f, head, err := r.FormFile("document")
	if err == http.ErrMissingFile {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	defer f.Close()
	p.FileName = head.Filename
	p.File, err = io.ReadAll(f)
	return p, err
}

// workPhotos does the waiting photo jobs in the background. There is one
// worker, only while there is work, and nothing runs when there is none.
func (s *Server) workPhotos() {
	s.photoMu.Lock()
	defer s.photoMu.Unlock()
	s.photoAsked = true
	if s.photoBusy {
		return
	}
	s.photoBusy = true
	s.photoDone.Add(1)
	go func() {
		defer s.photoDone.Done()
		for {
			s.photoMu.Lock()
			if !s.photoAsked || s.life.Err() != nil {
				s.photoBusy = false
				s.photoMu.Unlock()
				return
			}
			s.photoAsked = false
			s.photoMu.Unlock()
			if err := s.guide.WorkPhotos(s.life); err != nil && s.life.Err() == nil {
				s.log.Error("photo jobs", "err", err)
			}
		}
	}()
}

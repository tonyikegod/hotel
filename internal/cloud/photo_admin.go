package cloud

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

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
		return s.guide.Permissions(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("ended") != "", page(r), 20)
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
	do(false, "/photo-check", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		return s.guide.Check(r.Context(), choice(in))
	})
	get("/photo-jobs", func(r *http.Request) (any, error) { return s.guide.PhotoJobs(r.Context(), page(r), 15) })
	get("/photo-jobs/{id}", func(r *http.Request) (any, error) { return s.guide.PhotoJob(r.Context(), id(r), page(r)) })
	do(false, "/photo-jobs", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		expect, _ := in["expect"].(float64)
		n, err := s.guide.StartPhotoJob(r.Context(), a.Email, str(in, "action"), str(in, "what"), choice(in), int(expect))
		if err != nil {
			return nil, err
		}
		s.workPhotos()
		// A few photos are done before the person looks up; say so at once.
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
	})
	do(false, "/photo-jobs/{id}/stop", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		defer s.workPhotos() // one that only waits is stopped by the worker too
		return nil, s.guide.StopPhotoJob(r.Context(), a.Email, id(r))
	})
	do(false, "/photo-jobs/{id}/resume", func(r *http.Request, a Admin, in map[string]any) (any, error) {
		defer s.workPhotos()
		return nil, s.guide.ResumePhotoJob(r.Context(), a.Email, id(r))
	})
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

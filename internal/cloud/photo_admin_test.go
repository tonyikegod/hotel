package cloud

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// permissionForm is what the console sends with a document.
func permissionForm(fields map[string]string, doc []byte) ([]byte, string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	if doc != nil {
		f, _ := w.CreateFormFile("document", "letter.pdf")
		f.Write(doc)
	}
	w.Close()
	return b.Bytes(), w.FormDataContentType()
}

func TestPhotoCentre(t *testing.T) {
	s, _ := guideServer(t)
	boss, rev, money := admin(t, s, "boss@x.example", "super"), admin(t, s, "rev@x.example", "reviewer"), admin(t, s, "fin@x.example", "finance")
	var hotel int64
	var name string
	if err := s.guide.DB.QueryRow(`SELECT id,name FROM hotels WHERE lifecycle='published' AND thin<15 AND id NOT IN (SELECT a FROM duplicates WHERE status='open' UNION SELECT b FROM duplicates WHERE status='open') LIMIT 1`).Scan(&hotel, &name); err != nil {
		t.Fatal(err)
	}
	s.guide.DB.Exec(`DELETE FROM images`)
	s.guide.DB.Exec(`INSERT INTO imports(id,kind,file,dry,status,asked_by,created_at) VALUES(90,'images','x',0,'done','a','x')`)
	var shas []string
	for i := 1; i <= 3; i++ {
		sha := fmt.Sprintf("%064x", i)
		shas = append(shas, sha)
		for _, end := range []string{"-400.jpg", "-800.jpg"} {
			os.WriteFile(filepath.Join(s.guide.Dir, "photos", sha+end), []byte("\xff\xd8\xff jpg"), 0o644)
		}
		if _, err := s.guide.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,room,width,height,bytes,import_id,created_at) VALUES(?,?,?,'x','Deluxe Room',800,600,3,90,'x')`, i, hotel, sha); err != nil {
			t.Fatal(err)
		}
	}
	shown := func(sha string) int { return send(s, "GET", "/directory/photo/"+sha+"-400.jpg", nil).Code }
	job := func(tok string, in map[string]any) (int, map[string]any) {
		code, r := call(s, tok, "POST", "/guide/photo-jobs", in)
		j, _ := r["job"].(map[string]any)
		return code, j
	}
	ids := []any{1, 2, 3}
	if code, _ := job(rev, map[string]any{"ids": ids, "action": "approve", "expect": 3}); code != 400 || shown(shas[0]) != 404 {
		t.Fatal("no permission, so nothing is approved or shown", code)
	}
	form := map[string]string{"scope": "photos", "photos": "[1,2]", "giver": "Ada Obi, owner", "how": "letter", "given_on": "2026-12-01", "details": "All photos, the original is in the office"}
	post := func(tok, path string) int {
		b, kind := permissionForm(form, []byte("%PDF-1.4 letter"))
		return send(s, "POST", "/admin/api/guide/permissions"+path, b, "Content-Type", kind, "Authorization", tok).Code
	}
	if post(rev, "") != 400 {
		t.Error("the person must say they saw it")
	}
	form["seen"] = "yes"
	if post("", "") != 401 || post(money, "") != 403 || post(rev, "/import") != 403 || post(rev, "") != 200 {
		t.Error("who may write a permission down")
	}
	form["scope"], form["import"] = "import", "90"
	if post(rev, "") != 400 {
		t.Error("a reviewer may not cover a whole import by the other door")
	}
	if w := send(s, "GET", "/admin/api/guide/permissions/1/file", nil, "Authorization", money); w.Code != 403 {
		t.Error("the document is private", w.Code)
	}
	if w := send(s, "GET", "/admin/api/guide/permissions/1/file", nil, "Authorization", rev); w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(w.Body.String(), "%PDF") {
		t.Error("the document", w.Code, w.Header())
	}
	_, v := call(s, rev, "POST", "/guide/photo-check", map[string]any{"ids": ids})
	if v["chosen"] != 3.0 || v["eligible"] != 2.0 || v["blocked"].(map[string]any)["permission"] != 1.0 {
		t.Error(v)
	}
	code, j := job(rev, map[string]any{"ids": ids, "action": "approve", "expect": 2, "what": "3 ticked photos"})
	if code != 200 || j["status"] != "done" || j["ok"] != 2.0 || j["skipped"] != 1.0 {
		t.Fatal(code, j)
	}
	if shown(shas[0]) != 200 || shown(shas[1]) != 200 || shown(shas[2]) != 404 {
		t.Error("the approved ones show and the other stays private")
	}
	url := ""
	list, _ := s.guide.Links(context.Background(), 0)
	for _, l := range list {
		if l.ID == hotel {
			url = l.URL
		}
	}
	page := send(s, "GET", url, nil).Body.String()
	if !strings.Contains(page, shas[0]+"-400.jpg") || !strings.Contains(page, `alt="Deluxe Room at `+name) || strings.Contains(page, shas[2]) || !strings.Contains(page, `og:image" content="https://ghms.ng/directory/photo/`+shas[0]) {
		t.Error("the hotel's page shows its approved photos, described")
	}
	if m := send(s, "GET", "/sitemap-directory/0.xml", nil).Body.String(); strings.Count(m, "<image:image>") != 2 || strings.Contains(m, shas[2]) {
		t.Error("the site map lists the approved photos")
	}
	if _, n := call(s, rev, "GET", "/guide/photo-counts", nil); n["total"] != 3.0 || n["approved"] != 2.0 || n["public"] != 2.0 || n["hotels_cover"] != 1.0 {
		t.Error(n)
	}
	// Taken back.
	if code, r := call(s, rev, "POST", "/guide/permissions/1/end", map[string]any{"why": "The owner asked"}); code != 200 || r["hidden"] != 2.0 || shown(shas[0]) != 404 {
		t.Error(code, r)
	}
	if strings.Contains(send(s, "GET", url, nil).Body.String(), shas[0]) {
		t.Error("the page must drop them at once")
	}
	_ = boss
}

// The worker is there while there is work, takes jobs that arrive meanwhile,
// and goes on after a restart.
func TestPhotoWorkerGoesOnAfterRestart(t *testing.T) {
	s, _ := guideServer(t)
	s.guide.DB.Exec(`DELETE FROM images`)
	s.guide.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,width,height,bytes,import_id,created_at) SELECT 1,id,'a','x',1,1,1,1,'x' FROM hotels LIMIT 1`)
	s.guide.DB.Exec(`INSERT INTO photo_jobs(id,action,status,total,created_by,created_at) VALUES(1,'reject','running',1,'a','x')`)
	s.guide.DB.Exec(`INSERT INTO photo_job_items(job_id,image_id) VALUES(1,1)`)
	for range 5 {
		s.workPhotos()
	}
	var st string
	for range 100 {
		s.guide.DB.QueryRow(`SELECT status FROM photo_jobs`).Scan(&st)
		if st == "done" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.photoDone.Wait()
	if st != "done" || s.photoBusy {
		t.Error("the job that was cut off must be finished:", st)
	}
	if w := send(s, "POST", "/admin/api/guide/photos", []byte(`{"ids":[1],"approve":true}`)); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Error("the old way to approve is gone", w.Code)
	}
}

func TestPublishingTheWholeCountry(t *testing.T) {
	s, _ := guideServer(t)
	boss, rev := admin(t, s, "boss@x.example", "super"), admin(t, s, "rev@x.example", "reviewer")
	s.guide.DB.Exec(`DELETE FROM images`)
	s.guide.DB.Exec(`INSERT INTO imports(id,kind,file,dry,status,asked_by,created_at) VALUES(90,'images','x',0,'done','a','x')`)
	s.guide.DB.Exec(`UPDATE duplicates SET status='different'`)
	for i := 1; i <= 4; i++ {
		sha := fmt.Sprintf("%064x", i)
		for _, end := range []string{"-400.jpg", "-800.jpg"} {
			os.WriteFile(filepath.Join(s.guide.Dir, "photos", sha+end), []byte("\xff\xd8\xff jpg"), 0o644)
		}
		s.guide.DB.Exec(`INSERT INTO images(id,hotel_id,sha256,original,room,width,height,bytes,import_id,created_at) VALUES(?,1,?,'x',?,800,600,3,90,'x')`, i, sha, []string{"Deluxe Room", "Front view", "Swimming pool", "Bar"}[i-1])
	}
	form := map[string]string{"scope": "import", "import": "90", "giver": "Ada Obi, owner", "how": "contract", "given_on": "2026-12-01", "details": "All photos, the original is in the office", "seen": "yes"}
	b, kind := permissionForm(form, []byte("%PDF-1.4 contract"))
	if w := send(s, "POST", "/admin/api/guide/permissions/import", b, "Content-Type", kind, "Authorization", boss); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	all := map[string]any{"list": map[string]any{"status": "staged", "only": "ready"}, "action": "approve", "expect": 4}
	if code, _ := call(s, rev, "POST", "/guide/photo-jobs", all); code != 400 {
		t.Error("a reviewer published the whole country", code)
	}
	code, r := call(s, boss, "POST", "/guide/photo-jobs", all)
	if j, _ := r["job"].(map[string]any); code != 200 || j["status"] != "done" || j["ok"] != 4.0 || j["hotels"] != 1.0 {
		t.Fatal(code, r)
	}
	h, err := s.guide.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	second := fmt.Sprintf("%064x", 2)
	page := get(s, h.URL).Body.String()
	for _, want := range []string{"View all 4 photos", `data-groups="Outside,Rooms,Facilities"`, `og:image" content="https://ghms.ng/directory/photo/` + second + "-800.jpg", `"@type":"Hotel"`, "You can’t book this hotel online yet"} {
		if !strings.Contains(page, want) {
			t.Errorf("the hotel's page lacks %q", want)
		}
	}
	for _, not := range []string{"Book now", "aggregateRating", "priceRange"} {
		if strings.Contains(page, not) {
			t.Errorf("a listing that hasn't joined must not have %q", not)
		}
	}
	if b := get(s, "/directory/"+h.State).Body.String(); !strings.Contains(b, second+"-400.jpg") {
		t.Error("the state's list lacks the cover")
	}
	if b := get(s, "/api/directory/covers?ids=1,2,x").Body.String(); !strings.Contains(b, second) || strings.Contains(b, `"2"`) {
		t.Error("saved lists:", b)
	}
	maps := func() string {
		out := ""
		for i := 0; i < 2; i++ {
			out += get(s, fmt.Sprintf("/sitemap-directory/%d.xml", i)).Body.String()
		}
		return out
	}
	if !strings.Contains(maps(), second) {
		t.Error("the picture site map lacks the photo")
	}
	if code, _ := call(s, boss, "GET", "/guide/photo-space", nil); code != 200 {
		t.Error(code)
	}
	if w := send(s, "GET", "/admin/api/guide/photo-jobs/1/record.csv", nil, "Authorization", rev); w.Code != 200 || strings.Count(w.Body.String(), "staged,approved,1,") != 4 || !strings.Contains(w.Body.String(), "boss@x.example") {
		t.Error("the record of the job:", w.Code, w.Body)
	}
	code, r = call(s, rev, "POST", "/guide/photo-jobs/1/undo", map[string]any{})
	if code != 200 {
		t.Fatal(code, r)
	}
	if b := get(s, h.URL).Body.String(); strings.Contains(b, second) || strings.Contains(maps(), second) || send(s, "GET", "/directory/photo/"+second+"-400.jpg", nil).Code != 404 || get(s, "/api/directory/covers?ids=1").Body.String() != "{}\n" {
		t.Error("after the undo a photo is still public somewhere")
	}
}

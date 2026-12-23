package e2e

import (
	"net/http"
	"strings"
	"testing"
)

// T127: the owner says what each photo of the hotel shows; the page puts
// the frontage first and captions each one.
func TestPhotoLabels(t *testing.T) {
	ts, _ := startCloud(t)
	signup(t, ts.URL, "labelled", "cloud")
	o := ownerLogin(t, ts.URL, "labelled")
	var ids []string
	for i := 0; i < 2; i++ {
		_, v := uploadPhoto(t, o, "kind=hotel", phonePhoto(900, 600, false))
		list := v["hotel_photos"].([]any)
		ids = append(ids, jsonID(list[len(list)-1].(map[string]any)))
	}
	o.must("POST", "/owner/api/photos/"+ids[0]+"/label", map[string]any{"label": "pool"})
	v := o.must("POST", "/owner/api/photos/"+ids[1]+"/label", map[string]any{"label": "frontage"})
	if code, _ := o.call("POST", "/owner/api/photos/"+ids[1]+"/label", map[string]any{"label": "kitchen-sink"}); code != http.StatusBadRequest {
		t.Fatalf("an unknown label: %d", code)
	}
	if hp := v["hotel_photos"].([]any); hp[1].(map[string]any)["label"] != "frontage" {
		t.Fatalf("labels not saved: %v", hp)
	}
	page := getPage(t, ts.URL+"/h/labelled/")
	front, pool := strings.Index(page, `alt="Frontage, photo 1 of 2"`), strings.Index(page, `alt="Pool, photo 2 of 2"`)
	if front < 0 || pool < 0 || front > pool {
		t.Fatalf("the frontage should come first, captioned (frontage at %d, pool at %d)", front, pool)
	}
	signup(t, ts.URL, "other", "cloud")
	if code, _ := ownerLogin(t, ts.URL, "other").call("POST", "/owner/api/photos/"+ids[0]+"/label", map[string]any{"label": "bar"}); code != http.StatusNotFound {
		t.Fatalf("another hotel labelled this one's photo: %d", code)
	}
}

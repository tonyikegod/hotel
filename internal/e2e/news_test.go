package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// T125: a hotel's posts show as news on its page; an urgent one ("We are
// closed") also shows in the banner; a post may carry a photo, which goes
// with it when the post is deleted.
func TestHotelNews(t *testing.T) {
	data := t.TempDir()
	ts, _, _ := startCloudAt(t, data, "")
	signup(t, ts.URL, "newsy", "cloud")
	o := ownerLogin(t, ts.URL, "newsy")
	offer := o.must("POST", "/owner/api/announcements", map[string]any{"title": "Weekend offer", "body": "Two nights for the price of one.", "kind": "offer"})
	o.must("POST", "/owner/api/announcements", map[string]any{"title": "We are closed on 25 December", "kind": "notice", "urgent": true, "show_until": "2099-12-25"})
	if code, _ := o.call("POST", "/owner/api/announcements", map[string]any{"title": "X", "kind": "gossip"}); code != http.StatusBadRequest {
		t.Fatalf("an unknown kind: %d", code)
	}
	if res, body := send(t, "POST", o.base+"/owner/api/announcements/"+jsonID(offer)+"/photo", "", o.token, "", phonePhoto(1200, 800, false)); res.StatusCode != http.StatusOK {
		t.Fatalf("post photo: %d %s", res.StatusCode, body)
	}
	list := o.must("GET", "/owner/api/announcements", nil)["announcements"].([]any)
	var photo string
	for _, x := range list {
		if m := x.(map[string]any); m["title"] == "Weekend offer" {
			photo = m["photo"].(string)
		}
	}
	if photo == "" {
		t.Fatal("the post's photo isn't recorded")
	}
	page := getPage(t, ts.URL+"/h/newsy/")
	for _, want := range []string{"News from the hotel", `class="tag k-offer">Offer`, "Weekend offer", "media/" + photo + "-800.jpg",
		`class="hp-alert" role="status"><b>We are closed on 25 December</b>`, `class="post urgent"`} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	matches, _ := filepath.Glob(filepath.Join(data, "media", "*", photo+"-*.jpg"))
	if len(matches) != 3 {
		t.Fatalf("%d files for the post's photo, want 3", len(matches))
	}
	o.must("DELETE", "/owner/api/announcements/"+jsonID(offer), nil)
	for _, f := range matches {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("%s kept after the post was deleted", f)
		}
	}
}

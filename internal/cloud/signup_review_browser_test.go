//go:build uicheck

package cloud

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestSignupReviewBrowser exercises the real embedded wizard and stylesheet
// without creating a hotel, sending a verification code or using real photos.
func TestSignupReviewBrowser(t *testing.T) {
	static := http.FileServerFS(platform)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/signup":
			n, err := strconv.Atoi(r.URL.Query().Get("photos"))
			if err != nil || n < 0 || n > signupPhotoMax {
				http.Error(w, "invalid fixture", http.StatusBadRequest)
				return
			}
			photos := make([]string, n)
			for i := range photos {
				photos[i] = fmt.Sprintf("fixture-%d", i+1)
			}
			d := draft{
				Name:    strings.Repeat("ExampleHotel", 8),
				Slug:    strings.Repeat("sample", 8),
				Owner:   "Example Owner",
				Email:   strings.Repeat("long", 15) + "@example.invalid",
				Mode:    "offline",
				Address: strings.Repeat("LongStreet", 20),
				Area:    "Example Area",
				City:    "Example City",
				State:   "Lagos",
				PhoneOK: true,
				EmailOK: true,
			}
			var page bytes.Buffer
			if err := platformPages.ExecuteTemplate(&page, "wizard.html", map[string]any{
				"Path": "/signup", "Title": "Hotel account", "Step": "review",
				"Num": stepNum("review"), "Steps": len(signupSteps), "StepName": stepName("review"),
				"Rail": signupRail("review"), "D": d, "Photos": photos, "Phone": "+2348000000000",
				"Lat": "6.123456", "Lng": "3.123456",
			}); err != nil {
				t.Errorf("render wizard: %v", err)
				http.Error(w, "template failed", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(page.Bytes())
		case r.URL.Path == "/signup/photo":
			w.Header().Set("Content-Type", "image/svg+xml")
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="100"><rect width="160" height="100" fill="#dbeafe"/></svg>`)
		case strings.HasPrefix(r.URL.Path, asset("")):
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/platform_web/" + strings.TrimPrefix(r.URL.Path, asset(""))
			static.ServeHTTP(w, r2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "python3", "../../tools/uicheck/signup_review.py", ts.URL)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("signup review layout: %v\n%s", err, output)
	}
}

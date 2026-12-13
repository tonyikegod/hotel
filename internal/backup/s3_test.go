package backup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// AWS's published Signature Version 4 examples for S3 ("Examples:
// Signature Calculations"), with their example credentials.
var awsExample = &S3{
	Region:    "us-east-1",
	AccessKey: "AKIAIOSFODNN7EXAMPLE",
	SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
	Now:       func() time.Time { return time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC) },
}

func signature(auth string) string {
	_, sig, _ := strings.Cut(auth, "Signature=")
	return sig
}

func TestSigV4MatchesAWSExampleGet(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	empty := sha256.Sum256(nil)
	awsExample.sign(req, hex.EncodeToString(empty[:]))
	auth := req.Header.Get("Authorization")
	if want := "f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"; signature(auth) != want {
		t.Fatalf("signature %s, want %s\n%s", signature(auth), want, auth)
	}
	if !strings.Contains(auth, "Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request") ||
		!strings.Contains(auth, "SignedHeaders=host;range;x-amz-content-sha256;x-amz-date") {
		t.Fatalf("authorization header %s", auth)
	}
}

func TestSigV4MatchesAWSExamplePut(t *testing.T) {
	body := "Welcome to Amazon S3."
	req, _ := http.NewRequest("PUT", "https://examplebucket.s3.amazonaws.com/"+uriEncode("test$file.text", false), strings.NewReader(body))
	req.Header.Set("Date", "Fri, 24 May 2013 00:00:00 GMT")
	req.Header.Set("x-amz-storage-class", "REDUCED_REDUNDANCY")
	sum := sha256.Sum256([]byte(body))
	awsExample.sign(req, hex.EncodeToString(sum[:]))
	if want := "98ad721746da40c64f1a55b78f14c238d841ea1380cd77a1b5971af0ece108bd"; signature(req.Header.Get("Authorization")) != want {
		t.Fatalf("signature %s, want %s", signature(req.Header.Get("Authorization")), want)
	}
}

// fakeS3 accepts PUTs and records what arrived.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	fail    string // key to reject
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	sum := sha256.Sum256(body)
	switch {
	case r.Method != http.MethodPut:
		w.WriteHeader(http.StatusMethodNotAllowed)
	case !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AK/"):
		w.WriteHeader(http.StatusForbidden)
	case r.Header.Get("x-amz-content-sha256") != hex.EncodeToString(sum[:]):
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, "<Error><Code>XAmzContentSHA256Mismatch</Code><Message>hash</Message></Error>")
	case r.URL.Path == f.fail:
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<Error><Code>AccessDenied</Code><Message>Access Denied</Message></Error>")
	default:
		f.mu.Lock()
		f.objects[r.URL.Path] = body
		f.mu.Unlock()
	}
}

func TestUploadDirToS3(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}, fail: "/bucket/hms/2026-12-12/tenants/2.db"}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	day := filepath.Join(t.TempDir(), "2026-12-12")
	os.MkdirAll(filepath.Join(day, "tenants"), 0o700)
	os.WriteFile(filepath.Join(day, "control.db"), []byte("control"), 0o600)
	os.WriteFile(filepath.Join(day, "tenants", "1.db"), []byte("hotel one"), 0o600)
	os.WriteFile(filepath.Join(day, "tenants", "2.db"), []byte("hotel two"), 0o600)

	s := &S3{Endpoint: srv.URL, Bucket: "bucket", Prefix: "/hms/", AccessKey: "AK", SecretKey: "SK"}
	n, err := s.UploadDir(context.Background(), day)
	if n != 2 || err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("uploaded %d, err %v", n, err)
	}
	if string(fake.objects["/bucket/hms/2026-12-12/control.db"]) != "control" ||
		string(fake.objects["/bucket/hms/2026-12-12/tenants/1.db"]) != "hotel one" {
		t.Fatalf("objects: %v", fake.objects)
	}
}

func TestS3RefusesPlainHTTP(t *testing.T) {
	s := &S3{Endpoint: "http://s3.example.com", Bucket: "b", AccessKey: "a", SecretKey: "s"}
	if _, err := s.objectURL("x"); err == nil {
		t.Fatal("backups (which hold secrets) must not go over plain http")
	}
}

func TestNightlyUploadsAfterBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "hotel.db")
	newHotelDB(t, src)
	var uploaded []string
	j := &Job{Dir: filepath.Join(dir, "b"),
		Sources: func() ([]Source, error) { return []Source{{Path: src, Name: "hotel.db"}}, nil },
		After: func(ctx context.Context, r Result) error {
			uploaded = append(uploaded, r.Dir)
			return io.ErrUnexpectedEOF
		}}
	res, err := j.Nightly(ctx)
	if err != nil {
		t.Fatal(err) // an upload failure does not fail the local backup
	}
	if len(uploaded) != 1 || uploaded[0] != res.Dir {
		t.Fatalf("uploaded %v", uploaded)
	}
	if st := j.Status(); st.UploadError == "" || st.LastError != "" {
		t.Fatalf("status %+v", st)
	}
	// "Back up now" to a USB folder is not uploaded.
	if _, err := j.Into(ctx, filepath.Join(dir, "usb")); err != nil || len(uploaded) != 1 {
		t.Fatalf("Into uploaded: %v %v", uploaded, err)
	}
}

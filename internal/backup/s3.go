package backup

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// S3 uploads backups to S3-compatible storage (AWS S3, Cloudflare R2,
// Backblaze B2, Wasabi, MinIO...). It signs requests with AWS Signature
// Version 4 using only the standard library (rule 12: no AWS SDK).
//
// It is used only on the VPS: hotel PCs never call outside services
// (rule 1).
type S3 struct {
	// Endpoint is the service URL without the bucket, for example
	// https://s3.eu-west-1.amazonaws.com or https://<account>.r2.cloudflarestorage.com.
	Endpoint string
	Region   string // e.g. eu-west-1; "auto" for R2; default us-east-1
	Bucket   string
	Prefix   string // optional folder inside the bucket, e.g. "hms"
	// AccessKey and SecretKey are never logged.
	AccessKey string
	SecretKey string
	Client    *http.Client
	Now       func() time.Time
}

// Put uploads the file at path to key. The body is hashed first (one read)
// and then streamed, so large hotel files never sit in memory.
func (s *S3) Put(ctx context.Context, key, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	u, err := s.objectURL(key)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, f)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	s.sign(req, hex.EncodeToString(h.Sum(nil)))
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload %s: %w", key, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("upload %s: %s: %s", key, resp.Status, strings.TrimSpace(s3Error(body)))
	}
	return nil
}

// UploadDir uploads every file under dir to Prefix/<base of dir>/..., for
// example hms/2026-12-12/tenants/12.db. It keeps going after a failure and
// reports how many files failed.
func (s *S3) UploadDir(ctx context.Context, dir string) (int, error) {
	day := filepath.Base(dir)
	var files []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	var failed []string
	n := 0
	for _, p := range files {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		rel, _ := filepath.Rel(dir, p)
		key := strings.Trim(s.Prefix, "/")
		if key != "" {
			key += "/"
		}
		key += day + "/" + filepath.ToSlash(rel)
		if err := s.Put(ctx, key, p); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		n++
	}
	if len(failed) > 0 {
		return n, fmt.Errorf("%d of %d files not uploaded: %s", len(failed), len(files), strings.Join(failed, "; "))
	}
	return n, nil
}

// UploadNew uploads the files under dir that are not listed in doneFile to
// Prefix/<folder>/..., and adds each one uploaded to doneFile, so a file
// that failed tonight is tried again tomorrow and one already sent is never
// sent twice. It is for files that never change, like the photo copy.
func (s *S3) UploadNew(ctx context.Context, dir, folder, doneFile string) (int, error) {
	done := map[string]bool{}
	if b, err := os.ReadFile(doneFile); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if l != "" {
				done[l] = true
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}
	var todo []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && p == dir {
			return filepath.SkipDir
		}
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && !strings.HasSuffix(p, ".tmp") {
			rel, _ := filepath.Rel(dir, p)
			if rel = filepath.ToSlash(rel); !done[rel] {
				todo = append(todo, rel)
			}
		}
		return nil
	})
	if err != nil || len(todo) == 0 {
		return 0, err
	}
	log, err := os.OpenFile(doneFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, filePerm)
	if err != nil {
		return 0, err
	}
	defer log.Close()
	key := strings.Trim(s.Prefix, "/")
	if key != "" {
		key += "/"
	}
	key += folder + "/"
	var failed []string
	n := 0
	for _, rel := range todo {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if err := s.Put(ctx, key+rel, filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
			failed = append(failed, err.Error())
			continue
		}
		if _, err := log.WriteString(rel + "\n"); err != nil {
			return n, err
		}
		n++
	}
	if len(failed) > 0 {
		return n, fmt.Errorf("%d of %d files not uploaded: %s", len(failed), len(todo), strings.Join(failed, "; "))
	}
	return n, nil
}

func (s *S3) objectURL(key string) (string, error) {
	if s.Bucket == "" || s.AccessKey == "" || s.SecretKey == "" {
		return "", errors.New("S3 upload needs a bucket, access key and secret key")
	}
	base, err := url.Parse(strings.TrimRight(s.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return "", fmt.Errorf("bad S3 endpoint %q", s.Endpoint)
	}
	if base.Scheme != "https" && base.Hostname() != "127.0.0.1" && base.Hostname() != "localhost" {
		return "", errors.New("the S3 endpoint must use https: backups contain secrets")
	}
	// Path-style (endpoint/bucket/key) works on every S3-compatible service.
	return base.String() + "/" + uriEncode(s.Bucket, false) + "/" + uriEncode(key, false), nil
}

func s3Error(body []byte) string {
	// Pull <Code> and <Message> out of the XML without a parser.
	get := func(tag string) string {
		b := string(body)
		i := strings.Index(b, "<"+tag+">")
		j := strings.Index(b, "</"+tag+">")
		if i < 0 || j < i {
			return ""
		}
		return b[i+len(tag)+2 : j]
	}
	if c := get("Code"); c != "" {
		return c + " " + get("Message")
	}
	return string(body)
}

// sign adds AWS Signature Version 4 headers. Every header already on the
// request, plus host, is signed.
func (s *S3) sign(req *http.Request, payloadHash string) {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	t := now().UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	region := s.Region
	if region == "" {
		region = "us-east-1"
	}
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	headers := map[string]string{"host": req.URL.Host}
	for k, v := range req.Header {
		headers[strings.ToLower(k)] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + headers[k] + "\n")
	}
	signed := strings.Join(names, ";")

	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{
		req.Method, path, canonicalQuery(req.URL.Query()), canonHeaders.String(), signed, payloadHash,
	}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	sum := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sum[:])

	key := hmacSHA256([]byte("AWS4"+s.SecretKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, "s3")
	key = hmacSHA256(key, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(key, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+s.AccessKey+"/"+scope+
		", SignedHeaders="+signed+", Signature="+sig)
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, uriEncode(k, true)+"="+uriEncode(v, true))
		}
	}
	return strings.Join(parts, "&")
}

// uriEncode is SigV4's encoding: everything except A-Z a-z 0-9 - _ . ~ is
// percent-encoded; "/" is kept in object keys.
func uriEncode(s string, encodeSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		case c == '/' && !encodeSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

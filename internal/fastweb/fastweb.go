// Package fastweb sends files and answers with less data (T61).
//
//   - Files keeps a set of embedded files in memory, each with a fingerprint
//     (ETag) and, for text files, a gzip copy made once at start-up. A phone
//     that already has a file gets "304 Not Modified" with no body.
//   - Compress wraps a handler: JSON and HTML answers over about 1 KB are
//     gzipped when the browser accepts it, never twice (an answer that
//     already has a Content-Encoding, like the files above, passes through
//     untouched). Answers marked "no-cache" (rather than "no-store") get a
//     fingerprint too, so a repeated check that finds nothing new costs a
//     304 with no body.
//
// It uses the Go standard library only (compress/gzip), as AGENTS.md rule
// 12 requires.
package fastweb

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
)

// MinGzip is the smallest body worth compressing: below it the gzip header
// and the extra work cost more than they save.
const MinGzip = 1024

// compressible reports whether a Content-Type is text that gzip shrinks.
func compressible(ctype string) bool {
	ct, _, _ := strings.Cut(ctype, ";")
	ct = strings.TrimSpace(strings.ToLower(ct))
	switch ct {
	case "application/json", "application/javascript", "text/javascript", "application/manifest+json", "image/svg+xml":
		return true
	}
	return strings.HasPrefix(ct, "text/")
}

// AcceptsGzip reports whether the request says it can take a gzipped answer
// ("gzip" or "*" in Accept-Encoding, with a quality above zero).
func AcceptsGzip(r *http.Request) bool {
	ok := false
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		enc, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		enc = strings.ToLower(strings.TrimSpace(enc))
		if enc != "gzip" && enc != "*" {
			continue
		}
		q := 1.0
		if k, v, found := strings.Cut(strings.TrimSpace(params), "="); found && strings.TrimSpace(k) == "q" {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				q = f
			}
		}
		if enc == "gzip" {
			return q > 0
		}
		ok = q > 0
	}
	return ok
}

// Gzip compresses b at the best level; done once per file at start-up, so
// the extra CPU is spent once, not on every request.
// One writer is reused for every file: a new gzip writer at this level holds
// about a megabyte, and making one per file left tens of megabytes behind at
// start-up (measured on the VPS with cmd/hmsload, T61).
func Gzip(b []byte) []byte {
	var buf bytes.Buffer
	zw := bestPool.Get().(*gzip.Writer)
	zw.Reset(&buf)
	zw.Write(b)
	zw.Close()
	bestPool.Put(zw)
	return bytes.Clone(buf.Bytes())
}

// Files are compressed once, at the normal level: the strongest level saves
// only about 0.3 KB on the staff page but takes twice as long, and that time
// is spent on the first page open after every restart.
var bestPool = sync.Pool{New: func() any { zw, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression); return zw }}

// ETag is a strong fingerprint of b.
func ETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

// Matches reports whether the request's If-None-Match names etag, its gzip
// twin, or *.
func Matches(r *http.Request, etag string) bool {
	inm := r.Header.Get("If-None-Match")
	if inm == "" {
		return false
	}
	gz := gzipTag(etag)
	for _, t := range strings.Split(inm, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag || t == gz {
			return true
		}
	}
	return false
}

// gzipTag is the fingerprint of the gzipped copy: a different
// representation of the same content gets a different strong ETag.
func gzipTag(etag string) string { return strings.TrimSuffix(etag, `"`) + `-gz"` }

// File is one file held in memory.
type File struct {
	Name  string
	Type  string // Content-Type
	Body  []byte // nil when the file is read from src on demand
	GZ    []byte // nil when compressing doesn't pay
	src   fs.FS  // where Body is read from when it isn't kept
	ETag  string
	Short string // the first 10 characters of the fingerprint, for ?v= links
}

// NewFile prepares body for serving.
func NewFile(name string, body []byte) *File {
	ct := mime.TypeByExtension(path.Ext(name))
	switch path.Ext(name) {
	case ".js":
		ct = "text/javascript; charset=utf-8"
	case ".webmanifest":
		ct = "application/manifest+json"
	case ".woff2":
		ct = "font/woff2"
	case ".md":
		ct = "text/markdown; charset=utf-8"
	}
	if ct == "" {
		ct = http.DetectContentType(body)
	}
	f := &File{Name: name, Type: ct, Body: body, ETag: ETag(body)}
	f.Short = f.ETag[1:11]
	if len(body) >= MinGzip && compressible(ct) {
		if gz := Gzip(body); len(gz) < len(body)*9/10 {
			f.GZ = gz
		}
	}
	return f
}

// Serve sends f with its fingerprint: 304 when the browser already has it,
// the gzip copy when the browser takes gzip. cacheControl is the
// Cache-Control to send ("no-cache" for pages that must be checked each time,
// a max-age for the rest).
func (f *File) Serve(w http.ResponseWriter, r *http.Request, cacheControl string) {
	h := w.Header()
	h.Set("Content-Type", f.Type)
	if cacheControl != "" {
		h.Set("Cache-Control", cacheControl)
	}
	if f.GZ != nil {
		h.Add("Vary", "Accept-Encoding")
	}
	body, tag := f.Body, f.ETag
	if f.GZ != nil && AcceptsGzip(r) {
		body, tag = f.GZ, gzipTag(f.ETag)
		h.Set("Content-Encoding", "gzip")
	} else if body == nil && f.src != nil {
		body, _ = fs.ReadFile(f.src, f.Name) // a picture, or a browser that takes no gzip
	}
	h.Set("ETag", tag)
	if Matches(r, f.ETag) {
		h.Del("Content-Encoding")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
}

// Files serves a folder of embedded files. Each file is prepared (its
// fingerprint and gzip copy) the first time it is asked for, so a server
// spends nothing on files it never sends (rule 13: the VPS hardly ever sends
// the handbook's pictures, for example).
type Files struct {
	fsys  fs.FS
	files map[string]*lazyFile
	// CacheControl picks the Cache-Control for a file; nil means "no-cache".
	CacheControl func(name string, r *http.Request) string
}

type lazyFile struct {
	once sync.Once
	f    *File
}

// NewFiles lists every file in fsys; nothing is read until it is asked for.
// A folder's index.html is also served for the folder ("help/" →
// "help/index.html").
func NewFiles(fsys fs.FS) *Files {
	fl := &Files{fsys: fsys, files: map[string]*lazyFile{}}
	fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			fl.files[p] = &lazyFile{}
		}
		return nil
	})
	return fl
}

// NewFilesFrom shares other's files (prepared once for both) with its own
// CacheControl.
func NewFilesFrom(other *Files) *Files { return &Files{fsys: other.fsys, files: other.files} }

// Get returns a file by its name in the folder ("app.js", "help/index.html"),
// preparing it the first time.
func (fl *Files) Get(name string) *File {
	lf := fl.files[strings.TrimPrefix(name, "/")]
	if lf == nil {
		return nil
	}
	lf.once.Do(func() {
		if lf.f != nil { // added with Put
			return
		}
		b, err := fs.ReadFile(fl.fsys, name)
		if err != nil {
			lf.f = &File{Name: name, Type: "text/plain; charset=utf-8", ETag: ETag(nil)}
			return
		}
		f := NewFile(name, b)
		// Keep only what most requests need: the gzip copy of a text file,
		// the fingerprint of a picture. The plain file is read from the
		// program's own files when a browser can't take gzip, as before.
		f.Body, f.src = nil, fl.fsys
		lf.f = f
	})
	return lf.f
}

// Put replaces or adds a file, for pages rewritten at start-up.
func (fl *Files) Put(name string, body []byte) *File {
	f := NewFile(name, body)
	fl.files[name] = &lazyFile{f: f}
	return f
}

// Names lists every file.
func (fl *Files) Names() []string {
	out := make([]string, 0, len(fl.files))
	for n := range fl.files {
		out = append(out, n)
	}
	return out
}

func (fl *Files) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" || strings.HasSuffix(r.URL.Path, "/") {
		name = path.Join(name, "index.html")
	} else if strings.HasSuffix(name, "/index.html") || name == "index.html" {
		// like http.FileServer: /index.html → /
		http.Redirect(w, r, "./", http.StatusMovedPermanently)
		return
	}
	f := fl.Get(name)
	if f == nil {
		if fl.files[path.Join(name, "index.html")] != nil {
			http.Redirect(w, r, path.Base(name)+"/", http.StatusMovedPermanently)
			return
		}
		http.NotFound(w, r)
		return
	}
	cc := "no-cache"
	if fl.CacheControl != nil {
		cc = fl.CacheControl(name, r)
	}
	f.Serve(w, r, cc)
}

// Immutable is the Cache-Control for a file whose link carries its own
// fingerprint (?v=...): the link changes whenever the file does, so the
// browser can keep it for a year without asking.
const Immutable = "public, max-age=31536000, immutable"

// Versioned reports whether the request names the current version of f.
func Versioned(r *http.Request, f *File) bool {
	v := r.URL.Query().Get("v")
	return v != "" && v == f.Short
}

// gzipFast compresses an answer made for one request. The default level
// gets most of the saving for a fraction of the CPU of the best level, which
// matters on the VPS (rule 13) and on an old hotel PC.
func gzipFast(b []byte) []byte {
	var buf bytes.Buffer
	buf.Grow(len(b) / 4)
	zw := gzPool.Get().(*gzip.Writer)
	zw.Reset(&buf)
	zw.Write(b)
	zw.Close()
	gzPool.Put(zw)
	return buf.Bytes()
}

var gzPool = sync.Pool{New: func() any { zw, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed); return zw }}

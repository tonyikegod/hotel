package staffapi

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var zeroTime time.Time

// The app's own files (T87). They are inside the program, so each is read,
// compressed and given its fingerprint once. The page asks for its scripts
// and styles by that fingerprint (app.js?v=…): a browser keeps them for good,
// and an update can never mix a new page with last week's scripts.

type webFile struct {
	body, gz  []byte
	kind, tag string
}

var webFiles = sync.OnceValue(func() map[string]webFile {
	static, _ := fs.Sub(webFS, "web")
	out := map[string][]byte{}
	fs.WalkDir(static, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(static, name)
		if err != nil {
			return err
		}
		out[name] = b
		return nil
	})
	return pack(out)
})

// withoutNotes leaves out the lines of a script that are only a comment. They
// are for us, not for a phone on slow hotel Wi-Fi (T186). A line inside a
// `text over several lines` is never touched: such a script is left whole.
func withoutNotes(name string, b []byte) []byte {
	if path.Ext(name) == ".html" {
		return withoutIndent(b)
	}
	if path.Ext(name) != ".js" || strings.HasSuffix(name, ".min.js") {
		return b
	}
	var out bytes.Buffer
	ticks := 0
	for _, line := range bytes.SplitAfter(b, []byte("\n")) {
		if bytes.HasPrefix(bytes.TrimSpace(line), []byte("//")) {
			if ticks%2 != 0 {
				return b
			}
			continue
		}
		ticks += bytes.Count(line, []byte("`"))
		out.Write(line)
	}
	return out.Bytes()
}

var htmlNote = regexp.MustCompile(`(?s)<!--.*?-->`)

// withoutIndent leaves our notes and the spaces at the start of each line out
// of a page. The line break stays, so words never run together. A page that
// shows text as it is typed (pre, textarea) over several lines is left whole.
func withoutIndent(b []byte) []byte {
	for _, tag := range []string{"pre", "textarea"} {
		for _, part := range bytes.Split(b, []byte("<"+tag))[1:] {
			end := bytes.Index(part, []byte("</"+tag))
			if end < 0 || bytes.Contains(part[:end], []byte("\n")) {
				return b
			}
		}
	}
	var out bytes.Buffer
	for _, line := range bytes.SplitAfter(htmlNote.ReplaceAll(b, nil), []byte("\n")) {
		if line = bytes.TrimLeft(line, " \t"); len(bytes.TrimSpace(line)) > 0 {
			out.Write(line)
		}
	}
	return out.Bytes()
}

// pack gives each file its kind, fingerprint and compressed copy.
func pack(files map[string][]byte) map[string]webFile {
	names, out := make([]string, 0, len(files)), map[string]webFile{}
	for name, b := range files {
		names, out[name] = append(names, name), webFile{body: withoutNotes(name, b)}
	}
	sort.Strings(names)
	all := sha256.New()
	for _, name := range names {
		all.Write(files[name])
	}
	v := "?v=" + hex.EncodeToString(all.Sum(nil))[:12]
	page := regexp.MustCompile(`(src|href)="((?:assets/)?[a-z0-9_.]+\.(?:js|css))"`)
	quoted := regexp.MustCompile(`'([a-z0-9_.]+\.(?:js|css|html))'`)
	for name, f := range out {
		switch name {
		case "index.html":
			f.body = page.ReplaceAll(f.body, []byte(`$1="$2`+v+`"`))
		case "staff-sw.js":
			f.body = quoted.ReplaceAll(f.body, []byte(`'$1`+v+`'`))
			f.body = bytes.Replace(f.body, []byte("BUILD"), []byte(v[3:]), 1)
		}
		if f.kind = mime.TypeByExtension(path.Ext(name)); f.kind == "" {
			f.kind = http.DetectContentType(f.body)
		}
		switch path.Ext(name) {
		case ".js": // some Windows PCs call it text/plain, which browsers refuse
			f.kind = "text/javascript; charset=utf-8"
		case ".css":
			f.kind = "text/css; charset=utf-8"
		case ".svg":
			f.kind = "image/svg+xml"
		case ".webmanifest":
			f.kind = "application/manifest+json"
		case ".woff2":
			f.kind = "font/woff2"
		}
		sum := sha256.Sum256(f.body)
		f.tag = hex.EncodeToString(sum[:])[:16]
		if strings.HasPrefix(f.kind, "text/") || strings.HasSuffix(f.kind, "+xml") || strings.HasSuffix(f.kind, "+json") {
			var z bytes.Buffer
			w, _ := gzip.NewWriterLevel(&z, gzip.BestCompression)
			w.Write(f.body)
			w.Close()
			f.gz = z.Bytes()
		}
		out[name] = f
	}
	return out
}

// Assets serves the app's files. The owner dashboard uses the same styles,
// fonts and Alpine.js, so it looks the same.
func Assets() http.Handler { return serve(webFiles) }

// Bundle serves another page's files the same way: the admin console's. It
// may ask for assets/… here too, so a change to those changes its fingerprint.
func Bundle(files map[string][]byte) http.Handler {
	// Every shared file counts (T129: the dashboard keeps app.css for a
	// year too, so a new one must change the page's fingerprint).
	shared := webFiles()
	names := make([]string, 0, len(shared))
	for name := range shared {
		names = append(names, name)
	}
	sort.Strings(names)
	var tags []byte
	for _, name := range names {
		tags = append(tags, shared[name].tag...)
	}
	files["shared/assets"] = tags
	packed := pack(files)
	return serve(func() map[string]webFile { return packed })
}

func serve(files func() map[string]webFile) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		f, ok := files()[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		hd := w.Header()
		hd.Set("Content-Type", f.kind)
		hd.Set("Vary", "Accept-Encoding")
		switch {
		case r.URL.Query().Has("v"):
			hd.Set("Cache-Control", "public, max-age=31536000, immutable")
		case path.Ext(name) == ".woff2": // T129: fonts never change; a year
			hd.Set("Cache-Control", "public, max-age=31536000")
		case path.Ext(name) == ".png" || path.Ext(name) == ".webp":
			hd.Set("Cache-Control", "public, max-age=604800")
		default: // ask each time; an unchanged file answers in a few bytes
			hd.Set("Cache-Control", "no-cache")
		}
		body, tag := f.body, f.tag
		if f.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && r.Header.Get("Range") == "" {
			body, tag = f.gz, f.tag+"-gz"
			hd.Set("Content-Encoding", "gzip")
		}
		hd.Set("ETag", `"`+tag+`"`)
		http.ServeContent(w, r, "", zeroTime, bytes.NewReader(body))
	})
}

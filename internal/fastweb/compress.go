package fastweb

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
)

// Compress gzips text answers (JSON, HTML, CSS, JS, SVG) of MinGzip bytes or
// more when the browser accepts gzip, and gives answers marked "no-cache" a
// fingerprint so an unchanged answer costs a 304.
//
// It never compresses twice: an answer that already carries a
// Content-Encoding (the gzip copy of a file, a zip download) passes through
// as it is. Streamed answers (anything that isn't compressible text, or a
// handler that flushes) also pass through, so long polls and downloads are
// not held back.
func Compress(next http.Handler) http.Handler { return wrap(next, true) }

// Fingerprint is Compress without the gzip: answers marked "no-cache" get
// their fingerprint and 304, and nothing is compressed. The VPS uses it,
// because Caddy in front of it already compresses every answer; doing it
// here too would only cost the VPS memory and time (measured with
// cmd/hmsload, T61).
func Fingerprint(next http.Handler) http.Handler { return wrap(next, false) }

func wrap(next http.Handler, gz bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &writer{w: w, r: r, code: http.StatusOK, gz: gz}
		next.ServeHTTP(cw, r)
		cw.finish()
	})
}

type writer struct {
	w        http.ResponseWriter
	r        *http.Request
	gz       bool // compress, or only fingerprint
	code     int
	decided  bool // buffering or passing through has been chosen
	buffered bool
	wrote    bool // header written to w
	buf      bytes.Buffer
}

func (c *writer) Header() http.Header { return c.w.Header() }

func (c *writer) WriteHeader(code int) {
	if c.wrote || c.decided {
		return
	}
	c.code = code
}

// decide picks buffering (to compress or fingerprint) or passing through,
// once, when the first byte is written or the handler returns.
func (c *writer) decide() {
	if c.decided {
		return
	}
	c.decided = true
	h := c.w.Header()
	if c.code == http.StatusOK && h.Get("Content-Encoding") == "" && compressible(h.Get("Content-Type")) && c.r.Method != http.MethodHead &&
		(c.gz || revalidated(h)) {
		c.buffered = true
		return
	}
	c.w.WriteHeader(c.code)
	c.wrote = true
}

func (c *writer) Write(b []byte) (int, error) {
	c.decide()
	if c.buffered {
		return c.buf.Write(b)
	}
	return c.w.Write(b)
}

// Flush sends what is buffered as it is and passes the rest through: a
// handler that flushes is streaming, and must not wait for the end.
func (c *writer) Flush() {
	c.decide()
	if c.buffered {
		c.buffered = false
		c.w.WriteHeader(c.code)
		c.wrote = true
		c.w.Write(c.buf.Bytes())
		c.buf.Reset()
	}
	if f, ok := c.w.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the real writer.
func (c *writer) Unwrap() http.ResponseWriter { return c.w }

func (c *writer) finish() {
	c.decide()
	if !c.buffered {
		return
	}
	h := c.w.Header()
	body := c.buf.Bytes()
	if revalidated(h) && h.Get("ETag") == "" {
		tag := ETag(body)
		h.Set("ETag", tag)
		if Matches(c.r, tag) {
			c.w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if c.gz && len(body) >= MinGzip {
		h.Add("Vary", "Accept-Encoding")
		if AcceptsGzip(c.r) {
			body = gzipFast(body)
			h.Set("Content-Encoding", "gzip")
			if t := h.Get("ETag"); t != "" {
				h.Set("ETag", gzipTag(t))
			}
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	c.w.WriteHeader(c.code)
	c.w.Write(body)
}

// revalidated reports whether an answer may be kept and checked again
// ("no-cache", not "no-store"): it then gets a fingerprint.
func revalidated(h http.Header) bool {
	cc := strings.ToLower(h.Get("Cache-Control"))
	return strings.Contains(cc, "no-cache") && !strings.Contains(cc, "no-store")
}

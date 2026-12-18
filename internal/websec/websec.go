// Package websec sets the security headers every page and API response
// carries, on the hotel PC and on the VPS (BACKLOG T08).
package websec

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// App is the content security policy for the staff app, the owner dashboard
// and the admin console. Scripts come only from our own files: there is no
// inline script anywhere. 'unsafe-eval' is there because the standard
// Alpine.js build turns x-… attributes into functions at run time; styles
// allow inline style="" attributes, which carry no script.
const App = "default-src 'self'; script-src 'self' 'unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// Page is the policy for public pages: the sign-up page and each hotel's
// booking pages. They run no script at all. The booking form posts to us and
// is then sent on to Paystack's checkout (checkout.paystack.com today);
// browsers check that hop against form-action, so Paystack's own addresses
// are the one outside place a form may lead.
const Page = "default-src 'self'; script-src 'none'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; " +
	"base-uri 'none'; frame-ancestors 'none'; form-action 'self' https://paystack.com https://*.paystack.com"

// Set writes the security headers with the given content security policy.
func Set(w http.ResponseWriter, csp string) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
}

// HSTS tells browsers to use only HTTPS for a year, subdomains included. The
// VPS sends it when its public address is https; the hotel PC never does,
// because it is reached over plain HTTP on the hotel network.
func HSTS(w http.ResponseWriter) {
	w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
}

// TooMany answers 429 with how long to wait.
func TooMany(w http.ResponseWriter, wait time.Duration) {
	mins := int(wait.Round(time.Minute) / time.Minute)
	if mins < 1 {
		mins = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	when := "1 minute"
	if mins != 1 {
		when = strconv.Itoa(mins) + " minutes"
	}
	fmt.Fprintf(w, `{"code":"too_many","error":"Too many wrong passwords. Try again in %s."}`+"\n", when)
}

// LimitBody caps a request body. A body that says it is bigger is refused at
// once with 413; one that lies is cut off when read.
func LimitBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		w.Write([]byte(`{"code":"too_large","error":"the request is too large"}` + "\n"))
		return false
	}
	if r.Body != nil {
		r.Body = http.MaxBytesReader(w, r.Body, limit)
	}
	return true
}

// Platform applies only to the directory and account setup on the main host.
func Platform(w http.ResponseWriter, tileOrigin string) {
	Set(w, "default-src 'self'; script-src 'self'; worker-src 'self'; manifest-src 'self'; connect-src 'self'; img-src 'self' data: "+tileOrigin+"; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
	w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(self), payment=()")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
}

// Outside is the addresses that trackers chosen by the admin need (T80).
type Outside struct{ Script, Data, Frame string }

// Widen lets a page that already has the Platform policy load those trackers.
// Our own inline-script ban stays.
func Widen(w http.ResponseWriter, o Outside) {
	p := w.Header().Get("Content-Security-Policy")
	p = strings.Replace(p, "script-src 'self'", "script-src 'self'"+o.Script, 1)
	p = strings.Replace(p, "connect-src 'self'", "connect-src 'self'"+o.Data, 1)
	p = strings.Replace(p, "img-src 'self'", "img-src 'self'"+o.Data, 1)
	if strings.TrimSpace(o.Frame) != "" {
		p += "; frame-src" + strings.TrimRight(o.Frame, " ")
	}
	w.Header().Set("Content-Security-Policy", p)
}

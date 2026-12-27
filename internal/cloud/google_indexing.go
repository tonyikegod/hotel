package cloud

// Telling search engines about each job at once (T154).
//
// Google's Indexing API is meant for job pages: a notice that a job is up,
// changed or closed makes Google read the page within minutes instead of
// waiting to find it in the site map. It needs a Google Cloud service
// account key, pasted in the admin console (Integrations), and that account
// added as an owner of ghms.ng in Search Console. Google allows 200 notices
// a day by default, so we stay under that.
//
// IndexNow (Bing, Yandex and others) is told about the same jobs when it is
// switched on in the admin console.

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	googleIndexingURL = "https://indexing.googleapis.com/v3/urlNotifications:publish"
	googleScope       = "https://www.googleapis.com/auth/indexing"
	googlePerDay      = 180 // Google allows 200 a day; keep some for the admin's own test
)

// googleKey is what we keep from a service account's JSON key.
type googleKey struct {
	Email    string
	TokenURI string
	key      *rsa.PrivateKey
}

// parseGoogleKey checks a service account JSON key as Google Cloud gives it.
func parseGoogleKey(raw string) (*googleKey, error) {
	var j struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &j); err != nil || j.Type != "service_account" {
		return nil, bad("paste the whole JSON key of a Google Cloud service account")
	}
	block, _ := pem.Decode([]byte(j.PrivateKey))
	if block == nil || j.ClientEmail == "" {
		return nil, bad("this JSON key has no private key or account email")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if k1, e := x509.ParsePKCS1PrivateKey(block.Bytes); e == nil {
			k, err = k1, nil
		}
	}
	rk, ok := k.(*rsa.PrivateKey)
	if err != nil || !ok {
		return nil, bad("the private key in this JSON key can't be read")
	}
	if j.TokenURI == "" {
		j.TokenURI = "https://oauth2.googleapis.com/token"
	}
	if u, err := url.Parse(j.TokenURI); err != nil || u.Scheme != "https" && !strings.HasPrefix(j.TokenURI, "http://127.0.0.1") {
		return nil, bad("this JSON key has an odd token address")
	}
	return &googleKey{Email: j.ClientEmail, TokenURI: j.TokenURI, key: rk}, nil
}

// googleIndexer holds the key and a short-lived access token.
type googleIndexer struct {
	k     *googleKey
	mu    sync.Mutex
	token string
	until time.Time
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// accessToken trades a signed JWT for an access token (Google's server to
// server sign-in), and keeps it until shortly before it runs out.
func (g *googleIndexer) accessToken(ctx context.Context, now time.Time) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.token != "" && now.Before(g.until) {
		return g.token, nil
	}
	head := b64([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iss": g.k.Email, "scope": googleScope, "aud": g.k.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	signing := head + "." + b64(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, g.k.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {signing + "." + b64(sig)}}
	req, _ := http.NewRequestWithContext(ctx, "POST", g.k.TokenURI, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&out)
	if res.StatusCode != 200 || out.AccessToken == "" {
		return "", fmt.Errorf("Google sign-in refused (%d) %s", res.StatusCode, out.Error)
	}
	if out.ExpiresIn <= 0 {
		out.ExpiresIn = 3600
	}
	g.token, g.until = out.AccessToken, now.Add(time.Duration(out.ExpiresIn-120)*time.Second)
	return g.token, nil
}

// notify tells Google a page is up or changed (URL_UPDATED) or gone
// (URL_DELETED).
func (s *Server) googleNotify(ctx context.Context, g *googleIndexer, link, kind string) error {
	tok, err := g.accessToken(ctx, s.now())
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"url": link, "type": kind})
	to := s.cfg.GoogleIndexingURL
	if to == "" {
		to = googleIndexingURL
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", to, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode == 200 {
		return nil
	}
	var e struct {
		Error struct{ Message string } `json:"error"`
	}
	json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&e)
	switch res.StatusCode {
	case 403:
		return errors.New("Google refused: add " + g.k.Email + " as an owner of ghms.ng in Search Console")
	case 429:
		return errQuota
	}
	return fmt.Errorf("Google answered %d %s", res.StatusCode, e.Error.Message)
}

var errQuota = errors.New("Google's daily limit is reached; the rest go tomorrow")

func (s *Server) googleIndexer() *googleIndexer { return s.delivery.google.Load() }

// tellJobs sends the jobs whose state changed since search engines were last
// told: new or changed jobs as updated, closed or ended ones as gone. It runs
// every minute with the directory's work.
func (s *Server) tellJobs(ctx context.Context) {
	if !s.delivery.jobsBusy.CompareAndSwap(false, true) {
		return
	}
	defer s.delivery.jobsBusy.Store(false)
	db := s.control.db
	today := s.today()
	live := `(` + liveJob + `)` // the same rule as the jobs pages, so a job held or hidden there is gone here too
	if g := s.googleIndexer(); g != nil {
		var sent int
		db.QueryRowContext(ctx, `SELECT count(*) FROM job_ads WHERE google_told_at>=?`, stamp(s.now().In(lagos()).Truncate(24*time.Hour))).Scan(&sent)
		left := googlePerDay - sent
		if left > 20 {
			left = 20 // a minute's share
		}
		if left > 0 {
			rows, err := s.jobRows(ctx, `SELECT `+jobCols+`,CASE WHEN `+live+` THEN 'live' ELSE 'gone' END want,a.google_state
 FROM job_ads a JOIN tenants t ON t.id=a.tenant_id LEFT JOIN listings l ON l.tenant_id=t.id
 WHERE (`+live+` AND (a.google_state!='live' OR a.updated_at>a.google_told_at)) OR (NOT `+live+` AND a.google_state='live')
 ORDER BY a.updated_at LIMIT ?`, vals{"today": today}, left)
			if err == nil {
				type item struct {
					a          JobAd
					want, told string
				}
				var list []item
				for rows.Next() {
					var a JobAd
					var slug, want, told string
					if rows.Scan(&a.ID, &a.TenantID, &a.Title, &a.Role, &a.Kind, &a.State, &a.Town, &a.Area, &a.PayMin, &a.PayMax, &a.Details, &a.Phone, &a.ClosesOn, &a.Open, &a.Removed, &a.Hold, &a.BoostedUntil, &a.CreatedAt, &a.UpdatedAt, &a.Hotel, &slug, &want, &told) == nil {
						list = append(list, item{a, want, told})
					}
				}
				rows.Close()
				for _, it := range list {
					kind := "URL_UPDATED"
					if it.want == "gone" {
						kind = "URL_DELETED"
					}
					err := s.googleNotify(ctx, g, s.cfg.PublicURL+it.a.URL(), kind)
					if errors.Is(err, errQuota) {
						break
					}
					if err != nil {
						db.ExecContext(ctx, `UPDATE job_ads SET google_error=? WHERE id=?`, clip(err.Error(), 300), it.a.ID)
						s.log.Warn("Google job notice", "job", it.a.ID, "err", err)
						break // the same go again next minute
					}
					db.ExecContext(ctx, `UPDATE job_ads SET google_state=?,google_told_at=?,google_error='' WHERE id=?`, it.want, stamp(s.now()), it.a.ID)
				}
			}
		}
	}
	if s.indexNowOn() && strings.HasPrefix(s.cfg.PublicURL, "https://") {
		rows, err := s.jobRows(ctx, `SELECT a.id,a.title,a.town FROM job_ads a WHERE a.updated_at>a.indexnow_told_at OR (a.closes_on<@today AND a.indexnow_told_at<a.closes_on) ORDER BY a.updated_at LIMIT 500`, vals{"today": today})
		if err == nil {
			var ids []int64
			var links []string
			for rows.Next() {
				var a JobAd
				if rows.Scan(&a.ID, &a.Title, &a.Town) == nil {
					ids = append(ids, a.ID)
					links = append(links, s.cfg.PublicURL+a.URL())
				}
			}
			rows.Close()
			if len(links) > 0 && s.sendIndexNow(ctx, append(links, s.cfg.PublicURL+"/jobs")) {
				now := stamp(s.now())
				for _, id := range ids {
					db.ExecContext(ctx, `UPDATE job_ads SET indexnow_told_at=? WHERE id=?`, now, id)
				}
			}
		}
	}
}

// googleStatus is what the admin console shows about job notices.
func (s *Server) googleStatus(ctx context.Context) map[string]any {
	out := map[string]any{"google": false}
	g := s.googleIndexer()
	if g == nil {
		return out
	}
	var today, waiting int
	var lastErr, lastAt string
	db := s.control.db
	db.QueryRowContext(ctx, `SELECT count(*) FROM job_ads WHERE google_told_at>=?`, stamp(s.now().In(lagos()).Truncate(24*time.Hour))).Scan(&today)
	db.QueryRowContext(ctx, `SELECT count(*) FROM job_ads WHERE google_error!=''`).Scan(&waiting)
	db.QueryRowContext(ctx, `SELECT google_error FROM job_ads WHERE google_error!='' ORDER BY updated_at DESC LIMIT 1`).Scan(&lastErr)
	db.QueryRowContext(ctx, `SELECT max(google_told_at) FROM job_ads`).Scan(&lastAt)
	out["google"], out["google_email"], out["google_today"], out["google_limit"] = true, g.k.Email, today, googlePerDay
	out["google_error"], out["google_waiting"], out["google_last"] = lastErr, waiting, lastAt
	return out
}

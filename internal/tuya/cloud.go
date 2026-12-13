package tuya

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Project is used only by the hotel's optional setup assistant.
type Project struct {
	Region   string `json:"region"`
	ClientID string `json:"access_id"`
	Secret   string `json:"secret"`
}
type ProjectDevice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	LocalKey string `json:"local_key"`
}

var hosts = map[string]string{
	"eu": "openapi.tuyaeu.com", "eu-w": "openapi-weaz.tuyaeu.com",
	"us": "openapi.tuyaus.com", "us-e": "openapi-ueaz.tuyaus.com",
	"in": "openapi.tuyain.com", "cn": "openapi.tuyacn.com", "sg": "openapi-sg.iotbing.com",
}
var errSetup = errors.New("check your Tuya project region, login and linked devices")

// ProjectDevices signs read-only requests to a fixed regional Tuya endpoint.
// Never forward headers on redirects, or surface provider responses in errors.
func (p Project) ProjectDevices(ctx context.Context, transport http.RoundTripper) ([]ProjectDevice, error) {
	host := hosts[p.Region]
	if host == "" || p.ClientID == "" || p.Secret == "" || len(p.ClientID) > 128 || len(p.Secret) > 256 {
		return nil, errSetup
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	c := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	token := ""
	get := func(path string, dst any) error {
		req, err := http.NewRequestWithContext(ctx, "GET", "https://"+host+path, nil)
		if err != nil {
			return errSetup
		}
		stamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
		canonical := fmt.Sprintf("GET\n%x\n\n%s", sha256.Sum256(nil), path)
		mac := hmacSHA256([]byte(p.Secret), []byte(p.ClientID+token+stamp+canonical))
		req.Header.Set("client_id", p.ClientID)
		req.Header.Set("t", stamp)
		req.Header.Set("sign_method", "HMAC-SHA256")
		req.Header.Set("sign", fmt.Sprintf("%X", mac))
		if token != "" {
			req.Header.Set("access_token", token)
		}
		res, err := c.Do(req)
		if err != nil {
			return errSetup
		}
		defer res.Body.Close()
		var body struct {
			Success bool
			Result  json.RawMessage
		}
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body) != nil || !body.Success || json.Unmarshal(body.Result, dst) != nil {
			return errSetup
		}
		return nil
	}
	var auth struct {
		Token string `json:"access_token"`
	}
	if get("/v1.0/token?grant_type=1", &auth) != nil || auth.Token == "" {
		return nil, errSetup
	}
	token = auth.Token
	devices := []ProjectDevice{}
	q := url.Values{"size": {"50"}}
	for range 20 {
		var page struct {
			Devices []ProjectDevice `json:"devices"`
			More    bool            `json:"has_more"`
			Last    string          `json:"last_row_key"`
		}
		if err := get("/v1.0/iot-01/associated-users/devices?"+q.Encode(), &page); err != nil {
			return nil, err
		}
		for _, d := range page.Devices {
			if len(d.ID) > 0 && len(d.ID) <= 64 && len(d.LocalKey) == 16 && strings.TrimSpace(d.Name) != "" && len(d.Name) <= 128 {
				devices = append(devices, d)
			}
		}
		if !page.More {
			return devices, nil
		}
		if page.Last == "" || page.Last == q.Get("last_row_key") {
			return nil, errSetup
		}
		q.Set("last_row_key", page.Last)
	}
	return nil, errSetup
}

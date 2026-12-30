package edge

// T63: the booking page's photos and house rules live on the VPS, where the
// public page is served. On a hotel PC the staff app sends each change
// there with this PC's link token, at the moment it is made. With no
// internet nothing is queued and nothing is promised: the screen says the
// change wasn't made and offers to try again. The hotel's daily work never
// waits for this.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"hms/internal/hotel"
	"hms/internal/staffapi"
)

type edgeContent struct{ s *Server }

var _ staffapi.PropertyContent = edgeContent{}

// contentTimeout: long enough for a photo on a slow line, short enough that
// a person isn't left waiting for ever. The link's own client gives up
// after about 40 s (it is made for the long poll), too soon for a photo, so
// these calls use a copy of it whose only limit is this one.
const contentTimeout = 2 * time.Minute

func (c edgeContent) call(ctx context.Context, method, path, ctype string, body []byte) ([]byte, error) {
	base, token := c.s.linkConfig(ctx)
	if base == "" {
		base = c.s.cfg.CloudURL
	}
	if base == "" || token == "" {
		return nil, &hotel.Error{Code: "invalid", Msg: "Photos and house rules can be changed once this computer is paired with ghms.ng."}
	}
	ctx, cancel := context.WithTimeout(ctx, contentTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, rd)
	if err != nil {
		return nil, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := *c.s.client
	client.Timeout = 0
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil && body != nil {
			// Sent, but no answer in time: it may have arrived. Don't say
			// "nothing was changed"; the same photo twice is refused anyway.
			return nil, &hotel.Error{Code: "offline", Msg: "ghms.ng didn't answer in time. The change may or may not have arrived: open the screen again to check before sending it again."}
		}
		return nil, staffapi.ErrOffline
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, staffapi.ErrOffline
	}
	switch {
	case resp.StatusCode < 300:
		return data, nil
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, &hotel.Error{Code: "invalid", Msg: "ghms.ng no longer knows this computer. Pair it again from the Hotel PC screen."}
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestEntityTooLarge && len(data) == 0:
		return nil, &hotel.Error{Code: "offline", Msg: "ghms.ng couldn't take the change just now. Nothing was changed; try again in a minute."}
	}
	var e struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	json.Unmarshal(data, &e)
	if e.Error == "" {
		e.Error = fmt.Sprintf("ghms.ng refused the change (%d)", resp.StatusCode)
	}
	code := "invalid"
	if resp.StatusCode == http.StatusNotFound {
		code = "not_found"
	}
	return nil, &hotel.Error{Code: code, Msg: e.Error}
}

func (c edgeContent) View(ctx context.Context) (json.RawMessage, error) {
	b, err := c.call(ctx, http.MethodGet, "/edge/v1/content", "", nil)
	return json.RawMessage(b), err
}

func (c edgeContent) SaveRules(ctx context.Context, rules map[string]string) error {
	b, _ := json.Marshal(map[string]any{"rules": rules})
	_, err := c.call(ctx, http.MethodPost, "/edge/v1/content/rules", "application/json", b)
	return err
}

func (c edgeContent) Upload(ctx context.Context, kind string, roomTypeID int64, data []byte) error {
	q := url.Values{"kind": {kind}}
	if roomTypeID > 0 {
		q.Set("room_type_id", strconv.FormatInt(roomTypeID, 10))
	}
	_, err := c.call(ctx, http.MethodPost, "/edge/v1/content/photos?"+q.Encode(), "image/jpeg", data)
	return err
}

func (c edgeContent) Label(ctx context.Context, id int64, label string) error {
	b, _ := json.Marshal(map[string]string{"label": label})
	_, err := c.call(ctx, http.MethodPost, "/edge/v1/content/photos/"+strconv.FormatInt(id, 10)+"/label", "application/json", b)
	return err
}

func (c edgeContent) Delete(ctx context.Context, id int64) error {
	_, err := c.call(ctx, http.MethodDelete, "/edge/v1/content/photos/"+strconv.FormatInt(id, 10), "", nil)
	return err
}

func (c edgeContent) Thumb(ctx context.Context, name string) ([]byte, error) {
	return c.call(ctx, http.MethodGet, "/edge/v1/content/thumb/"+url.PathEscape(name), "", nil)
}

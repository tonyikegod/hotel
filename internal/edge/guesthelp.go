package edge

// Guests' requests for help on a hotel PC (T190): asked of the VPS, where
// they live, when somebody opens the screen. Nothing is kept or queued here.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"hms/internal/hotel"
	"hms/internal/staffapi"
)

type edgeHelp struct{ s *Server }

var _ staffapi.GuestHelp = edgeHelp{}

const helpTimeout = 20 * time.Second

func (c edgeHelp) call(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, helpTimeout)
	defer cancel()
	var b []byte
	kind := ""
	if body != nil {
		b, _ = json.Marshal(body)
		kind = "application/json"
	}
	out, err := edgeContent{c.s}.call(ctx, method, path, kind, b)
	var e *hotel.Error
	if errors.As(err, &e) && e.Code == "offline" {
		msg := "Guests' requests are kept on ghms.ng, and this computer can't reach it right now. Nothing was sent. If it can't wait, call the guest."
		if body != nil && ctx.Err() != nil {
			msg = "ghms.ng didn't answer in time. Your answer may have arrived: open the request again to check before sending it again."
		}
		err = &hotel.Error{Code: "offline", Msg: msg}
	}
	return out, err
}

func (c edgeHelp) List(ctx context.Context, show string, page int) (json.RawMessage, error) {
	return c.call(ctx, http.MethodGet, "/edge/v1/help?show="+show+"&page="+strconv.Itoa(page), nil)
}

func (c edgeHelp) Open(ctx context.Context, id, before int64) (json.RawMessage, error) {
	return c.call(ctx, http.MethodGet, "/edge/v1/help/"+strconv.FormatInt(id, 10)+"?before="+strconv.FormatInt(before, 10), nil)
}

func (c edgeHelp) Answer(ctx context.Context, id int64, a staffapi.HelpAnswer) (json.RawMessage, error) {
	return c.call(ctx, http.MethodPost, "/edge/v1/help/"+strconv.FormatInt(id, 10), a)
}

func (c edgeHelp) NewLink(ctx context.Context, ref, _ string) (json.RawMessage, error) {
	return c.call(ctx, http.MethodPost, "/edge/v1/help/new-link", map[string]string{"ref": ref})
}

// helpCount is how many guests wait for an answer, for the menu. It is asked
// for at most once a minute, only while somebody has the app open, and in
// the background: the answer given now is the last one known.
type helpCount struct {
	mu      sync.Mutex
	n       int
	checked time.Time
}

const helpCountEvery = time.Minute

func (s *Server) helpWaiting() int {
	c := &s.helpCount
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Online() && time.Since(c.checked) > helpCountEvery {
		c.checked = time.Now()
		go func() {
			b, err := edgeHelp{s}.call(context.Background(), http.MethodGet, "/edge/v1/help/waiting", nil)
			var out struct{ Waiting int }
			if err != nil || json.Unmarshal(b, &out) != nil {
				return
			}
			c.mu.Lock()
			c.n = out.Waiting
			c.mu.Unlock()
		}()
	}
	return c.n
}

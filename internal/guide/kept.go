package guide

import (
	"context"
	"database/sql"
	"sync"
)

// Answers that cost a look at every hotel are kept until the directory's file
// changes (T232). SQLite itself says whether it did: "PRAGMA data_version"
// gives another number to a connection once any other one has written, also
// one of another program, such as "hms locate apply" on the server. So a kept
// answer is never older than the last change, whoever made it.

// watcher is one connection that only ever asks that question. It never
// writes, so every change is "another connection's" to it.
type watcher struct {
	mu   sync.Mutex
	conn *sql.Conn
	runs int64 // connections made: a new one counts from its own start
}

// stamp is the state of the file; ok is false when it can't be told, and then
// nothing kept may be used.
type stamp struct{ run, version int64 }

func (g *Store) stamp(ctx context.Context) (s stamp, ok bool) {
	w := &g.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	ctx = context.WithoutCancel(ctx) // a visitor who leaves must not break the connection for the others
	for range 2 {
		if w.conn == nil {
			c, err := g.DB.Conn(ctx)
			if err != nil {
				return s, false
			}
			w.conn = c
			w.runs++
		}
		if err := w.conn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&s.version); err == nil {
			s.run = w.runs
			return s, true
		}
		w.conn.Close()
		w.conn = nil
	}
	return s, false
}

func (w *watcher) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.conn != nil {
		w.conn.Close()
		w.conn = nil
	}
}

// mostKept is how many answers are kept at once. The oldest state's are all
// dropped together, so it is only reached by many lists of one state.
const mostKept = 200

type keptAnswer struct {
	mu   sync.Mutex // one works it out, the others wait for it
	at   stamp
	have bool
	v    any
}

// keep gives fn's answer, worked out again only when the file changed. key
// must name everything fn depends on, apart from the file. The answer is
// shared: nobody may change it.
func keep[T any](ctx context.Context, g *Store, key string, fn func(context.Context) (T, error)) (T, error) {
	now, ok := g.stamp(ctx)
	if !ok {
		return fn(ctx)
	}
	g.keptMu.Lock()
	if g.kept == nil || len(g.kept) >= mostKept {
		g.kept = map[string]*keptAnswer{}
	}
	a := g.kept[key]
	if a == nil {
		a = &keptAnswer{}
		g.kept[key] = a
	}
	g.keptMu.Unlock()

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.have && a.at == now {
		return a.v.(T), nil
	}
	// The file as it was before reading: a change meanwhile makes this answer
	// old at once, and the next one asks again.
	if now, ok = g.stamp(ctx); !ok {
		return fn(ctx)
	}
	if a.have && a.at == now { // someone else just did
		return a.v.(T), nil
	}
	v, err := fn(ctx)
	if err == nil {
		a.at, a.have, a.v = now, true, v
	}
	return v, err
}

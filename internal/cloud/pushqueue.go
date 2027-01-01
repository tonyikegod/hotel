package cloud

import (
	"context"
	"slices"
	"sync"
	"time"
)

const (
	maxPush    = 16 << 20         // the largest batch of changes
	pushMemory = 32 << 20         // of batches read at the same time
	pushWait   = 10 * time.Second // then a hotel is asked to come back
	pushLine   = 2000             // waiting; more are asked to come back at once
)

// pushQueue lets in as many requests as their sizes together allow, first
// come, first served (T243).
type pushQueue struct {
	mu      sync.Mutex
	free    int64
	wait    time.Duration
	waiting []*pushTurn
}

type pushTurn struct {
	size int64
	come chan struct{}
}

// enter waits for a turn; done gives the room back. size is what the request
// says of itself; one that doesn't say may be as large as any.
func (q *pushQueue) enter(ctx context.Context, size int64) (done func(), ok bool) {
	if size < 0 || size > maxPush {
		size = maxPush
	}
	size = max(size, 4<<10)
	done = sync.OnceFunc(func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.free += size
		q.next()
	})
	q.mu.Lock()
	if len(q.waiting) >= pushLine {
		q.mu.Unlock()
		return nil, false
	}
	t := &pushTurn{size, make(chan struct{})}
	q.waiting = append(q.waiting, t)
	q.next()
	q.mu.Unlock()
	timer := time.NewTimer(q.wait)
	defer timer.Stop()
	select {
	case <-t.come:
		return done, true
	case <-timer.C:
	case <-ctx.Done():
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.Index(q.waiting, t); i >= 0 {
		q.waiting = slices.Delete(q.waiting, i, i+1)
		q.next() // it may have stood before a smaller one
		return nil, false
	}
	return done, true // its turn came in the same moment
}

// next lets in those at the front. q.mu is held.
func (q *pushQueue) next() {
	for len(q.waiting) > 0 && q.waiting[0].size <= q.free {
		q.free -= q.waiting[0].size
		close(q.waiting[0].come)
		q.waiting = slices.Delete(q.waiting, 0, 1)
	}
}

// Package ratelimit limits how often something may happen, such as login
// attempts for an account. It counts in memory, or in the application's own
// PostgreSQL or SQLite database when several servers must share the counts.
package ratelimit

import (
	"container/list"
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

// Limiter counts events per key. A key's window starts with its first event and
// allows a fixed number of them. A Limiter is safe for concurrent use.
type Limiter interface {
	// Take counts one event for key. It returns zero if the event is allowed,
	// and otherwise how long until the next window. Call it before the work it
	// limits, not after: events that arrive at once are then all counted.
	Take(ctx context.Context, key string) (wait time.Duration, err error)

	// Reset forgets the events of key, for example after a successful login.
	Reset(ctx context.Context, key string) error
}

// maxEntries bounds the memory of one Limiter to about 15 MB.
const maxEntries = 1 << 16

type memory struct {
	max    int
	window time.Duration

	mu      sync.Mutex
	entries map[[sha256.Size]byte]*list.Element
	// All windows are equally long, so this is also the order in which they end.
	order list.List
}

type entry struct {
	key   [sha256.Size]byte
	count int
	end   time.Time
}

// Memory returns a Limiter that allows max events per key in each window. It
// counts in this process only and forgets everything on a restart. With more
// than 65,536 active keys it drops those whose window ends first.
func Memory(max int, window time.Duration) Limiter {
	check(max, window)
	return &memory{max: max, window: window, entries: make(map[[sha256.Size]byte]*list.Element)}
}

func check(max int, window time.Duration) {
	if max < 1 || window < time.Millisecond {
		panic("ratelimit: a limit needs at least one event and one millisecond")
	}
}

func (m *memory) Take(_ context.Context, key string) (time.Duration, error) {
	k := sha256.Sum256([]byte(key))
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for e := m.order.Front(); e != nil && !now.Before(e.Value.(*entry).end); e = m.order.Front() {
		m.remove(e)
	}
	if e, ok := m.entries[k]; ok {
		found := e.Value.(*entry)
		if found.count >= m.max {
			return found.end.Sub(now), nil
		}
		found.count++
		return 0, nil
	}
	if len(m.entries) >= maxEntries {
		m.remove(m.order.Front())
	}
	m.entries[k] = m.order.PushBack(&entry{key: k, count: 1, end: now.Add(m.window)})
	return 0, nil
}

func (m *memory) Reset(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.entries[sha256.Sum256([]byte(key))]; ok {
		m.remove(e)
	}
	return nil
}

func (m *memory) remove(e *list.Element) {
	delete(m.entries, m.order.Remove(e).(*entry).key)
}

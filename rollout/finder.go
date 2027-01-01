package rollout

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/weftwood/weftwood/assets"
)

const (
	// listEvery is the shortest time between two reads of the list of names.
	listEvery = time.Second
	// maxWait limits how long a request waits, and how long a query runs.
	maxWait = 3 * time.Second
	// maxReads is the number of files that are read at the same time.
	maxReads = 4
	// maxCache limits the files in memory, in bytes.
	maxCache = 16 << 20
)

// finder finds files in the database for one server. Requests share its
// queries. Each query runs in a goroutine of its own, so that a visitor who
// leaves does not stop a query that others wait for.
type finder struct {
	list func(ctx context.Context) ([]string, error)
	// read returns nil if the file does not exist.
	read  func(ctx context.Context, name string) (*assets.File, error)
	slots chan struct{}

	mu    sync.Mutex
	names map[string]bool
	next  *query // of the list, not started yet
	last  *query // of the list, started or done
	reads map[string]*query
	cache map[string]*assets.File
	order []string // of the cache, oldest first
	size  int
}

// query is one query that several requests can wait for. Only its goroutine
// uses the other fields until done is closed.
type query struct {
	done  chan struct{}
	start time.Time       // of the list
	file  *assets.File    // of a file
	names map[string]bool // of the list
	err   error
}

func newFinder(names []string, list func(context.Context) ([]string, error), read func(context.Context, string) (*assets.File, error)) *finder {
	return &finder{
		list: list, read: read, names: set(names),
		slots: make(chan struct{}, maxReads),
		reads: make(map[string]*query),
		cache: make(map[string]*assets.File),
	}
}

func set(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, name := range names {
		m[name] = true
	}
	return m
}

func (q *query) wait(ctx context.Context) error {
	select {
	case <-q.done:
		return q.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// find is the assets.FindFunc of the build.
func (f *finder) find(ctx context.Context, name string) (*assets.File, error) {
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	for {
		f.mu.Lock()
		if file := f.cache[name]; file != nil {
			f.mu.Unlock()
			return file, nil
		}
		if !f.names[name] {
			q := f.nextList()
			f.mu.Unlock()
			if err := q.wait(ctx); err != nil {
				return nil, err
			}
			if !q.names[name] {
				return nil, nil
			}
			f.mu.Lock()
		}
		q := f.reads[name]
		if q == nil {
			q = &query{done: make(chan struct{})}
			f.reads[name] = q
			go f.readFile(name, q)
		}
		f.mu.Unlock()
		if err := q.wait(ctx); err != nil {
			return nil, err
		}
		if q.file != nil {
			return q.file, nil
		}
		// Another server deleted the file after the list was read, so the name
		// is no longer in the list. Only a new list can say that it is gone.
	}
}

// nextList returns the next read of the list, which has not started. The caller
// holds the lock.
func (f *finder) nextList() *query {
	if f.next == nil {
		f.next = &query{done: make(chan struct{})}
		go f.readList(f.next, f.last)
	}
	return f.next
}

// readList waits for the read before it, so that an older list never replaces a
// newer one and a slow database gets one such query at a time.
func (f *finder) readList(q, before *query) {
	if before != nil {
		<-before.done
		time.Sleep(time.Until(before.start.Add(listEvery)))
	}
	f.mu.Lock()
	// Requests from here on need a later read.
	f.next, f.last, q.start = nil, q, time.Now()
	f.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), maxWait)
	defer cancel()
	names, err := f.list(ctx)
	if err != nil {
		q.err = fmt.Errorf("rollout: read the names of the files: %w", err)
		slog.Error(q.err.Error())
	} else {
		q.names = set(names)
		// A copy, because readFile deletes from f.names.
		f.mu.Lock()
		f.names = maps.Clone(q.names)
		f.mu.Unlock()
	}
	close(q.done)
}

func (f *finder) readFile(name string, q *query) {
	ctx, cancel := context.WithTimeout(context.Background(), maxWait)
	defer cancel()
	select {
	case f.slots <- struct{}{}:
		q.file, q.err = f.read(ctx, name)
		<-f.slots
	case <-ctx.Done():
		q.err = ctx.Err()
	}
	if q.err != nil {
		q.err = fmt.Errorf("rollout: read %s: %w", name, q.err)
		slog.Error(q.err.Error())
	}
	f.mu.Lock()
	delete(f.reads, name)
	if q.file != nil {
		f.keep(name, q.file)
	} else if q.err == nil {
		delete(f.names, name)
	}
	f.mu.Unlock()
	close(q.done)
}

// keep puts a file in memory and removes the oldest ones to make room. The
// caller holds the lock.
func (f *finder) keep(name string, file *assets.File) {
	size := len(file.Raw) + len(file.Gzip)
	if size > maxCache {
		return
	}
	for f.size+size > maxCache {
		old := f.cache[f.order[0]]
		f.size -= len(old.Raw) + len(old.Gzip)
		delete(f.cache, f.order[0])
		f.order = f.order[1:]
	}
	f.cache[name] = file
	f.order = append(f.order, name)
	f.size += size
}

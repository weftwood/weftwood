// Package jobs runs background work from a queue in the application's own
// database. It needs only database/sql and supports PostgreSQL and SQLite.
//
// A job runs at least once: after a crash it can run again, so handlers should
// tolerate a repeat.
package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mathrand "math/rand/v2"
	"regexp"
	"time"
)

const (
	defaultMaxAttempts = 15
	defaultTimeout     = 5 * time.Minute
)

// KindOptions configures every job of one kind. The zero value is usable.
type KindOptions struct {
	// MaxAttempts is how often a job may run before it is set aside as dead.
	// Zero uses 15, which spans about a day and a half with the default Backoff.
	MaxAttempts int

	// Timeout ends the handler's context. Zero uses 5m.
	Timeout time.Duration

	// Concurrency is the most jobs of this kind that run at once in each
	// process. Zero leaves only the limit of Options.Workers.
	Concurrency int

	// Backoff returns the wait after a failed attempt, counted from 1. Nil
	// uses attempt⁴ seconds: 1s, 16s, 81s, 4m, 10m and so on, plus up to 10%.
	Backoff func(attempt int) time.Duration
}

// Kind names a type of job and the arguments it takes. Declare each one once
// as a package variable.
type Kind[T any] struct {
	name string
	opts KindOptions
}

var kindName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,99}$`)

// NewKind declares a kind of job. The name is stored with each job, so keep it
// when renaming Go code. T is stored as JSON. NewKind panics on a name that is
// not made of up to 100 ASCII letters, digits, dots, hyphens and underscores.
func NewKind[T any](name string, opts KindOptions) Kind[T] {
	if !kindName.MatchString(name) {
		panic(fmt.Sprintf("jobs: invalid kind name %q", name))
	}
	if opts.Concurrency < 0 {
		panic("jobs: concurrency must not be negative")
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = defaultMaxAttempts
	}
	if opts.Timeout <= 0 {
		opts.Timeout = defaultTimeout
	}
	if opts.Backoff == nil {
		opts.Backoff = defaultBackoff
	}
	return Kind[T]{name, opts}
}

func defaultBackoff(attempt int) time.Duration {
	n := time.Duration(min(attempt, 30))
	wait := n * n * n * n * time.Second
	return wait + mathrand.N(wait/10+1)
}

// Handle registers the function that runs this kind of job. Only processes
// that handle a kind take its jobs. Handle panics if the queue has started or
// the kind already has a handler.
func (k Kind[T]) Handle(q *Queue, fn func(context.Context, T) error) {
	q.register(k.name, &handler{opts: k.opts, run: func(ctx context.Context, data []byte) error {
		var args T
		if err := json.Unmarshal(data, &args); err != nil {
			return fmt.Errorf("decode arguments: %w", err)
		}
		return fn(ctx, args)
	}})
}

// Schedule enqueues a job with these arguments at each time in s. All
// processes that share the database enqueue it once between them. A time is
// skipped while the previous job is still waiting or running, and times missed
// while no process ran are made up by a single job. A kind has at most one
// schedule.
func (k Kind[T]) Schedule(q *Queue, s Schedule, args T) {
	data, err := json.Marshal(args)
	if err != nil {
		panic(fmt.Sprintf("jobs: schedule %s: %v", k.name, err))
	}
	q.schedule(k.name, s, data)
}

// Enqueuer adds jobs. It is a *Queue or the result of Queue.In.
type Enqueuer interface {
	enqueue(ctx context.Context, kind string, args []byte, o enqueueOptions) (string, error)
	enqueueMany(ctx context.Context, kind string, items []preparedJob) ([]string, error)
	cancelUnique(ctx context.Context, kind, key string) (bool, error)
}

// CancelUnique removes the waiting job of this kind with the key given to Unique,
// and reports whether there was one. A running or dead job stays. Pass q.In(tx)
// to cancel in a transaction.
func (k Kind[T]) CancelUnique(ctx context.Context, to Enqueuer, key string) (bool, error) {
	if key == "" {
		return false, errors.New("jobs: cancel requires a unique key")
	}
	canceled, err := to.cancelUnique(ctx, k.name, key)
	if err != nil {
		return false, fmt.Errorf("jobs: cancel %s: %w", k.name, err)
	}
	return canceled, nil
}

// Option changes how one job is enqueued.
type Option func(*enqueueOptions)

type enqueueOptions struct {
	at     time.Time
	delay  time.Duration
	unique string
}

// At runs the job at t or soon after.
func At(t time.Time) Option { return func(o *enqueueOptions) { o.at = t } }

// After runs the job once d has passed.
func After(d time.Duration) Option { return func(o *enqueueOptions) { o.delay = d } }

// Unique skips the job if one of the same kind and key is waiting or running.
// A change made while that job runs may come too late for it.
func Unique(key string) Option { return func(o *enqueueOptions) { o.unique = key } }

// Enqueue stores a job and returns its ID. The ID is empty if Unique skipped
// it. Pass q.In(tx) to store the job together with the transaction's data.
func (k Kind[T]) Enqueue(ctx context.Context, to Enqueuer, args T, options ...Option) (string, error) {
	data, err := json.Marshal(args)
	if err != nil {
		return "", fmt.Errorf("jobs: enqueue %s: %w", k.name, err)
	}
	var o enqueueOptions
	for _, option := range options {
		option(&o)
	}
	id, err := to.enqueue(ctx, k.name, data, o)
	if err != nil {
		return "", fmt.Errorf("jobs: enqueue %s: %w", k.name, err)
	}
	return id, nil
}

// Item is one job passed to Kind.EnqueueMany.
type Item[T any] struct {
	Args    T
	Options []Option
}

// EnqueueMany stores all items of this kind and returns their IDs in the same
// order. An entry is empty if Unique skipped that job, because of a job in the
// queue or an earlier one in items. The jobs can run in any order. Pass q.In(tx) to store the batch together with the
// transaction's data.
func (k Kind[T]) EnqueueMany(ctx context.Context, to Enqueuer, items []Item[T]) ([]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	prepared := make([]preparedJob, len(items))
	for i, item := range items {
		data, err := json.Marshal(item.Args)
		if err != nil {
			return nil, fmt.Errorf("jobs: enqueue %s: %w", k.name, err)
		}
		var o enqueueOptions
		for _, option := range item.Options {
			option(&o)
		}
		prepared[i] = preparedJob{id: newID(), args: string(data), opts: o}
	}
	ids, err := to.enqueueMany(ctx, k.name, prepared)
	if err != nil {
		return nil, fmt.Errorf("jobs: enqueue %s: %w", k.name, err)
	}
	return ids, nil
}

// ReviveDead makes dead jobs of this kind run again now, with all their
// attempts, and returns how many were revived. Dead jobs whose Unique key
// matches a waiting or running job stay dead; when several dead jobs share a
// Unique key, only the newest one is revived.
func (k Kind[T]) ReviveDead(ctx context.Context, q *Queue) (int64, error) {
	n, err := q.reviveDead(ctx, k.name)
	if err != nil {
		return 0, fmt.Errorf("jobs: revive dead %s: %w", k.name, err)
	}
	return n, nil
}

// DiscardDead deletes all dead jobs of this kind and returns how many were
// deleted.
func (k Kind[T]) DiscardDead(ctx context.Context, q *Queue) (int64, error) {
	n, err := q.discardDead(ctx, k.name)
	if err != nil {
		return 0, fmt.Errorf("jobs: discard dead %s: %w", k.name, err)
	}
	return n, nil
}

type txEnqueuer struct {
	q  *Queue
	tx *sql.Tx
}

// In returns an Enqueuer that stores jobs in tx. They exist once tx commits
// and disappear if it rolls back. Workers find them at the next poll; call
// Wake after the commit to start sooner.
func (q *Queue) In(tx *sql.Tx) Enqueuer { return txEnqueuer{q, tx} }

func (t txEnqueuer) enqueue(ctx context.Context, kind string, args []byte, o enqueueOptions) (string, error) {
	return t.q.insert(ctx, t.tx, kind, args, o)
}

func (t txEnqueuer) enqueueMany(ctx context.Context, kind string, items []preparedJob) ([]string, error) {
	return t.q.insertMany(ctx, t.tx, kind, items)
}

func (q *Queue) cancelUnique(ctx context.Context, kind, key string) (bool, error) {
	return q.deleteUnique(ctx, q.db, kind, key)
}

func (t txEnqueuer) cancelUnique(ctx context.Context, kind, key string) (bool, error) {
	return t.q.deleteUnique(ctx, t.tx, kind, key)
}

func (q *Queue) enqueue(ctx context.Context, kind string, args []byte, o enqueueOptions) (string, error) {
	id, err := q.insert(ctx, q.db, kind, args, o)
	if err == nil && id != "" && o.at.IsZero() && o.delay <= 0 {
		q.Wake()
	}
	return id, err
}

func (q *Queue) enqueueMany(ctx context.Context, kind string, items []preparedJob) ([]string, error) {
	if len(items) <= enqueueBatchSize {
		ids, err := q.insertMany(ctx, q.db, kind, items)
		if err != nil {
			return nil, err
		}
		q.wakeDueNow(items, ids)
		return ids, nil
	}
	tx, err := q.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	ids, err := q.insertMany(ctx, tx, kind, items)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	q.wakeDueNow(items, ids)
	return ids, nil
}

func (q *Queue) wakeDueNow(items []preparedJob, ids []string) {
	for i, item := range items {
		if ids[i] != "" && item.opts.at.IsZero() && item.opts.delay <= 0 {
			q.Wake()
			return
		}
	}
}

// Job describes the job a handler is running.
type Job struct {
	ID, Kind             string
	Attempt, MaxAttempts int
	Created              time.Time
}

type jobKey struct{}

// Current returns the job that ctx belongs to. Its ID is the same on every
// attempt, which makes it a good idempotency key for other services.
func Current(ctx context.Context) (Job, bool) {
	job, ok := ctx.Value(jobKey{}).(Job)
	return job, ok
}

type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// Permanent marks an error that another attempt cannot fix. The job is set
// aside as dead at once. Permanent(nil) is nil.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}

func isPermanent(err error) bool {
	var target permanentError
	return errors.As(err, &target)
}

// newID returns 32 hex digits that sort by creation time.
func newID() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(b[6:]) // never fails
	return hex.EncodeToString(b[:])
}

package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"sync"
	"time"
)

const (
	defaultWorkers      = 10
	defaultPollInterval = time.Second
	defaultKeepDead     = 30 * 24 * time.Hour
	defaultLease        = time.Minute
	databaseTimeout     = 10 * time.Second
	stopGrace           = 2 * time.Second
)

// Options configures a Queue. Dialect is required.
type Options struct {
	Dialect Dialect

	// Workers is how many jobs run at once in this process. Zero uses 10.
	// Allow for them in the size of the database connection pool.
	Workers int

	// PollInterval is how often to look for due jobs. Jobs enqueued in this
	// process outside a transaction start at once. Zero uses 1s.
	PollInterval time.Duration

	// KeepDead is how long dead jobs are kept before they are deleted. Zero
	// uses 30 days and a negative value keeps them forever.
	KeepDead time.Duration

	// Logger receives failures. Nil uses slog.Default. Failed attempts are
	// warnings and dead jobs are errors. Arguments are never logged.
	Logger *slog.Logger
}

type handler struct {
	opts KindOptions
	run  func(ctx context.Context, args []byte) error
}

// Queue stores jobs and, once started, runs them. It is safe for concurrent
// use. A process that only enqueues does not need Start.
type Queue struct {
	db    *sql.DB
	opts  Options
	log   *slog.Logger
	lease time.Duration

	mu        sync.Mutex
	started   bool
	handlers  map[string]*handler
	kinds     []string
	schedules []scheduled
	inFlight  map[string]int // running jobs of each kind

	wake     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	loops    sync.WaitGroup
	running  sync.WaitGroup
	jobsCtx  context.Context
	cancel   context.CancelCauseFunc
}

// New returns a queue on db. Call Migrate once before using it.
func New(db *sql.DB, opts Options) (*Queue, error) {
	if db == nil {
		return nil, errors.New("jobs: a database is required")
	}
	if opts.Dialect != Postgres && opts.Dialect != SQLite {
		return nil, errors.New("jobs: Options.Dialect must be Postgres or SQLite")
	}
	if opts.Workers <= 0 {
		opts.Workers = defaultWorkers
	}
	if opts.PollInterval <= 0 {
		opts.PollInterval = defaultPollInterval
	}
	if opts.KeepDead == 0 {
		opts.KeepDead = defaultKeepDead
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	q := &Queue{
		db: db, opts: opts, log: opts.Logger, lease: defaultLease,
		handlers: make(map[string]*handler),
		inFlight: make(map[string]int),
		wake:     make(chan struct{}, 1), stop: make(chan struct{}),
	}
	q.jobsCtx, q.cancel = context.WithCancelCause(context.Background())
	return q, nil
}

func (q *Queue) register(kind string, h *handler) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		panic("jobs: Handle after Start")
	}
	if q.handlers[kind] != nil {
		panic(fmt.Sprintf("jobs: %s already has a handler", kind))
	}
	q.handlers[kind] = h
	q.kinds = append(q.kinds, kind)
}

func (q *Queue) schedule(kind string, when Schedule, args []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		panic("jobs: Schedule after Start")
	}
	if slices.ContainsFunc(q.schedules, func(s scheduled) bool { return s.kind == kind }) {
		panic(fmt.Sprintf("jobs: %s already has a schedule", kind))
	}
	q.schedules = append(q.schedules, scheduled{kind, when, args})
}

// Wake makes this process look for due jobs now. It never blocks.
func (q *Queue) Wake() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Start begins running jobs in the background. It panics if called twice.
func (q *Queue) Start() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		panic("jobs: Start called twice")
	}
	q.started = true
	q.loops.Go(q.work)
	q.loops.Go(q.maintain)
}

// Stop takes no more jobs and waits for the running ones. When ctx ends first
// it cancels them, gives them back to the queue without using up an attempt,
// and returns an error. It fits serve.Options.OnShutdown.
func (q *Queue) Stop(ctx context.Context) error {
	q.stopOnce.Do(func() { close(q.stop) })
	idle := make(chan struct{})
	go func() {
		q.loops.Wait()
		q.running.Wait()
		close(idle)
	}()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
	}
	q.cancel(errStopped)
	select {
	case <-idle:
	case <-time.After(stopGrace):
		return fmt.Errorf("jobs: some jobs ignored cancellation: %w", ctx.Err())
	}
	return fmt.Errorf("jobs: canceled jobs that were still running: %w", ctx.Err())
}

var (
	errStopped   = errors.New("jobs: worker is stopping")
	errLeaseLost = errors.New("jobs: another worker took over this job")
)

func (q *Queue) stopping() bool {
	select {
	case <-q.stop:
		return true
	default:
		return false
	}
}

// claimPlan returns the kinds whose Concurrency leaves room for another job, and
// how many jobs to claim. All of these can be of one kind, so the kind with the
// least room sets the number. It is 0 if no kind has room.
func (q *Queue) claimPlan(free int) (kinds []string, limit int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if free <= 0 {
		return nil, 0
	}
	limit = free
	for _, kind := range q.kinds {
		most := q.handlers[kind].opts.Concurrency
		if most == 0 {
			kinds = append(kinds, kind)
		} else if room := most - q.inFlight[kind]; room > 0 {
			kinds = append(kinds, kind)
			limit = min(limit, room)
		}
	}
	if len(kinds) == 0 {
		return nil, 0
	}
	return kinds, limit
}

// work claims jobs whenever a worker is free.
func (q *Queue) work() {
	slots := make(chan struct{}, q.opts.Workers)
	for {
		select {
		case <-q.stop:
			return
		case slots <- struct{}{}:
		}
		free := 1
		for free < q.opts.Workers {
			select {
			case slots <- struct{}{}:
				free++
				continue
			default:
			}
			break
		}
		kinds, limit := q.claimPlan(free)
		if limit == 0 {
			for range free {
				<-slots
			}
			select {
			case <-q.stop:
				return
			case <-q.wake:
			case <-time.After(q.opts.PollInterval):
			}
			continue
		}
		// Stopping must not interrupt a claim: the jobs would stay leased.
		ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
		jobs, err := q.claimKinds(ctx, kinds, limit)
		cancel()
		if err != nil {
			q.log.Error("jobs: claim failed", "error", err)
		}
		for range free - len(jobs) {
			<-slots
		}
		if len(jobs) > 0 {
			q.mu.Lock()
			for _, c := range jobs {
				q.inFlight[c.kind]++
			}
			q.mu.Unlock()
		}
		for _, c := range jobs {
			q.running.Go(func() {
				defer func() {
					q.mu.Lock()
					q.inFlight[c.kind]--
					capped := q.handlers[c.kind].opts.Concurrency > 0
					q.mu.Unlock()
					<-slots
					if capped {
						q.Wake()
					}
				}()
				_ = q.run(q.jobsCtx, c)
			})
		}
		if err == nil && len(jobs) == limit {
			continue
		}
		select {
		case <-q.stop:
			return
		case <-q.wake:
		case <-time.After(q.opts.PollInterval):
		}
	}
}

// maintain fires schedules and deletes old dead jobs.
func (q *Queue) maintain() {
	var purged time.Time
	for !q.stopping() {
		ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
		if len(q.schedules) > 0 {
			if err := q.runSchedules(ctx); err != nil {
				q.log.Error("jobs: schedule failed", "error", err)
			}
		}
		if q.opts.KeepDead > 0 && time.Since(purged) > time.Hour {
			if _, err := q.exec(ctx, q.db, `DELETE FROM weft_jobs WHERE dead_at < NOW - ?`, q.opts.KeepDead.Milliseconds()); err != nil {
				q.log.Error("jobs: purge failed", "error", err)
			}
			purged = time.Now()
		}
		cancel()
		select {
		case <-q.stop:
		case <-time.After(q.opts.PollInterval):
		}
	}
}

// run runs one claimed job and records the outcome. It returns the handler's
// error.
func (q *Queue) run(ctx context.Context, c claimed) error {
	h := q.handlers[c.kind]
	log := q.log.With("job", c.id, "kind", c.kind, "attempt", c.attempt)
	if c.attempt > h.opts.MaxAttempts {
		// Every attempt ended with the process, so no error was recorded.
		err := errors.New("the worker stopped during the last attempt")
		log.Error("jobs: job is dead", "error", err)
		q.record(log, func(ctx context.Context) error { return q.bury(ctx, c, err) })
		return err
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	finished := make(chan struct{})
	var heartbeat sync.WaitGroup
	heartbeat.Go(func() { q.keepLease(c, cancel, finished) })
	jobCtx, cancelTimeout := context.WithTimeout(context.WithValue(ctx, jobKey{}, Job{
		ID: c.id, Kind: c.kind, Attempt: c.attempt, MaxAttempts: h.opts.MaxAttempts, Created: time.UnixMilli(c.created),
	}), h.opts.Timeout)
	err := call(jobCtx, h, c.args)
	cancelTimeout()
	close(finished)
	heartbeat.Wait()

	switch cause := context.Cause(ctx); {
	case err == nil:
		q.record(log, func(ctx context.Context) error { return q.complete(ctx, c) })
	case errors.Is(cause, errLeaseLost):
		log.Warn("jobs: lost the lease; another worker has the job", "error", err)
	case errors.Is(cause, errStopped):
		log.Info("jobs: stopped before finishing; the job will run again")
		q.record(log, func(ctx context.Context) error { return q.release(ctx, c) })
	case isPermanent(err) || c.attempt >= h.opts.MaxAttempts:
		log.Error("jobs: job is dead", "error", err)
		q.record(log, func(ctx context.Context) error { return q.bury(ctx, c, err) })
	default:
		wait := h.opts.Backoff(c.attempt)
		log.Warn("jobs: attempt failed", "error", err, "retry_in", wait)
		q.record(log, func(ctx context.Context) error { return q.retryLater(ctx, c, wait, err) })
	}
	return err
}

func call(ctx context.Context, h *handler, args string) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("panic: %v\n%s", value, debug.Stack())
		}
	}()
	return h.run(ctx, []byte(args))
}

// keepLease extends the lease while the handler runs and cancels the handler
// once the lease is gone, so that two workers do not run the job side by side.
func (q *Queue) keepLease(c claimed, cancel context.CancelCauseFunc, finished <-chan struct{}) {
	expires := time.Now().Add(q.lease)
	for {
		select {
		case <-finished:
			return
		case <-time.After(q.lease / 4):
		}
		asked := time.Now()
		ctx, done := context.WithTimeout(context.Background(), q.lease/4)
		held, err := q.extend(ctx, c)
		done()
		switch {
		case err == nil && held:
			expires = asked.Add(q.lease)
		case err == nil, time.Now().After(expires.Add(-q.lease / 4)):
			cancel(errLeaseLost)
			return
		}
	}
}

// record writes an outcome, trying again on a brief database failure. If it
// never succeeds, the lease ends and the job runs again.
func (q *Queue) record(log *slog.Logger, write func(context.Context) error) {
	var err error
	for _, wait := range []time.Duration{0, 100 * time.Millisecond, time.Second} {
		time.Sleep(wait)
		ctx, cancel := context.WithTimeout(context.Background(), databaseTimeout)
		err = write(ctx)
		cancel()
		if err == nil {
			return
		}
	}
	log.Error("jobs: could not record the outcome; the job will run again", "error", err)
}

// RunDue runs every due job one after another in the calling goroutine,
// including jobs that those jobs enqueue, and returns the errors of failed
// attempts. It is meant for tests and does not need Start.
func (q *Queue) RunDue(ctx context.Context) error {
	var errs []error
	for {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		jobs, err := q.claim(ctx, 1)
		if err != nil {
			return errors.Join(append(errs, fmt.Errorf("jobs: claim: %w", err))...)
		}
		if len(jobs) == 0 {
			return errors.Join(errs...)
		}
		if err := q.run(ctx, jobs[0]); err != nil {
			errs = append(errs, fmt.Errorf("jobs: %s: %w", jobs[0].kind, err))
		}
	}
}

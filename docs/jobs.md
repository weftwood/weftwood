# Background jobs

The `jobs` package runs work outside the request: sending email, calling other
services, cleaning up at night. Jobs are stored in your app's own database, so
there is no queue server to run. It supports PostgreSQL 14+ and SQLite 3.35+
through `database/sql`, with whichever driver your app uses.

## Set up

```go
type WelcomeEmail struct{ UserID string }

var SendWelcome = jobs.NewKind[WelcomeEmail]("send-welcome", jobs.KindOptions{})

queue, err := jobs.New(db, jobs.Options{Dialect: jobs.Postgres})
err = queue.Migrate(ctx) // creates weft_jobs and weft_job_schedules

SendWelcome.Handle(queue, func(ctx context.Context, args WelcomeEmail) error {
    return sendWelcome(ctx, args.UserID)
})
queue.Start()

err = serve.Run(handler, serve.Options{OnShutdown: func(ctx context.Context) error {
    return errors.Join(queue.Stop(ctx), db.Close())
}})
```

A complete version that sends mail is in
[example_test.go](../jobs/example_test.go). If you use a migration tool, take
the SQL from `jobs.Schema()` instead of calling `Migrate`.

Workers run in the web process by default. To run them separately, build a
second program that registers the handlers and calls `Start`, and leave `Start`
out of the web app.

## Add a job

```go
id, err := SendWelcome.Enqueue(ctx, queue, WelcomeEmail{UserID: user.ID})
```

To store the job together with other data, pass `queue.In(tx)`. The job then
exists only if the transaction commits: no welcome email for a sign-up that was
rolled back, and none forgotten when the process dies right after the commit.

| Option | Effect |
| --- | --- |
| `jobs.At(t)`, `jobs.After(d)` | Run later |
| `jobs.Unique(key)` | Skip if one with this kind and key is waiting or running; the returned ID is then empty |

Arguments are stored as readable JSON until the job is done. Store IDs rather
than large values, and never a password or a login token.

To store many jobs of the same kind in fewer round trips, use `EnqueueMany`:

```go
ids, err := SendWelcome.EnqueueMany(ctx, queue, []jobs.Item[WelcomeEmail]{
    {Args: WelcomeEmail{UserID: a.ID}, Options: []jobs.Option{jobs.Unique("welcome:" + a.ID)}},
    {Args: WelcomeEmail{UserID: b.ID}, Options: []jobs.Option{jobs.Unique("welcome:" + b.ID)}},
})
```

`ids` has one entry per item, empty where `jobs.Unique` skipped a duplicate (including an
earlier item in the same batch). Large batches are split into chunks of 500 rows in one
transaction; pass `queue.In(tx)` to use your own transaction. The jobs of a batch can run in
any order.

### Cancel a job

A job that still waits can be cancelled, such as a reminder for a meeting that was
called off. Use the ID from `Enqueue`, or the key of a `jobs.Unique` job:

```go
cancelled, err := queue.Cancel(ctx, id)
cancelled, err = Reminder.CancelUnique(ctx, queue.In(tx), "meeting:7")
```

The result is `false` if no such job waits. A job that runs already is not stopped.

### Limit one kind of job

Slow jobs can take all `Workers`, and then quick ones such as emails wait. `Concurrency` limits
how many jobs of one kind run at once in each process:

```go
var Export = jobs.NewKind[ExportArgs]("export", jobs.KindOptions{Concurrency: 2})
```

## Failures

A job that returns an error or panics runs again after 1s, 16s, 81s, 4m, 10m
and so on: 15 attempts over about a day and a half. Change this per kind with
`KindOptions.MaxAttempts` and `Backoff`. `Timeout` (default 5m) ends the
handler's context.

Return `jobs.Permanent(err)` when another attempt cannot help:

```go
if err := mailer.Send(ctx, msg); mail.IsPermanent(err) {
    return jobs.Permanent(err)
}
```

After its last attempt a job is *dead*. It stays for 30 days (`KeepDead`) with
its last error. `queue.Dead` lists dead jobs, `Revive` runs one again, and
`Discard` deletes it. To act on every dead job of one kind at once, call
`SendWelcome.ReviveDead(ctx, queue)` or `SendWelcome.DiscardDead(ctx, queue)`:

- `ReviveDead` skips dead jobs whose `Unique` key matches a waiting or running job.
  When several dead jobs share a `Unique` key, only the newest one is revived.
- On PostgreSQL, if another process adds a job with a conflicting `Unique` key at the
  same moment, `ReviveDead` retries the update a few times to skip it; under continuous
  concurrent inserts of conflicting keys it can still return a unique-conflict error.

Each failed attempt is logged as a warning and each dead job as an error, without the
arguments.

### A job can run twice

Each job runs *at least* once. If a process dies after the work but before
recording it, or the database is unreachable for a while, the job runs again.
Make handlers safe to repeat: check whether the work is already done, or pass
the job's ID, which is the same on every attempt, as an idempotency key:

```go
job, _ := jobs.Current(ctx)
```

A running job is leased for one minute and renewed while it runs. When a
process dies, another takes over its jobs within about a minute.

## Schedules

```go
CleanUp.Schedule(queue, jobs.Daily(3, 30, time.UTC), struct{}{})
Digest.Schedule(queue, jobs.Weekly(time.Monday, 8, 0, time.UTC), struct{}{})
Invoice.Schedule(queue, jobs.Monthly(1, 0, 0, time.UTC), struct{}{})
Refresh.Schedule(queue, jobs.Every(15*time.Minute), struct{}{})
```

`Monthly` takes day 1 through 31; in shorter months it runs on the last day of
the month. However many servers run, each time is enqueued once. A time is
skipped while the previous job is unfinished, and times missed while nothing
ran are made up by one job. For anything else, such as weekdays only, implement
`jobs.Schedule`.

## Deploys

`Stop` finishes running jobs. When the shutdown time is up it cancels their
context and puts them back in the queue, without using up an attempt.

During a rolling deploy, a server takes only the kinds it has a handler for, so
new kinds wait for new servers. Old servers may still receive jobs with new
arguments, so add fields rather than changing their meaning.

## Watch it

`queue.Stats` returns the number of due, waiting, running and dead jobs, and
`Lag`, the time the oldest due job has waited. An alert on `Lag` and `Dead`
covers most problems.

## Tests

`queue.RunDue(ctx)` runs everything that is due in the calling goroutine and
returns the errors, so a test needs no waiting:

```go
signUp(ctx, "ada@example.com")
if err := queue.RunDue(ctx); err != nil {
    t.Fatal(err)
}
```

## SQLite

Open the database in WAL mode with a busy timeout, or concurrent writes fail
with "database is locked". With `modernc.org/sqlite`:

```go
db, err := sql.Open("sqlite", "file:app.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate")
// ...
db.SetMaxOpenConns(8)
```

`_txlock=immediate` matters for transactions that read before they write.

Without `SetMaxOpenConns`, many requests at once each open a connection with a cache of its
own, which makes them several times slower and takes more memory. With it, code that holds
one connection must not ask for a second, because requests that all do so wait for each
other forever: inside a transaction use `tx` and not `db`, and read all rows before the next
query.

## Limits

- Workers look for new jobs once a second (`PollInterval`). Jobs added by the
  same process outside a transaction, or followed by `queue.Wake()`, start at
  once.
- There are no priorities. `Workers` (default 10) and the `Concurrency` of a kind
  limit what one process runs at once. There is no limit across processes.
- A handler that ignores its context cannot be stopped and occupies a worker.

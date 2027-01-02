# Rate limits

The `ratelimit` package limits how often something may happen: login attempts,
emails, invites, calls to a paid service. [`weft add auth`](auth.md) uses it.

```go
var invites = ratelimit.Memory(20, time.Hour) // 20 per user each hour

func action(r *http.Request, _ Params, form Form, errs *route.FormErrors) error {
    wait, err := invites.Take(r.Context(), user.ID)
    if err != nil {
        return err
    }
    if wait > 0 {
        errs.SetForm("Too many invites. Please try again later.")
        return nil
    }
    return sendInvite(r.Context(), form.Email)
}
```

Call `Take` *before* the work. It counts and decides in one step, so requests that
arrive together cannot slip through. Counting afterwards would let them all in.
`Reset` forgets a key, for example after a successful login.

A key's window starts with its first event. Refused events do not extend it.
Around the end of a window, almost twice the limit can get through in a short time.

## Several servers

`Memory` counts on each server alone and forgets on a restart. To share the counts,
keep them in your app's PostgreSQL 14+ or SQLite 3.35+ database:

```go
limits, err := ratelimit.New(db, ratelimit.Postgres)
err = limits.Migrate(ctx) // creates weft_rate_limits

invites := limits.Limiter("invites", 20, time.Hour)
```

With `weft add auth`, set `AuthConfig.Limits` to `limits.Limiter`.

- Limiters with the same name share their counts.
- `Take` runs one statement. Time comes from the database, so the servers' clocks
  do not matter.
- Keys are stored as SHA-256 hashes, not as plain emails or addresses. Someone who
  has the table can still test guesses against them.
- Ended windows are deleted about once a minute.
- If the database fails, `Take` returns the error. Refuse the request then, or
  the limit is gone exactly when the server is struggling.
- Open a SQLite database [as for background jobs](jobs.md#sqlite), or events at the
  same moment can fail.
- If you use a migration tool, take the SQL from `ratelimit.Schema()`.

## Choosing a key

- **IP address:** `r.RemoteAddr` is your proxy's address when there is one. Read the
  visitor's from the header that your proxy sets, and no other: visitors can send
  any header. For IPv6, use the /64 network, because one customer can use every
  address in it. The auth recipe does this.
- **Account:** a limit on the account alone lets anyone lock its owner out. The
  auth recipe counts logins by address and email together.

This does not stop a flood of traffic, which still reaches your app. Limit that at
your proxy or CDN.

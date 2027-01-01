# Sessions and authentication

Weftwood provides stdlib-only building blocks for cookie sessions and password
authentication so SaaS applications keep zero third-party Go dependencies:

- [`session`](../session/session.go) — generic, encrypted, authenticated cookie
  sessions (`AES-256-GCM` with `HKDF-SHA256` key derivation, rotation, server-enforced
  expiration, and automatic `__Host-` prefixing over HTTPS).
- [`password`](../password/password.go) — `PBKDF2-HMAC-SHA256` password hashing
  in PHC format with constant-time comparison, rehash detection, and
  timing-equalized verification for unknown users.
- [`token`](../token/token.go) — expiring, encrypted tokens for links in emails,
  single-use without storing anything.
- [`route.LocalPath`](../route/theme.go) — open-redirect validation for `?next=`
  return paths.
- `weft add auth` — a copy-in recipe that installs signup by email, login,
  password reset and POST-only logout routes alongside UI kit components. See the runnable
  [auth example](../examples/auth/main.go).

## Quick start

```sh
weft add auth
weft gen
weft build
```

`weft add auth` copies the UI kit form components (`input`, `button`, `label`,
`card`, `field-error`) into `components/`, the [email](mail.md) components into
`emails/`, and installs:

- `app/auth.go` — `User`, `UserStore`, `Session`, `AuthConfig`, `WithAuth`,
  `LoadUser`, and `RequireUser`
- `app/auth_email.go` — the emails, their links and limits
- `app/(auth)/signup/page.weft` — asks for an email address and sends a link
- `app/(auth)/signup/confirm/page.weft` — opened from that link: chooses a
  password, creates the account and signs in
- `app/(auth)/login/page.weft` — timing-equalized verify, session renewal,
  `?next=` validation, and 429 rate limiting
- `app/(auth)/forgot-password/page.weft`, `app/(auth)/reset-password/page.weft` —
  request a link and choose a new password
- `app/(auth)/logout/page.weft` — POST-only logout action (`GET` returns `405`
  with `Allow: POST`)
- `emails/auth.weft` — the four emails

Every page works without JavaScript.

Wrap the routes with the dependencies:

```go
sessions, err := session.New[app.Session](session.Options{Keys: keys})
tokens, err := token.New(token.Options{Keys: keys}) // the same keys are fine
sender, err := mail.NewSMTP(mail.SMTPOptions{ /* see mail.md */ })

handler := app.WithAuth(app.Routes(routeOptions), app.AuthConfig{
    Users:    users, // your UserStore
    Sessions: sessions,
    Tokens:   tokens,
    Mail:     sender,
    BaseURL:  os.Getenv("WEFT_BASE_URL"), // https://example.com
})
```

`weft dev` sets `WEFT_BASE_URL` to its own address if it is unset, and shows the
emails at `/__weft/mail`.

Protect any route subtree by placing pages inside a route group with a layout
loader that calls `RequireUser(r)`:

```go
// app/(protected)/layout.weft
package app

import "net/http"

type Data = User

func load(r *http.Request, _ Params) (Data, error) {
    return RequireUser(r)
}

component Layout() {
    {children}
}
```

Because layout loaders run before nested page loaders and before actions, every
GET and POST beneath `app/(protected)/` is automatically guarded. Unauthenticated
requests receive a `303 See Other` redirect to `/login?next=<validated path>`.

## Signup and password reset

Signup starts with the address. The account is created only when someone opens
the link sent to it and chooses a password, so every account has a confirmed
address, and nobody can register someone else's address with a password of their
own. If the address already has an account, its owner gets an email saying so,
with links to sign in or choose a new password.

| Link | Works for | Stops working when |
| --- | --- | --- |
| Create account | 24 hours | The account exists |
| Choose a new password | 1 hour | The password or session version changes, so after its first use |

Opening a link changes nothing, because mail scanners open links too. Only
posting the form does. A reset signs the user in, signs out all other devices
and sends a notice to the address.

No table is needed. A reset link contains the user ID and a digest of the
current password hash and session version, encrypted. `UserStore.SetPassword`
makes the last check: it must compare the old hash and version in the same
`UPDATE` that writes the new ones, or two requests at the same moment could both
use a link.

### Send with background jobs

By default emails are sent from memory after the response. A restart or a mail
server failure loses them, and the visitor has to ask again. In production, use
a [background job](jobs.md), which retries:

```go
var SendAuthEmail = jobs.NewKind[app.AuthEmail]("auth-email", jobs.KindOptions{})

cfg := app.AuthConfig{ /* as above */ }
SendAuthEmail.Handle(queue, func(ctx context.Context, m app.AuthEmail) error {
    err := cfg.DeliverEmail(ctx, m)
    if mail.IsPermanent(err) {
        return jobs.Permanent(err)
    }
    return err
})
cfg.QueueEmail = func(ctx context.Context, m app.AuthEmail) error {
    _, err := SendAuthEmail.Enqueue(ctx, queue, m)
    return err
}
```

The job holds the kind of email and the address, never a link. The link is made
when the email is sent, so its time starts then.

### Update an existing install

`weft update auth` adds the new files and updates the ones you have not
changed. Then:

1. Replace `UserStore.UpdatePasswordHash` with `SetPassword` (see
   [below](#plugging-in-a-database-backed-userstore)).
2. Set `Tokens`, `Mail` and `BaseURL` in `AuthConfig`. `WithAuth` panics at
   startup if one is missing.
3. If you set `Limiter` or `EmailLimiter` in `AuthConfig`, replace them with
   `Limits` (see [below](#rate-limiting)).
4. Accounts made by the old signup page have addresses nobody confirmed. A
   password reset confirms the address.

## Threat model

### What these building blocks cover

- **Cookie confidentiality and integrity:** Every cookie is encrypted with
  AES-256-GCM using a fresh random 96-bit nonce and bound to its wire cookie
  name via associated data (AAD), preventing forgery, tampering, and swapping
  values across cookies or between HTTP and HTTPS.
- **Session fixation:** Every session carries a random 128-bit ID. Calling
  `Store.Renew` on login and signup always issues a fresh ID and fresh
  expiration timestamps.
- **Cookie theft and tossing:** Cookies default to `HttpOnly`, `SameSite=Lax`,
  `Path=/`, `Secure` on HTTPS (via `route.IsHTTPS`), and the `__Host-` name
  prefix on HTTPS so sibling subdomains cannot overwrite or scope-shadow them.
- **Cross-site request forgery (CSRF):** Wrap your handler with
  `http.NewCrossOriginProtection()` alongside `SameSite=Lax` and POST-only
  mutations (including `/logout`).
- **Open redirects:** `?next=` values are validated with `route.LocalPath`,
  rejecting protocol-relative URLs (`//evil.example`), backslashes, schemes,
  hosts, spaces, and control characters.
- **Account enumeration on signup and reset:** The pages answer the same way
  whether or not an account exists. The account is looked up in the background,
  so the response time does not tell either.
- **Stolen or forged email links:** Tokens are encrypted with AES-256-GCM, bound
  to one purpose, and expire. Links start with `AuthConfig.BaseURL`, never the
  request's `Host`. Pages with a token send `Referrer-Policy: same-origin` and
  `Cache-Control: private, no-store`.
- **Email flooding:** By default 3 emails per address and 30 per IP address every
  15 minutes. Over the first limit the page answers as usual without sending;
  over the second it returns `429`.
- **Account enumeration on login:** Unknown emails run `password.VerifyDummy`
  with the same iteration count as real accounts and return the exact same `422`
  form error (`Invalid email or password.`).
- **Password guessing:** 5 attempts per IP address and email every 15 minutes, then
  `429 Too Many Requests` with `Retry-After`. Each attempt is counted before its
  password is checked, so guesses sent at once do not get around the limit. An
  IPv6 address counts as its /64 network.
- **Password hashing DoS:** Inputs longer than 1024 bytes are rejected before
  key derivation, and stored iteration counts are bounded during parsing.

### What remains the application's responsibility

- **TLS termination and HSTS:** Serve production traffic over HTTPS, enable
  `StrictTransportSecurity` in `route.SecureHeaders`, and opt into
  `route.TrustProxyProto` only when behind a trusted TLS-terminating proxy
  (see [security.md](security.md)).
- **Very sensitive pages:** Pages are `private, no-cache` by default, so CDNs and
  shared proxies never store them. Add `route.CacheControl(r, route.NoStore)` to pages
  that must not reach the disk of the visitor's browser either, such as bank statements.
  Links to them cannot be [loaded ahead](navigation.md#prefetching), so use it only
  where you need it (see [caching.md](caching.md)).
- **Limits behind a proxy or on several servers:** Limits count by `r.RemoteAddr`.
  Behind a reverse proxy every visitor shares the proxy's address, so five bad
  attempts lock an email out for everyone, and 30 emails in 15 minutes stop
  signups and resets for everyone. Set `AuthConfig.ClientIP` to read the address
  from your proxy's trusted header. By default each server counts alone. With
  several, set `AuthConfig.Limits`; see [rate limits](#rate-limiting).
- **Tokens in access logs:** Links carry their token in the query string. Leave
  the query out of the access logs of `/signup/confirm` and `/reset-password`,
  or keep the logs private: a reset link works for an hour if unused.
- **Login CPU cost:** each login attempt runs a 600,000-iteration PBKDF2
  (tens of milliseconds of CPU). The recipe limits attempts per `(IP, email)`,
  so put a per-IP request limit at your proxy or edge too.
- **Other account features:** MFA / passkeys, OAuth/OIDC, changing the email
  address, CAPTCHAs, and authorization/RBAC are application concerns. If you add
  MFA, ask for it after a password reset too: `reset-password` signs the user in.

## Key management and rotation

`session.Options.Keys` accepts one or more master secrets, each at least 32
bytes long (weak all-identical-byte keys are rejected at startup). Each secret
is expanded into an AES-256-GCM key via `HKDF-SHA256` with the fixed info label
`weftwood-session-aes256gcm-v1`.

Generate a production key with 256 bits of entropy:

```sh
openssl rand -base64 32
```

Store keys in your deployment secret manager and pass them via environment
variables (such as `WEFT_SESSION_KEYS` in [examples/auth/main.go](../examples/auth/main.go)).
Never commit production keys to source control.

`weft dev` sets `WEFT_SESSION_KEYS` to a random key if it is unset or empty. The key
changes only when you start `weft dev` again, so a Go edit does not sign you out.

To rotate keys with zero downtime:

1. Generate a new 32-byte key and prepend it to `Options.Keys`:
   `Keys: [][]byte{newKey, oldKey}`.
2. Deploy. New writes and sliding refreshes encrypt with `Keys[0]` (`newKey`),
   while reads try `newKey` then `oldKey`.
3. Once `Options.MaxAge` has elapsed, every session encrypted with `oldKey` has
   expired server-side. Remove `oldKey` and deploy again.

## Cookie choices, revocation, and rate limiting

### Cookie defaults and `__Host-`

By default (`Domain == ""`, `Path == "/"`), `session.Store` automatically
prepends `__Host-` on HTTPS requests (`route.IsHTTPS(r) == true`), emitting:

```http
Set-Cookie: __Host-weft_session=<value>; Path=/; Max-Age=86400; HttpOnly; Secure; SameSite=Lax
```

On plain HTTP (such as `http://127.0.0.1:8080` during local development),
browsers reject `__Host-` cookies, so `Store` uses the unprefixed name without
`Secure`. Because the wire cookie name is passed as AES-GCM associated data, an
HTTP cookie value can never be replayed into an HTTPS `__Host-` cookie.

If you explicitly set `Domain` or a non-root `Path`, automatic `__Host-`
prefixing is disabled. Passing an explicit `__Host-` name together with a
non-empty `Domain` or non-`/` `Path` returns an error from `session.New`.

### Size limit and expiry

`Store.Save` and `Store.Renew` enforce a 4096-byte limit on the serialized
`Set-Cookie` header (`session.ErrCookieTooLarge`). Keep session payloads small:
store only a user ID and session version, not profile fields or permission
lists.

Expiration is enforced server-side inside the authenticated payload (`iat`,
`exp`, and optional `idle`), not just via browser `Max-Age`. Enabling
`Options.IdleTimeout` slides the idle deadline forward on activity (via
`route.SetCookie` on routed requests, or `GetResponse` on plain handlers) while
still enforcing the absolute `MaxAge` cap. The cookie is re-issued only after a
tenth of the idle window (at least one second) has passed, so busy sessions do
not send a `Set-Cookie` header on every response.

### Revocation patterns

Stateless cookies cannot be deleted from a user's browser from the server, so
revocation combines the encrypted cookie with a lightweight server-side check in
your layout loader:

1. **Per-user `SessionVersion` (used in the auth recipe and example):** Store
   an integer `session_version` column on your users table and include it in
   `app.Session`. On every protected request, `LoadUser` checks
   `user.SessionVersion == sess.SessionVersion` and clears the cookie if they
   differ. A password reset increments it, which revokes every older cookie. Do
   the same when you disable an account or offer "Sign out all devices".
2. **Per-session revocation via session ID:** Call `Store.GetMeta(r)` to read
   `meta.ID` (the random 128-bit hex session ID). Record active or revoked IDs
   in your database and check `meta.ID` in the layout loader when you need to
   revoke individual devices.

### Rate limiting

The recipe limits logins per address and email, and emails per address and per
email, with the [ratelimit](ratelimit.md) package. A successful login or password
reset clears its count. Counts are kept in memory unless you share them through
your database:

```go
limits, err := ratelimit.New(db, ratelimit.Postgres)
err = limits.Migrate(ctx)

cfg.Limits = limits.Limiter
```

To change a number, edit the calls to `limits` in `app/auth.go`. For another store,
such as Redis, return your own `ratelimit.Limiter`.

## Why PBKDF2-HMAC-SHA256

Modern password hashing often uses Argon2id, which in Go lives in
`golang.org/x/crypto/argon2`. To preserve Weftwood's zero-third-party-dependency
guarantee for compiled app binaries, the `password` package uses Go's standard
library `crypto/pbkdf2` with HMAC-SHA256:

- **Default cost:** 600,000 iterations (OWASP 2023 recommendation), 16-byte
  random salt, 32-byte derived key.
- **Format:** PHC-style `$pbkdf2-sha256$i=600000$<base64-salt>$<base64-hash>`.
- **Automatic upgrades:** `password.Verify` returns `needsRehash == true` when a
  matching hash uses weaker parameters than the current default. The login
  action re-hashes and calls `UserStore.SetPassword` transparently.
- **Policy (NIST SP 800-63B):** `Hash` enforces no composition rules (mixed
  case, symbols, etc.) and only rejects inputs longer than `password.MaxBytes`
  (1024 bytes). Applications enforce minimum length during signup using
  `password.MinLength` (8).

## Plugging in a database-backed `UserStore`

Replace `MemoryUserStore` with a `database/sql` implementation (for example
PostgreSQL with your preferred driver):

```go
type SQLUserStore struct {
    db *sql.DB
}

func (s *SQLUserStore) FindByID(ctx context.Context, id string) (app.User, bool, error) {
    var u app.User
    err := s.db.QueryRowContext(ctx,
        `SELECT id, email, password_hash, session_version FROM users WHERE id = $1`, id,
    ).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.SessionVersion)
    if errors.Is(err, sql.ErrNoRows) {
        return app.User{}, false, nil
    }
    return u, err == nil, err
}

func (s *SQLUserStore) FindByEmail(ctx context.Context, email string) (app.User, bool, error) {
    var u app.User
    err := s.db.QueryRowContext(ctx,
        `SELECT id, email, password_hash, session_version FROM users WHERE email = $1`, email,
    ).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.SessionVersion)
    if errors.Is(err, sql.ErrNoRows) {
        return app.User{}, false, nil
    }
    return u, err == nil, err
}

func (s *SQLUserStore) Create(ctx context.Context, email, passwordHash string) (app.User, error) {
    var u app.User
    err := s.db.QueryRowContext(ctx,
        `INSERT INTO users (email, password_hash, session_version)
         VALUES ($1, $2, 1)
         RETURNING id, email, password_hash, session_version`,
        email, passwordHash,
    ).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.SessionVersion)
    if isUniqueViolation(err) {
        return app.User{}, app.ErrEmailTaken
    }
    return u, err
}

func (s *SQLUserStore) SetPassword(ctx context.Context, user app.User, passwordHash string, sessionVersion int) (bool, error) {
    res, err := s.db.ExecContext(ctx,
        `UPDATE users SET password_hash = $1, session_version = $2
         WHERE id = $3 AND password_hash = $4 AND session_version = $5`,
        passwordHash, sessionVersion, user.ID, user.PasswordHash, user.SessionVersion,
    )
    if err != nil {
        return false, err
    }
    n, err := res.RowsAffected()
    return n == 1, err
}

// RevokeSessions invalidates all active cookies for a user.
func (s *SQLUserStore) RevokeSessions(ctx context.Context, id string) error {
    _, err := s.db.ExecContext(ctx,
        `UPDATE users SET session_version = session_version + 1 WHERE id = $1`, id,
    )
    return err
}
```

Ensure `users.email` has a `UNIQUE` constraint and normalize emails (lowercase +
trim) before querying or inserting, as the auth recipe does.

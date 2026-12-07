# Sessions and authentication

Weftwood provides stdlib-only building blocks for cookie sessions and password
authentication so SaaS applications keep zero third-party Go dependencies:

- [`session`](../session/session.go) — generic, encrypted, authenticated cookie
  sessions (`AES-256-GCM` with `HKDF-SHA256` key derivation, rotation, server-enforced
  expiration, and automatic `__Host-` prefixing over HTTPS).
- [`password`](../password/password.go) — `PBKDF2-HMAC-SHA256` password hashing
  in PHC format with constant-time comparison, rehash detection, and
  timing-equalized verification for unknown users.
- [`route.LocalPath`](../route/theme.go) — open-redirect validation for `?next=`
  return paths.
- `weft add auth` — a copy-in recipe that installs login, signup, POST-only
  logout routes, and `app/auth.go` alongside UI kit components. See the runnable
  [auth example](../examples/auth/main.go).

## Quick start

```sh
weft add auth
weft gen
weft build
```

`weft add auth` copies the UI kit form components (`input`, `button`, `label`,
`card`, `field-error`) into `components/` and installs:

- `app/auth.go` — `User`, `UserStore`, `Session`, `currentUser`, `WithAuth`,
  `LoadUser`, `RequireUser`, and `MemoryRateLimiter`
- `app/(auth)/login/page.weft` — native HTML login form with timing-equalized
  verify, session renewal, `?next=` validation, and 429 rate limiting
- `app/(auth)/signup/page.weft` — native HTML signup form using `password.Hash`
- `app/(auth)/logout/page.weft` — POST-only logout action (`GET` returns `405`
  with `Allow: POST`)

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
- **Account enumeration on login:** Unknown emails run `password.VerifyDummy`
  with the same iteration count as real accounts and return the exact same `422`
  form error (`Invalid email or password.`).
- **Credential stuffing / brute force (single process):** The recipe includes a
  bounded in-memory per-`(IP, email)` limiter that responds with `429 Too Many
  Requests` and `Retry-After`.
- **Password hashing DoS:** Inputs longer than 1024 bytes are rejected before
  key derivation, and stored iteration counts are bounded during parsing.

### What remains the application's responsibility

- **TLS termination and HSTS:** Serve production traffic over HTTPS, enable
  `StrictTransportSecurity` in `route.SecureHeaders`, and opt into
  `route.TrustProxyProto` only when behind a trusted TLS-terminating proxy
  (see [security.md](security.md)).
- **Shared caching:** Send `Cache-Control: private, no-store` on authenticated
  HTML responses so CDNs and shared proxies never cache user-specific pages.
- **Distributed rate limiting and proxy IPs:** `MemoryRateLimiter` is local to
  one Go process and keys on `r.RemoteAddr` by default. Behind a reverse proxy
  every visitor shares the proxy's address, so set `AuthConfig.ClientIP` to
  read the client IP from your proxy's trusted header. Otherwise five bad
  attempts lock an email out for everyone. Multi-instance deployments should
  also supply a shared `RateLimiter` (for example backed by Redis or Postgres).
- **Login CPU cost:** each login attempt runs a 600,000-iteration PBKDF2
  (tens of milliseconds of CPU). The recipe limits attempts per `(IP, email)`,
  so put a per-IP request limit at your proxy or edge too.
- **Account lifecycle features:** Email verification, password reset tokens,
  MFA / passkeys, OAuth/OIDC, signup abuse protection, and authorization/RBAC
  are application concerns. Note that the default signup form reports when an
  email is already registered; apps that require anti-enumeration on signup
  should switch to an email-verification-first flow.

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
   differ. Incrementing `session_version` on password change, account disable,
   or "Sign out all devices" immediately revokes every older cookie.
2. **Per-session revocation via session ID:** Call `Store.GetMeta(r)` to read
   `meta.ID` (the random 128-bit hex session ID). Record active or revoked IDs
   in your database and check `meta.ID` in the layout loader when you need to
   revoke individual devices.

### Rate limiting

The recipe's `MemoryRateLimiter` limits failed logins per `(IP, email)` and
returns `429 Too Many Requests` with a `Retry-After` header before running
`password.Verify`. When its table is full it evicts the entry closest to
expiry, never the whole table, so flooding it with random emails cannot reset
another account's lockout. Implement the three-method `app.RateLimiter` interface
(`Allow`, `RecordFailure`, `Reset`) and pass it via `AuthConfig.Limiter` to
swap in a Redis or database-backed limiter.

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
  action re-hashes and calls `UserStore.UpdatePasswordHash` transparently.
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

func (s *SQLUserStore) UpdatePasswordHash(ctx context.Context, id, passwordHash string) error {
    _, err := s.db.ExecContext(ctx,
        `UPDATE users SET password_hash = $1 WHERE id = $2`, passwordHash, id,
    )
    return err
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

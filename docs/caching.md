# HTTP caching

Weftwood's router applies safe HTTP caching defaults to every routed HTML
response and handles conditional `ETag` / `304 Not Modified` revalidation
automatically. You never have to worry about a CDN or reverse proxy caching
per-user HTML by accident, while unchanged pages still save bandwidth on repeat
visits.

## Safe defaults

When a route does not set `Cache-Control` via `route.CacheControl` or
`route.Header(r)`, the router sets one based on the HTTP method and status:

| Response | Default `Cache-Control` | `ETag` / `304` |
| --- | --- | --- |
| `200` `GET` / `HEAD` page render | `private, no-cache` | Yes |
| `422` form validation re-render, `200` after `weft:add` or `weft:remove` | `private, no-cache` | No |
| `4xx` / `5xx` boundaries and fallbacks | `no-store` | No |
| Redirects (`route.Redirect`, action PRG `303`, trailing-slash `308`) | `no-store` | No |
| `405` Method Not Allowed, `400`/`413`/`415` form protocol errors | `no-store` | No |

### Why `private, no-cache` for `200` pages

Most server-rendered SaaS pages are personalized from a session cookie, a
theme cookie, or account permissions. Without an explicit `Cache-Control`
header, misconfigured CDNs and shared proxies can cache HTML meant for one user
and serve it to another, and browsers can apply heuristic caching that shows
stale state after a mutation.

- `private` forbids shared caches (CDNs, corporate proxies, reverse proxies)
  from storing the HTML.
- `no-cache` allows the user's browser to store the HTML locally, but requires
  it to revalidate with the origin (`If-None-Match`) before reusing it. If the
  rendered bytes are unchanged, the router responds with `304 Not Modified` and
  no body.

For pages containing sensitive data that should never even be written to the
browser's disk cache (for example banking views or authenticated screens in
shared-device environments), opt into `route.NoStore` or `"private, no-store"`:

```go
func load(r *http.Request, _ Params) (Data, error) {
    route.CacheControl(r, route.NoStore)
    return loadAccountData(r)
}
```

### Why `no-store` for everything else

Redirects (especially login redirects and action PRG `303` responses) and
`4xx`/`5xx` error pages must never be cached or revalidated. Defaulting them to
`no-store` prevents stale redirects and transient error responses from sticking
in browsers or proxies.

The form re-render after a `POST` is the exception: it uses `private, no-cache` without
an `ETag`. It answers a POST, which shared caches never reuse, and `no-store`
would make Back after a corrected submission show the browser's "Confirm Form
Resubmission" page instead of the form. Secret fields are never echoed into the
re-render.

## Helper API and opting into public caching

Use `route.CacheControl` and the policy helpers inside any layout or page
loader:

- `route.CacheControl(r, value)` sets `Cache-Control` for the current routed
  request. Passing `""` clears any value set by an ancestor layout so the
  router's default applies.
- `route.PrivateNoCache` (`"private, no-cache"`): private browser caching with
  revalidation.
- `route.NoStore` (`"no-store"`): forbid all caching and disable `ETag` / `304`.
- `route.Public(maxAge, staleWhileRevalidate)`: builds a public caching policy
  for unauthenticated marketing, landing, or documentation pages:
  - `route.Public(5*time.Minute, time.Hour)` ->
    `"public, max-age=300, stale-while-revalidate=3600"`
  - `route.Public(60*time.Second, 0)` -> `"public, max-age=60"`

```go
package app

import (
    "net/http"
    "time"

    "github.com/weftwood/weftwood/route"
)

func load(r *http.Request, _ Params) (Data, error) {
    route.CacheControl(r, route.Public(5*time.Minute, time.Hour))
    return loadPricingPage()
}
```

You can also set any custom policy directly with
`route.Header(r).Set("Cache-Control", ...)` (for example `"private, no-store"`
or `"public, max-age=60, s-maxage=3600"`). Values set by a loader follow the
same failure rollback rules as other route headers: if a page loader fails
unexpectedly or panics, its `Cache-Control` value is discarded before the `500`
error boundary is written.

### Cookie safety rule

The router refuses to emit a shared-cacheable `Cache-Control` header on any
response that also sets a `Set-Cookie` header (via `route.SetCookie` or
`route.Header(r).Add("Set-Cookie", ...)`).

If a layout or page sets a `public` (or bare `max-age` / `s-maxage`) policy
on a response that also emits `Set-Cookie`, the router rewrites `Cache-Control`
to `private` and strips `s-maxage`:

- `public, max-age=300, stale-while-revalidate=60` + `Set-Cookie` ->
  `private, max-age=300, stale-while-revalidate=60`
- `public, s-maxage=600, max-age=60` + `Set-Cookie` -> `private, max-age=60`
- `max-age=60` + `Set-Cookie` -> `private, max-age=60`
- `no-store` or `private, no-store` + `Set-Cookie` -> unchanged

This guarantees a marketing page that accidentally inherits a session-refresh
or flash cookie from an enclosing layout can never leak that `Set-Cookie`
header into a CDN cache.

## `ETag` and `304 Not Modified`

Because Weftwood buffers the full HTML document before writing response
headers, the router computes a strong `ETag` for every `200` `GET` and `HEAD`
page render from the final body bytes:

- **Format:** A quoted, unpadded base64url encoding of the 128-bit truncated
  SHA-256 digest of the rendered HTML (for example
  `"47DEQpj8HBSa-_TImW-5JC"`). Hardware-accelerated SHA-256 hashes typical
  HTML pages at >3 GB/s with negligible overhead and cryptographic collision
  resistance.
- **Conditional requests (`If-None-Match`):** Following RFC 9110 Section
  13.1.2, the router evaluates `If-None-Match` using weak comparison:
  - `If-None-Match: *` matches any `200` `GET`/`HEAD` representation.
  - Comma-separated lists and multiple `If-None-Match` header lines are
    supported, including commas inside quoted opaque-tags.
  - Weak client validators (`W/"..."`, case-sensitive `W/`) match strong
    server ETags with the same opaque-tag.
- **`304` response headers:** On a match, the router writes `304 Not Modified`
  with an empty body (for both `GET` and `HEAD`), preserves `ETag`,
  `Cache-Control`, `Vary`, `Set-Cookie`, and all other route headers, and
  omits `Content-Type` and `Content-Length` per RFC 9110 Section 15.4.5.
- **Opting out:** The router never sends `ETag` or returns `304` on non-`200`
  responses, on redirects, or when `Cache-Control` includes `no-store` (such
  as `route.NoStore` or `"private, no-store"`). You can also supply your own
  validator with `route.Header(r).Set("ETag", ...)` or suppress automatic ETag
  generation on a single route with `route.Header(r)["ETag"] = nil`.
- **Streamed pages:** Pages that stream late sections with `route.Go` / `await`
  (exceeding the 20 ms grace window) omit `ETag` and `Content-Length` and
  default to `private, no-cache`. Setting a public/shared `Cache-Control` or a
  custom `ETag` disables streaming so the page is buffered and cached normally.
  See [streaming](streaming.md).

## Compression and `Vary`

Pages of at least 1,400 bytes are gzipped when the request allows it, and
carry `Vary: Accept-Encoding` whether or not this response was compressed. The
`ETag` becomes weak (`W/"..."`) on a compressed response, because a strong
validator names exact bytes. Revalidation works across both forms. See
[deploy.md](deploy.md#compression) for how to turn compression off.

If your route varies its HTML on another request header, such as
`Accept-Language`, add it with `route.Header(r).Add("Vary", ...)`. Your values
are kept on both `200` and `304` responses.

## Interaction with hashed assets

Content-hashed static assets served by `assets.Build` under `/assets/` are
completely separate from routed HTML caching:

- `/assets/*` files are served with
  `Cache-Control: public, max-age=31536000, immutable` and
  `Vary: Accept-Encoding`.
- Routed HTML pages default to `Cache-Control: private, no-cache` with an
  `ETag`.

This pairing gives you instant deploys with minimal transfer cost: browsers
revalidate the HTML on navigation (receiving a fast `304` when nothing changed,
or a fresh `200` referencing new hashed asset URLs immediately after a deploy),
while unchanged CSS and JavaScript bundles stay cached in both the browser and
CDN for a year without revalidation.

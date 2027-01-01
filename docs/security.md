# Security headers and HTTPS detection

Weftwood relies on Go's standard library and strict browser defaults rather
than third-party security packages. Wrap your mounted application handler with
`route.SecureHeaders` and `http.NewCrossOriginProtection()`, and use
`route.IsHTTPS` as the single source of truth for transport security.

## `route.SecureHeaders`

`route.SecureHeaders(next, opts)` is a stdlib-only middleware that applies
baseline security headers without overwriting any header already set (or
explicitly suppressed with a `nil` slice) by an inner handler or outer
middleware:

| Header | Default | Option field |
| --- | --- | --- |
| `X-Content-Type-Options` | `nosniff` | `ContentTypeOptions` |
| `Referrer-Policy` | `strict-origin-when-cross-origin` | `ReferrerPolicy` |
| `Cross-Origin-Opener-Policy` | `same-origin` | `CrossOriginOpenerPolicy` |
| `X-Frame-Options` | `DENY` | `FrameOptions` |
| `Content-Security-Policy` | *(omitted)* | `ContentSecurityPolicy` |
| `Strict-Transport-Security` | *(omitted; HTTPS only)* | `StrictTransportSecurity` |

```go
const csp = "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(pages))
handler = route.SecureHeaders(handler, route.SecureHeadersOptions{
    ContentSecurityPolicy:   csp,
    StrictTransportSecurity: "max-age=63072000; includeSubDomains",
})
```

`Strict-Transport-Security` is emitted only when `StrictTransportSecurity` is
non-empty **and** `route.IsHTTPS(r)` is `true`, so plain-HTTP local
development servers never send HSTS.

`form-action` also counts for where a form leads in the end. If an action returns a
redirect to another site, such as a payment page or a sign-in provider, Chrome blocks it
and the visitor stays on the form. Add the site:
`form-action 'self' https://checkout.example.com`. With
[enhanced navigation](navigation.md#cross-origin-redirects-from-actions) the redirect works
without it, so you only see the problem when a form is sent without JavaScript. A link to
the other site needs nothing.

Because `SecureHeaders` wraps `http.ResponseWriter` (and implements `Unwrap()`
for `http.ResponseController`), a route loader can override a header per page
with `route.Header(r).Set(...)` without `SecureHeaders` clobbering it.

The wrapper also implements `http.Flusher`, and applies the headers before the
first flush, so streaming responses (for example server-sent events) carry them
too.

## HTTPS detection and the proxy trust model

`route.IsHTTPS(r)` is the single source of truth used by `SecureHeaders` (for
HSTS) and `ThemeHandler` (for the `Secure` cookie flag), and you should use it
when setting session or auth cookies:

```go
route.SetCookie(r, &http.Cookie{
    Name:     "session",
    Value:    token,
    Path:     "/",
    HttpOnly: true,
    Secure:   route.IsHTTPS(r),
    SameSite: http.SameSiteLaxMode,
})
```

By default, `route.IsHTTPS(r)` returns `true` **only** when `r.TLS != nil`. It
**never** trusts `X-Forwarded-Proto` unless the application explicitly opts in
with `route.TrustProxyProto`.

Trusting `X-Forwarded-Proto` unconditionally is unsafe: any client talking
directly to a Go HTTP server can forge `X-Forwarded-Proto: https` to trigger
HSTS or alter security-sensitive redirect and cookie logic.

### Deploying behind a TLS-terminating reverse proxy

When your Go binary listens on loopback or a private network behind a trusted
TLS-terminating reverse proxy (such as Caddy, nginx, Fly.io, Cloud Run, or an
ALB):

1. Configure the proxy to **overwrite or strip** any client-supplied
   `X-Forwarded-Proto` header and set it to the actual client-facing scheme
   (`http` or `https`).
2. Ensure untrusted clients cannot connect directly to the Go server bypassing
   the proxy.
3. Wrap the outermost middleware with `route.TrustProxyProto`:

```go
handler := http.NewCrossOriginProtection().Handler(webassets.Build.Mount(pages))
handler = route.SecureHeaders(handler, route.SecureHeadersOptions{
    ContentSecurityPolicy:   csp,
    StrictTransportSecurity: "max-age=63072000; includeSubDomains",
})
if behindTrustedProxy {
    handler = route.TrustProxyProto(handler)
}
```

Mount `TrustProxyProto` **outside** `SecureHeaders`, `ThemeHandler`, and your
routes so all of them observe `route.IsHTTPS(r) == true` on proxied HTTPS
requests. If multiple `X-Forwarded-Proto` values are present, `IsHTTPS`
evaluates the rightmost value (added by the closest proxy) so a spoofed
leftmost value cannot force HTTPS.

## Shared files in the database

With [`rollout.Share`](deploy.md#rolling-deploys), servers send scripts and styles
from the table `weft_rollout_files` to visitors. Anyone who can write to this table
can change the scripts of every page that gets its files there, and a
`Content-Security-Policy` with `'self'` allows these scripts. Protect the table like
the rest of your database: no write access for reporting tools, support tools or
other apps. An SQL injection in your app can reach it too, so
pass values as parameters.

## Theme handler and open-redirect protection

`route.ThemeHandler(returnTo)` uses `route.IsHTTPS(r)` for its `weft-theme`
cookie's `Secure` attribute. It leads people back to the page that they were on:

1. to the `return` field of the form, if there is one and it is valid
2. without it, to the path and query of the `Referer` header, if its host is the host of the
   request (`r.Host`) and `route.LocalPath` accepts them
3. otherwise to `returnTo`

So it never leads to another site. Behind a proxy that changes the `Host` header, or with the
`Referrer-Policy` `no-referrer`, the second step does not apply.

`return` is strictly validated via `route.LocalPath` before redirecting: it must
be a single form value starting with a single `/`, with no `//`, no backslashes,
no scheme or host, no spaces, and no control characters. Any invalid, missing,
or duplicated `return` value is ignored, and the theme cookie is still saved. Always mount
`ThemeHandler` behind `http.NewCrossOriginProtection()`.

Use `route.LocalPath(s)` for your own `?next=` login redirects as well. For
encrypted cookie sessions, password hashing, and the `weft add auth` recipe, see
[auth.md](auth.md).

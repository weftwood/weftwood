# Security

## Report a vulnerability

Please report it privately with
[Report a vulnerability](https://github.com/weftwood/weftwood/security/advisories/new)
on GitHub, not in a public issue. Include the version (`weft version`), what an
attacker can do, and the smallest example that shows it.

The fix is released together with a security advisory, which credits you unless
you prefer otherwise.

## Supported versions

Only the latest release gets security fixes.

## What counts

Anything that breaks a promise in the [security guide](docs/security.md) or the
[authentication guide](docs/auth.md) in an app that follows them. For example:

- text or a URL that escapes its HTML context
- server-only data that reaches the browser
- a session, password or email link that can be forged, reused or guessed
- a request that crashes the server or uses unbounded memory

`weft dev` is a development tool. Do not expose it to a network you do not
trust. Reports about it are still welcome if visiting a website is enough to
attack someone who is running it.

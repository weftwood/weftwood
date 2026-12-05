# Contributing to Weftwood

Thanks for your interest! Weftwood is early, so design discussion in issues is as valuable as code.

## Setup

Requirements: Go 1.26+. Node.js is only needed to run the browser runtime's tests.

```sh
go test ./...                 # Go packages
go vet ./...
(cd client && npm ci && npm test)   # browser runtime tests (happy-dom)
go run ./examples/todos       # try the example
```

## Guidelines

- Keep the runtime small. Report gzip size changes in PRs that touch `client/src`.
- Every runtime behavior needs a test, including hydration over server HTML.
- Server output must stay escaped by default; never add a raw-HTML path without discussion.
- Prefer web platform features over new runtime code.
- Ported components must record their upstream source, commit and license.

## Commits

Small, focused commits with clear messages. Open an issue before large changes.

# reading-list

A [Weftwood](https://github.com/weftwood/weftwood) app: Go on the server, with
small interactive parts in the browser. It needs Go 1.26 or newer and no
Node.js.

## Develop

```sh
go tool weft dev      # http://127.0.0.1:3000, reloads when you save
go tool weft check    # all errors in .weft, Go and TypeScript code
go tool weft fmt      # formats .weft files
go tool weft test     # builds the app and runs its tests
```

`go tool weft` runs the version of Weftwood in `go.mod`, so everyone who works
on the app uses the same one.

| Path | What |
| --- | --- |
| `app/` | Pages. `app/messages/page.weft` is `/messages`. |
| `app/layout.weft` | The document around every page |
| `components/` | UI components, yours to edit. Add more with `go tool weft add dialog`. |
| `public/` | Files served as they are: `public/icon.svg` is `/icon.svg` |
| `app.css` | Styles, with Tailwind CSS |
| `main.go` | The server and its security headers |
| `webassets/`, `*_weft.go`, `*_weft.client.ts` | Generated. Commit them, but do not edit them. |

`go tool weft add auth` adds signup, login and password reset, and
`go tool weft add email` adds email templates. The
[guides](https://github.com/weftwood/weftwood/tree/main/docs) cover routing,
forms, authentication, email and background jobs. `go tool weft docs` prints the ones
for your version.

`AGENTS.md` tells coding agents how Weftwood differs from what they know. Add your
app's own rules to it. `CLAUDE.md` points to it.

## Build and deploy

```sh
go tool weft build
go build -o bin/server .
```

The binary contains the whole app. It listens on all interfaces at `$PORT` if
that is set, and on `127.0.0.1:8080` otherwise. With Docker:

```sh
docker build -t my-app .
docker run -p 8080:8080 my-app
```

Before going live, read
[running in production](https://github.com/weftwood/weftwood/blob/main/docs/deploy.md).

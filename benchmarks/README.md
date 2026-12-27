# Benchmarks

The same page made with Weftwood, Next.js, templ and Go's `html/template`: a table of 50
products, rendered for each request, with a button in each row that counts clicks.

```sh
go run .                       # builds the apps and measures them, about 3 minutes
go run . -rounds 1 -time 1s    # a quick look
go run . -build=false          # after the first time
```

You need Go, Node.js 20 or later, and macOS or Linux. Close other programs first.

| Directory | App |
| --- | --- |
| `weft/` | Weftwood: a page, and an island for the button |
| `next/` | Next.js: a server component, and a client component for the button |
| `templ/` | templ, with `products/add.js` for the button |
| `template/` | `html/template`, with the same script |

## How it measures

- One app runs at a time, as a production build. The apps take turns, and each number is
  the median of all rounds.
- Before it measures, it checks that all apps show the same rows.
- **median, p99**: one connection that asks for the page again and again.
- **requests/s**: 32 connections. The program that sends the requests runs on the same
  machine and needs processor time too.
- **per CPU second**: requests in the same test for each second of processor time that the
  server used. Node.js runs JavaScript on one core and Go uses all of them, so this is the
  fair number to compare.
- **script, HTML**: what a browser of today loads for the page, after gzip with the same
  settings for all apps. The servers send it uncompressed in the load tests.
- **memory**: of the server's process, after the load.
- **start**: from the command to the first page. macOS inspects a new program the first time
  it starts, so use at least 3 rounds for this one.
- **deploy**: the files to copy to a server. Next.js needs Node.js too, which is not in the number.

`-o` writes the results as JSON. The website shows the ones in `site/bench/results.json`:

```sh
go run . -o ../site/bench/results.json
```

After an edit to `weft/` or `templ/`, run `go run ./cmd/weft build ./benchmarks/weft` in
the root of the repository, or `go tool templ generate ./templ` here.

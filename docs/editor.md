# Editor support

`weft lsp` is a language server for `.weft` files. It needs Go, and nothing else.

| Feature | What it covers |
| --- | --- |
| Errors while typing | Everything `weft gen` reports, and Go's own type errors, at their place in the `.weft` file |
| Completion | Components after `<`, the props of a component that are still missing, fields and methods after `.`, and names in scope |
| Hover | Go types, component signatures, `state` and `computed` of islands |
| Go to definition | Components, props, state, functions in an island's script, and Go names in your app, its modules and the standard library |
| Outline | Components with their props and state |
| Formatting | What [`weft fmt`](compiler.md#format) does |

It works on unsaved `.weft` text and writes no files, so `weft dev` can run next to
it. Go files count as last saved, and so do components of other packages.

## VS Code and editors based on it

The extension is in `editors/vscode`. Build and install it from a checkout:

```sh
cd editors/vscode
npm ci --ignore-scripts
npm run package
code --install-extension weftwood-*.vsix
```

It looks for `weft` in `PATH` and in Go's bin directory. The `weft.path` setting names
another one. After an update of `weft`, run **Weft: Restart Language Server**.

**Format Document** works for `.weft` files. To format them on every save, add this to
your settings:

```json
"[weft]": { "editor.formatOnSave": true }
```

## Neovim 0.11 and later

```lua
vim.filetype.add({ extension = { weft = "weft" } })
vim.lsp.config("weft", {
  cmd = { "weft", "lsp" },
  filetypes = { "weft" },
  root_markers = { "go.mod" },
})
vim.lsp.enable("weft")
```

To format on save, add:

```lua
vim.api.nvim_create_autocmd("BufWritePre", {
  pattern = "*.weft",
  callback = function() vim.lsp.buf.format({ name = "weft" }) end,
})
```

## Helix

In `languages.toml`:

```toml
[language-server.weft]
command = "weft"
args = ["lsp"]

[[language]]
name = "weft"
scope = "source.weft"
file-types = ["weft"]
roots = ["go.mod"]
language-servers = ["weft"]
auto-format = true
```

Neither editor has a grammar for `.weft` yet, so these give the features above
without colours. The configurations follow the editors' documentation. Only VS Code
is part of the tests.

## How it works

The server compiles the package in memory and checks the Go it gets with Go's type
checker. The compiled form of imported packages comes from `go list -export`, with
the generated code of other `.weft` packages passed as an overlay, so generated
files on disk can be missing or old.

After a change it waits 25 ms for the next key. On the largest example, an error
shows 39 ms after a key, including that wait (Apple M4, median of 20). To measure it:

```sh
go test ./internal/lsp -run TestEditIsFast -v
```

## Limits

- TypeScript in islands has no completion or hover. Its errors show if `weft.json` has
  [`"typescript": true`](compiler.md#type-checking).
- Renaming and finding references are not there yet.
- Formatting does nothing while a file has errors. It keeps the line endings of the
  editor, while `weft fmt` writes LF.
- While a file does not compile, hover and definitions in it pause. Other files keep
  using its last good version.
- Editors must send whole documents and use UTF-16 positions, the default.

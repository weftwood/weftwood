# Weftwood for VS Code

Support for `.weft` files of the [Weftwood](https://github.com/weftwood/weftwood)
web framework: compiler and Go errors while you type, completion of components,
props, fields and names, hover, go to definition, find references, rename, an
outline, formatting, and colours.

It needs the `weft` command with `weft lsp`, and Go:

```sh
go install github.com/weftwood/weftwood/cmd/weft@latest
```

The extension looks for `weft` in `PATH` and in Go's bin directory. Set
`weft.path` to use another one. After an update of `weft`, run **Weft: Restart
Language Server**.

See [editor support](https://github.com/weftwood/weftwood/blob/main/docs/editor.md)
for other editors.

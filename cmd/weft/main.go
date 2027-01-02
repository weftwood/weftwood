// Command weft is the Weftwood command-line tool.
//
//	weft version
//	weft new [-module path] dir
//	weft build [-check] [dirs...]
//	weft retain [-keep n] [-from dir] [dir]
//	weft dev [-addr addr] [-host host] [dir]
//	weft gen [-check] [-json] [dirs...]
//	weft fmt [-check] [paths...]
//	weft routes [-json] [dir]
//	weft bundle [-minify] [-o out.js] entry.js
//	weft add [-dir dir] name...
//	weft diff [-dir dir] [name]
//	weft update [-dir dir] [name]
package main

import (
	"cmp"
	"flag"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/appbuild"
	"github.com/weftwood/weftwood/internal/dev"
	"github.com/weftwood/weftwood/internal/execgroup"
	"github.com/weftwood/weftwood/internal/guide"
	"github.com/weftwood/weftwood/internal/lsp"
	"github.com/weftwood/weftwood/internal/scaffold"
)

// version returns the released version of this command, or "" for a build from
// a checkout. Only a module that was downloaded has a checksum.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Sum != "" {
		return info.Main.Version
	}
	return ""
}

const usage = `weft: the Weftwood toolchain (early, experimental)

Usage:
  weft version                          print the version
  weft new [-module path] dir           create an app
  weft build [-check] [dirs...]         build embedded browser assets from weft.json
  weft retain [-keep n] [-from dir] [dir] keep the live build's files for open pages
  weft dev [-addr addr] [-host host]   run an app with browser reloads
  weft gen [-check] [-json] [dirs...]   generate Go and island TypeScript from .weft components
  weft fmt [-check] [paths...]          format .weft files and list the changed ones
  weft routes [-json] [dir]             list pages, handlers, actions, and layouts
  weft check [-json] [dir]              report all errors in .weft and Go files; writes nothing
  weft test [go test arguments]         build the app here, then run its tests
  weft docs [topic] [words...]          print the guides for this version
  weft lsp                              serve editors: errors, completion, definitions
  weft bundle [-minify] [-o out] entry  bundle browser code with the embedded runtime (no Node.js)
  weft add [-dir dir] name...          copy registry components into an app
  weft diff [-dir dir] [name]          compare installed files with the registry
  weft update [-dir dir] [name]        update unmodified registry files
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "-v", "--version":
		fmt.Println("weft", cmp.Or(version(), "(built from a checkout)"))
	case "new":
		os.Exit(scaffold.Run(os.Args[2:], version(), os.Stdout, os.Stderr))
	case "build":
		os.Exit(appbuild.Run(os.Args[2:], os.Stderr))
	case "retain":
		os.Exit(appbuild.RunRetain(os.Args[2:], os.Stderr))
	case "dev":
		_ = execgroup.Own() // without it, weft dev still stops its programs when it ends normally
		os.Exit(dev.Run(os.Args[2:], os.Stderr))
	case "gen":
		os.Exit(compiler.RunGen(os.Args[2:], os.Stderr))
	case "fmt":
		os.Exit(runFormat(os.Args[2:], os.Stdout, os.Stderr))
	case "routes":
		os.Exit(runRoutes(os.Args[2:], os.Stdout, os.Stderr))
	case "check":
		os.Exit(lsp.Check(os.Args[2:], os.Stdout, os.Stderr))
	case "test":
		os.Exit(runTest(os.Args[2:], os.Stdout, os.Stderr))
	case "docs":
		os.Exit(guide.Run(os.Args[2:], version(), os.Stdout, os.Stderr))
	case "lsp":
		os.Exit(lsp.Run(os.Args[2:], version(), os.Stdin, os.Stdout, os.Stderr))
	case "bundle":
		os.Exit(runBundle(os.Args[2:]))
	case "add", "diff", "update":
		os.Exit(runUI(os.Args[1], os.Args[2:], os.Stdout, os.Stderr))
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "weft: unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
}

func runBundle(args []string) int {
	fs := flag.NewFlagSet("bundle", flag.ContinueOnError)
	minify := fs.Bool("minify", false, "minify output")
	out := fs.String("o", "", "output file (default: stdout)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "weft bundle: expected exactly one entry file")
		return 2
	}
	js, err := bundle.Build(fs.Arg(0), bundle.Options{Minify: *minify})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if *out == "" {
		os.Stdout.Write(js)
		return 0
	}
	if err := os.WriteFile(*out, js, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "wrote %s (%d bytes)\n", *out, len(js))
	return 0
}

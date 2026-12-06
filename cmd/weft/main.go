// Command weft is the Weftwood command-line tool.
//
//	weft version
//	weft build [-check] [dirs...]
//	weft dev [-addr addr] [-host host] [dir]
//	weft gen [-check] [-json] [dirs...]
//	weft bundle [-minify] [-o out.js] entry.js
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/appbuild"
	"github.com/weftwood/weftwood/internal/dev"
)

const version = "0.0.1-dev"

const usage = `weft: the Weftwood toolchain (early, experimental)

Usage:
  weft version                          print the version
  weft build [-check] [dirs...]         build embedded browser assets from weft.json
  weft dev [-addr addr] [-host host]   run an app with browser reloads
  weft gen [-check] [-json] [dirs...]   generate Go and island TypeScript from .weft components
  weft bundle [-minify] [-o out] entry  bundle browser code with the embedded runtime (no Node.js)

Coming next: weft add
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "version", "-v", "--version":
		fmt.Println("weft", version)
	case "build":
		os.Exit(appbuild.Run(os.Args[2:], os.Stderr))
	case "dev":
		os.Exit(dev.Run(os.Args[2:], os.Stderr))
	case "gen":
		os.Exit(compiler.RunGen(os.Args[2:], os.Stderr))
	case "bundle":
		os.Exit(runBundle(os.Args[2:]))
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

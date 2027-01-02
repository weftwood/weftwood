package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/weftwood/weftwood/compiler"
)

// runRoutes implements "weft routes [-json] [dir]": it lists every page and
// route.weft endpoint in dir, with its HTTP methods, form actions, and
// enclosing layouts.
func runRoutes(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft routes", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "output routes as JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	dir := "."
	switch flags.NArg() {
	case 0:
	case 1:
		dir = flags.Arg(0)
	default:
		fmt.Fprintln(stderr, "weft routes: expected at most one directory")
		return 2
	}

	routes, diags, err := compiler.InspectRoutes(dir)
	if err != nil {
		fmt.Fprintln(stderr, "weft routes:", err)
		return 1
	}
	if len(diags) != 0 {
		for _, d := range diags {
			fmt.Fprintln(stderr, d)
		}
		return 1
	}

	if *asJSON {
		if routes == nil {
			routes = []compiler.RouteInfo{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(routes); err != nil {
			fmt.Fprintln(stderr, "weft routes:", err)
			return 1
		}
		return 0
	}

	if len(routes) == 0 {
		return 0
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PATH\tMETHODS\tACTIONS\tLAYOUTS\tFILE")
	for _, r := range routes {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Path,
			strings.Join(r.Methods, ","),
			orDash(strings.Join(r.Actions, ",")),
			orDash(layoutsColumn(r.Layouts)),
			r.File)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintln(stderr, "weft routes:", err)
		return 1
	}
	return 0
}

// layoutsColumn formats enclosing layouts from outermost to innermost,
// marking layouts with a load function as "file(load)".
func layoutsColumn(layouts []compiler.RouteLayout) string {
	parts := make([]string, 0, len(layouts))
	for _, l := range layouts {
		if l.Load {
			parts = append(parts, l.File+"(load)")
			continue
		}
		parts = append(parts, l.File)
	}
	return strings.Join(parts, " -> ")
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

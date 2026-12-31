package appbuild

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/route"
)

// budget limits the JavaScript of a page, in kB (1000 bytes) after gzip. A nil
// limit is none.
type budget struct {
	JS     *float64            `json:"js"`
	Routes map[string]*float64 `json:"routes"`
}

func (b *budget) validate(routed bool) error {
	if b == nil {
		return nil
	}
	if b.JS == nil && len(b.Routes) == 0 {
		return errors.New(`weft.json: budget needs a limit, such as {"js": 30}`)
	}
	if len(b.Routes) != 0 && !routed {
		return errors.New("weft.json: budget.routes requires file-based routes")
	}
	if b.JS != nil && *b.JS < 0 {
		return errors.New("weft.json: budget.js is negative")
	}
	for path, limit := range b.Routes {
		if limit != nil && *limit < 0 {
			return fmt.Errorf("weft.json: the budget of %s is negative", path)
		}
	}
	return nil
}

// check reports every page over its limit.
func (b *budget) check(pages []page) error {
	if b == nil {
		return nil
	}
	for _, path := range slices.Sorted(maps.Keys(b.Routes)) {
		if !slices.ContainsFunc(pages, func(p page) bool { return p.path == path }) {
			var paths []string
			for _, p := range pages {
				paths = append(paths, p.path)
			}
			return fmt.Errorf("weft.json: budget for %q, which is not a page; the pages are %s", path, strings.Join(paths, ", "))
		}
	}
	var over []page
	var problems []string
	for _, p := range pages {
		limit, ok := b.Routes[p.path]
		if !ok {
			limit = b.JS
		}
		if limit == nil || float64(p.size) <= *limit*1000 {
			continue
		}
		over = append(over, p)
		problems = append(problems, fmt.Sprintf("%s loads %s of JavaScript (gzip), over its budget of %v kB",
			cmp.Or(p.path, "a page with all eager entries"), kilobytes(p.size), *limit))
	}
	if len(over) == 0 {
		return nil
	}
	// Pages often share the cause, such as a layout, so one breakdown is enough.
	worst := heaviest(over)
	title := "the largest parts, about:"
	if len(over) > 1 {
		title = "the largest parts of " + worst.path + ", about:"
	}
	return fmt.Errorf("%s\n%s\n%s", strings.Join(problems, "\n"), title, worst.largest())
}

// page is the JavaScript that the browser loads with one page.
type page struct {
	path    string // empty in an app without file-based routes
	size    int    // bytes after gzip
	modules map[string]float64
}

// weighPages adds up the scripts and preloads that route.Document.Head and
// streamed responses link. Eager entries of weft.json count for every page,
// because only the app's Go code knows where it uses them.
func weighPages(cfg Config, routes []compiler.RoutePage, tree map[string][]byte, app *bundle.App) []page {
	var eager []string
	for _, name := range slices.Sorted(maps.Keys(cfg.JS)) {
		if !cfg.JS[name].Deferred {
			eager = append(eager, name)
		}
	}
	if routes == nil && len(eager) != 0 {
		return []page{weigh("", eager, tree, app)}
	}
	var pages []page
	for _, r := range routes {
		entries := append(slices.Clone(eager), r.Entries...)
		if cfg.Navigation {
			entries = append(entries, route.NavEntry)
		} else if len(r.Entries) != 0 {
			entries = append(entries, route.StartEntry)
		}
		if r.Late {
			entries = append(entries, route.LateEntry)
		}
		if r.Live {
			entries = append(entries, route.LiveEntry)
		}
		if r.Rows {
			entries = append(entries, route.RowsEntry)
		}
		if r.Calc {
			entries = append(entries, route.CalcEntry)
		}
		if r.Style {
			entries = append(entries, route.StyleEntry)
		}
		pages = append(pages, weigh(r.Path, entries, tree, app))
	}
	slices.SortFunc(pages, func(a, b page) int { return strings.Compare(a.path, b.path) })
	return pages
}

func heaviest(pages []page) page {
	return slices.MaxFunc(pages, func(a, b page) int { return cmp.Compare(a.size, b.size) })
}

func weigh(path string, entries []string, tree map[string][]byte, app *bundle.App) page {
	p := page{path: path, modules: make(map[string]float64)}
	seen := make(map[string]bool)
	for _, entry := range entries {
		for _, url := range append([]string{app.Manifest[entry]}, app.StaticImports[entry]...) {
			if seen[url] {
				continue
			}
			seen[url] = true
			size := len(tree["gzip/"+strings.TrimPrefix(url, assets.Prefix)])
			p.size += size
			total := 0
			for _, n := range app.Modules[url] {
				total += n
			}
			// Compression works on the whole file, so a module's part is an estimate.
			for module, n := range app.Modules[url] {
				if n != 0 {
					p.modules[moduleName(module)] += float64(size) * float64(n) / float64(total)
				}
			}
		}
	}
	return p
}

// moduleName names a source file the way the app's developer knows it: an npm
// package by its name, and a generated module by its .weft file.
func moduleName(file string) string {
	if i := strings.LastIndex(file, "node_modules/"); i >= 0 {
		parts := strings.SplitN(file[i+len("node_modules/"):], "/", 3)
		if strings.HasPrefix(parts[0], "@") && len(parts) > 1 {
			return parts[0] + "/" + parts[1]
		}
		return parts[0]
	}
	if strings.HasPrefix(file, "weftwood:") || strings.HasPrefix(path.Base(file), "routes_") && strings.HasSuffix(file, "_weft.client.ts") {
		return "@weftwood/runtime"
	}
	if source, ok := strings.CutSuffix(file, "_weft.client.ts"); ok {
		// A route file whose own islands load later has an entry beside its module.
		if route, ok := strings.CutSuffix(source, "_entry"); ok && slices.Contains([]string{"page", "layout", "error", "not-found"}, path.Base(route)) {
			source = route
		}
		return source + ".weft"
	}
	return file
}

// largest lists what takes the most room in the page's scripts.
func (p page) largest() string {
	names := slices.SortedFunc(maps.Keys(p.modules), func(a, b string) int {
		return cmp.Or(cmp.Compare(p.modules[b], p.modules[a]), strings.Compare(a, b))
	})
	var lines []string
	rest := 0.0
	for i, name := range names {
		if i < 5 {
			lines = append(lines, fmt.Sprintf("%10s  %s", kilobytes(int(math.Round(p.modules[name]))), name))
		} else {
			rest += p.modules[name]
		}
	}
	if len(names) > 5 {
		lines = append(lines, fmt.Sprintf("%10s  %d others", kilobytes(int(math.Round(rest))), len(names)-5))
	}
	return strings.Join(lines, "\n")
}

// kilobytes rounds up, so that a page over its budget never looks within it.
func kilobytes(n int) string {
	return fmt.Sprintf("%.1f kB", math.Ceil(float64(n)/100)/10)
}

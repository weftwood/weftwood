// Package bundle builds browser JavaScript for Weftwood apps with esbuild's Go
// API, in-process. The runtime is resolved from the embedded copy in package
// client, so no Node.js or node_modules is required.
package bundle

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/weftwood/weftwood/client"
)

// Options controls a build.
type Options struct {
	Minify bool // minify syntax, whitespace and identifiers
}

// Build bundles entry (a file path) into a single ES module.
func Build(entry string, opt Options) ([]byte, error) {
	options := buildOptions(opt)
	options.EntryPoints = []string{entry}
	r := api.Build(options)
	if err := buildError(r); err != nil {
		return nil, err
	}
	return r.OutputFiles[0].Contents, nil
}

const AssetPrefix = "/assets/"

// App contains content-hashed assets and the public URL of each named entry.
// Treat Files and Manifest as read-only, including while serving requests.
type App struct {
	Files    map[string][]byte // public URL path -> contents
	Manifest map[string]string // logical entry name -> public URL path
}

var entryName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// BuildApp bundles named entry files together so their shared imports, including
// the embedded runtime, resolve to one module instance. Nothing is written to disk.
func BuildApp(entries map[string]string, opt Options) (*App, error) {
	if len(entries) == 0 {
		return nil, errors.New("bundle: at least one entry is required")
	}
	outdir, err := filepath.Abs("dist")
	if err != nil {
		return nil, err
	}
	options := buildOptions(opt)
	options.Outdir = outdir
	options.Splitting = true
	// The disjoint output paths let us identify entry scripts directly.
	options.EntryNames = "[name]-[hash]"
	options.ChunkNames = "chunks/[name]-[hash]"
	options.AssetNames = "files/[name]-[hash]"
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !entryName.MatchString(name) || entries[name] == "" {
			return nil, fmt.Errorf("bundle: invalid entry %q or empty input path", name)
		}
		options.EntryPointsAdvanced = append(options.EntryPointsAdvanced, api.EntryPoint{
			InputPath: entries[name], OutputPath: name,
		})
	}
	result := api.Build(options)
	if err := buildError(result); err != nil {
		return nil, err
	}
	app := &App{Files: make(map[string][]byte), Manifest: make(map[string]string)}
	for _, output := range result.OutputFiles {
		rel, err := filepath.Rel(outdir, output.Path)
		if err != nil {
			return nil, err
		}
		url := AssetPrefix + filepath.ToSlash(rel)
		app.Files[url] = output.Contents
		if filepath.Dir(rel) == "." && filepath.Ext(rel) == ".js" {
			name := rel[:strings.LastIndexByte(rel, '-')]
			app.Manifest[name] = url
		}
	}
	for _, name := range names {
		if app.Manifest[name] == "" {
			return nil, fmt.Errorf("bundle: no JavaScript output for entry %q", name)
		}
	}
	return app, nil
}

func buildOptions(opt Options) api.BuildOptions {
	return api.BuildOptions{
		Bundle:            true,
		Write:             false,
		Format:            api.FormatESModule,
		Target:            api.ES2020,
		MinifySyntax:      opt.Minify,
		MinifyWhitespace:  opt.Minify,
		MinifyIdentifiers: opt.Minify,
		LogLevel:          api.LogLevelSilent,
		Plugins:           []api.Plugin{runtimePlugin},
	}
}

func buildError(r api.BuildResult) error {
	if len(r.Errors) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(r.Errors))
	for _, e := range r.Errors {
		loc := ""
		if e.Location != nil {
			if file, line, column, ok := weftLocation(*e.Location); ok {
				loc = fmt.Sprintf("%s:%d:%d: ", file, line, column)
			} else {
				loc = fmt.Sprintf("%s:%d:%d: ", e.Location.File, e.Location.Line, e.Location.Column)
			}
		}
		msgs = append(msgs, loc+e.Text)
	}
	return errors.New(strings.Join(msgs, "\n"))
}

var runtimePlugin = api.Plugin{
	Name: "weftwood-runtime",
	Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^(@weftwood/runtime(/dom)?|\./index\.js)$`},
			func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				switch {
				case args.Path == client.DOMImportPath:
					return api.OnResolveResult{Path: "dom.js", Namespace: "weftwood"}, nil
				case args.Path == client.ImportPath || args.Namespace == "weftwood":
					return api.OnResolveResult{Path: "runtime.js", Namespace: "weftwood"}, nil
				}
				return api.OnResolveResult{}, nil
			})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "weftwood"},
			func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				src := client.Source
				if args.Path == "dom.js" {
					src = client.DOMSource
				}
				return api.OnLoadResult{Contents: &src, Loader: api.LoaderJS}, nil
			})
	},
}

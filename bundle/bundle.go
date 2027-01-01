// Package bundle builds browser JavaScript for Weftwood apps with esbuild's Go
// API, in-process. The runtime is resolved from the embedded copy in package
// client, so no Node.js or node_modules is required.
package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/client"
)

// Options controls a build.
type Options struct {
	Minify     bool   // minify syntax, whitespace and identifiers
	WorkingDir string // absolute base for relative inputs; defaults to the current directory
	KeepState  bool   // for weft dev: island state survives its reloads
}

// Build bundles entry (a file path) into a single ES module.
func Build(entry string, opt Options) ([]byte, error) {
	options := buildOptions(opt)
	options.EntryPoints = []string{entry}
	r := api.Build(options)
	if err := buildError(r, opt.WorkingDir); err != nil {
		return nil, err
	}
	return r.OutputFiles[0].Contents, nil
}

const AssetPrefix = assets.Prefix

// App contains content-hashed assets and the public URL of each named entry.
// Treat its maps as read-only, including while serving requests.
type App struct {
	Files         map[string][]byte   // public URL path -> contents
	Manifest      map[string]string   // logical entry name -> public URL path
	StaticImports map[string][]string // logical entry name -> transitive static JS imports
	Styles        map[string]string   // logical entry name -> URL of the CSS that its modules import
	// Modules is the size in bytes of each source file in a script, by the
	// script's URL. Paths are relative to the working directory.
	Modules map[string]map[string]int
}

var entryName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// BuildApp bundles named entry files together so their shared imports, including
// the embedded runtime, resolve to one module instance. Nothing is written to disk.
func BuildApp(entries map[string]string, opt Options) (*App, error) {
	var w workers
	w.reset()
	options, err := appOptions(entries, opt, &w)
	if err != nil {
		return nil, err
	}
	return appResult(api.Build(options), options, &w)
}

// AppBuilder incrementally bundles the same entry set across calls. A change
// to the entries or options replaces the context. Close releases its caches.
// The caller must serialize calls.
type AppBuilder struct {
	context api.BuildContext
	entries map[string]string
	opt     Options
	build   api.BuildOptions
	workers workers
}

func (b *AppBuilder) Rebuild(entries map[string]string, opt Options) (*App, error) {
	if b.context == nil || b.opt != opt || !maps.Equal(b.entries, entries) {
		b.Close()
		options, err := appOptions(entries, opt, &b.workers)
		if err != nil {
			return nil, err
		}
		ctx, ctxErr := api.Context(options)
		if ctxErr != nil {
			return nil, buildError(api.BuildResult{Errors: ctxErr.Errors}, options.AbsWorkingDir)
		}
		b.context, b.entries, b.opt, b.build = ctx, maps.Clone(entries), opt, options
	}
	b.workers.reset()
	return appResult(b.context.Rebuild(), b.build, &b.workers)
}

func (b *AppBuilder) Close() {
	if b.context != nil {
		b.context.Dispose()
		b.context, b.entries = nil, nil
	}
}

func appOptions(entries map[string]string, opt Options, w *workers) (api.BuildOptions, error) {
	if len(entries) == 0 {
		return api.BuildOptions{}, errors.New("bundle: at least one entry is required")
	}
	if opt.WorkingDir == "" {
		cwd, err := filepath.Abs(".")
		if err != nil {
			return api.BuildOptions{}, err
		}
		opt.WorkingDir = cwd
	}
	outdir := filepath.Join(opt.WorkingDir, "dist")
	options := buildOptions(opt)
	options.Outdir = outdir
	options.Splitting = true
	options.Metafile = true
	// The disjoint output paths let us identify entry scripts directly.
	options.EntryNames = "[name]-[hash]"
	options.ChunkNames = "chunks/[name]-[hash]"
	options.AssetNames = "files/[name]-[hash]"
	options.PublicPath = AssetPrefix
	options.Loader = fileLoaders
	options.Plugins = append(options.Plugins, filesPlugin(options, w))
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !entryName.MatchString(name) || entries[name] == "" {
			return api.BuildOptions{}, fmt.Errorf("bundle: invalid entry %q or empty input path", name)
		}
		options.EntryPointsAdvanced = append(options.EntryPointsAdvanced, api.EntryPoint{
			InputPath: entries[name], OutputPath: name,
		})
	}
	return options, nil
}

func appResult(result api.BuildResult, options api.BuildOptions, w *workers) (*App, error) {
	if err := buildError(result, options.AbsWorkingDir); err != nil {
		return nil, err
	}
	app := &App{Files: maps.Clone(w.files), Manifest: make(map[string]string)}
	for _, output := range result.OutputFiles {
		url, err := outputURL(output.Path, options)
		if err != nil {
			return nil, err
		}
		app.Files[url] = output.Contents
		name := strings.TrimPrefix(url, AssetPrefix)
		if path.Dir(name) == "." && path.Ext(name) == ".js" {
			app.Manifest[name[:strings.LastIndexByte(name, '-')]] = url
		}
	}
	for _, entry := range options.EntryPointsAdvanced {
		name := entry.OutputPath
		if app.Manifest[name] == "" {
			return nil, fmt.Errorf("bundle: no JavaScript output for entry %q", name)
		}
	}
	if err := app.readMetafile(result.Metafile, options); err != nil {
		return nil, err
	}
	// An entry's stylesheet includes the CSS of its dynamic imports, so the
	// stylesheets of the chunks themselves are never loaded.
	for url := range app.Files {
		if strings.HasPrefix(url, AssetPrefix+"chunks/") && path.Ext(url) == ".css" {
			delete(app.Files, url)
		}
	}
	return app, nil
}

// outputURL returns the public URL of an output file. Paths in a metafile are
// relative to esbuild's working directory.
func outputURL(output string, options api.BuildOptions) (string, error) {
	file := filepath.FromSlash(output)
	if !filepath.IsAbs(file) {
		file = filepath.Join(options.AbsWorkingDir, file)
	}
	rel, err := filepath.Rel(options.Outdir, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("bundle: unexpected output path %q", output)
	}
	return AssetPrefix + filepath.ToSlash(rel), nil
}

func (app *App) readMetafile(metafile string, options api.BuildOptions) error {
	type dependency struct {
		Path     string
		Kind     string
		External bool
	}
	var meta struct {
		Outputs map[string]struct {
			Imports   []dependency
			CSSBundle string
			Inputs    map[string]struct{ BytesInOutput int }
		}
	}
	if err := json.Unmarshal([]byte(metafile), &meta); err != nil {
		return err
	}
	graph := make(map[string][]string)
	styles := make(map[string]string)
	app.Modules = make(map[string]map[string]int)
	for output, info := range meta.Outputs {
		from, err := outputURL(output, options)
		if err != nil {
			return err
		}
		if path.Ext(from) == ".js" {
			modules := make(map[string]int, len(info.Inputs))
			for input, size := range info.Inputs {
				modules[input] = size.BytesInOutput
			}
			app.Modules[from] = modules
		}
		if info.CSSBundle != "" {
			if styles[from], err = outputURL(info.CSSBundle, options); err != nil {
				return err
			}
		}
		for _, dep := range info.Imports {
			if dep.External || dep.Kind != "import-statement" || filepath.Ext(dep.Path) != ".js" {
				continue
			}
			to, err := outputURL(dep.Path, options)
			if err != nil {
				return err
			}
			graph[from] = append(graph[from], to)
		}
	}
	app.StaticImports = make(map[string][]string)
	app.Styles = make(map[string]string)
	for name, entry := range app.Manifest {
		if url := styles[entry]; url != "" {
			app.Styles[name] = url
		}
		var imports []string
		seen := map[string]bool{entry: true}
		var visit func(string)
		visit = func(from string) {
			for _, to := range graph[from] {
				if !seen[to] {
					seen[to] = true
					imports = append(imports, to)
					visit(to)
				}
			}
		}
		visit(entry)
		sort.Strings(imports)
		app.StaticImports[name] = imports
	}
	return nil
}

func buildOptions(opt Options) api.BuildOptions {
	plugins := []api.Plugin{runtimePlugin}
	if opt.KeepState {
		plugins = append(plugins, keepStatePlugin)
	}
	return api.BuildOptions{
		Bundle:            true,
		AbsWorkingDir:     opt.WorkingDir,
		Write:             false,
		Format:            api.FormatESModule,
		Target:            api.ES2020,
		MinifySyntax:      opt.Minify,
		MinifyWhitespace:  opt.Minify,
		MinifyIdentifiers: opt.Minify,
		LogLevel:          api.LogLevelSilent,
		Plugins:           plugins,
	}
}

func buildError(r api.BuildResult, workingDir string) error {
	if len(r.Errors) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(r.Errors))
	for _, e := range r.Errors {
		loc := ""
		if e.Location != nil {
			if file, line, column, ok := weftLocation(*e.Location, workingDir); ok {
				loc = fmt.Sprintf("%s:%d:%d: ", file, line, column)
			} else {
				loc = fmt.Sprintf("%s:%d:%d: ", e.Location.File, e.Location.Line, e.Location.Column)
			}
		}
		msgs = append(msgs, loc+e.Text+installHint(e.Text))
	}
	return errors.New(strings.Join(msgs, "\n"))
}

var missingPackage = regexp.MustCompile(`^Could not resolve "((?:@[\w.-]+/)?[\w-][\w.-]*)`)

func installHint(text string) string {
	if m := missingPackage.FindStringSubmatch(text); m != nil {
		return "; if it is an npm package, run npm install " + m[1]
	}
	return ""
}

// styleRules gives CSS variables the values of style:--name={...}, which the page
// has in attributes. Browsers without a typed attr() would take the text of the
// function for the value.
func styleRules(names []string) string {
	var b strings.Builder
	b.WriteString("@supports (width: attr(x type(*))) {\n")
	for _, name := range names {
		fmt.Fprintf(&b, "[data-style-%[1]s] { --%[1]s: attr(data-style-%[1]s type(*)); }\n", name)
	}
	b.WriteString("}\n")
	return b.String()
}

var runtimePlugin = api.Plugin{
	Name: "weftwood-runtime",
	Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `^(@weftwood/runtime(/(dom|nav|shader|late|live|rows|calc|server|dev|style(\.css\?.*)?))?|\./(index|late|fields)\.js)$`},
			func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				switch {
				case args.Path == client.DOMImportPath:
					return api.OnResolveResult{Path: "dom.js", Namespace: "weftwood"}, nil
				case args.Path == client.NavImportPath:
					return api.OnResolveResult{Path: "nav.js", Namespace: "weftwood"}, nil
				case args.Path == client.DevImportPath:
					return api.OnResolveResult{Path: "dev.js", Namespace: "weftwood"}, nil
				case args.Path == client.ShaderImportPath:
					return api.OnResolveResult{Path: "shader.js", Namespace: "weftwood"}, nil
				case args.Path == client.ServerImportPath:
					return api.OnResolveResult{Path: "server.js", Namespace: "weftwood"}, nil
				case args.Path == client.LiveImportPath:
					return api.OnResolveResult{Path: "live.js", Namespace: "weftwood"}, nil
				case args.Path == client.RowsImportPath:
					return api.OnResolveResult{Path: "rows.js", Namespace: "weftwood"}, nil
				case args.Path == client.CalcImportPath:
					return api.OnResolveResult{Path: "calc.js", Namespace: "weftwood"}, nil
				case strings.HasPrefix(args.Path, client.StyleImportPath):
					return api.OnResolveResult{Path: strings.TrimPrefix(args.Path, client.ImportPath+"/"), Namespace: "weftwood"}, nil
				case args.Path == client.LateImportPath || (args.Path == "./late.js" && args.Namespace == "weftwood"):
					return api.OnResolveResult{Path: "late.js", Namespace: "weftwood"}, nil
				case args.Path == "./fields.js" && args.Namespace == "weftwood":
					return api.OnResolveResult{Path: "fields.js", Namespace: "weftwood"}, nil
				case args.Path == client.ImportPath || (args.Path == "./index.js" && args.Namespace == "weftwood"):
					return api.OnResolveResult{Path: "runtime.js", Namespace: "weftwood"}, nil
				}
				return api.OnResolveResult{}, nil
			})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "weftwood"},
			func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				if names, ok := strings.CutPrefix(args.Path, "style.css?"); ok {
					css := styleRules(strings.Split(names, ","))
					return api.OnLoadResult{Contents: &css, Loader: api.LoaderCSS}, nil
				}
				src := client.Source
				switch args.Path {
				case "dom.js":
					src = client.DOMSource
				case "nav.js":
					src = client.NavSource
				case "dev.js":
					src = client.DevSource
				case "shader.js":
					src = client.ShaderSource
				case "server.js":
					src = client.ServerSource
				case "late.js":
					src = client.LateSource
				case "fields.js":
					src = client.FieldsSource
				case "style":
					src = client.StyleSource
				case "live.js":
					src = client.LiveSource
				case "rows.js":
					src = client.RowsSource
				case "calc.js":
					src = client.CalcSource
				}
				return api.OnLoadResult{Contents: &src, Loader: api.LoaderJS}, nil
			})
	},
}

// Package appbuild implements the weft build command.
package appbuild

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/assets"
	"github.com/weftwood/weftwood/bundle"
	"github.com/weftwood/weftwood/compiler"
)

// Config describes the app's weft.json.
type Config struct {
	Output     string         `json:"output"`
	Routes     string         `json:"routes"`
	Navigation bool           `json:"navigation"`
	TypeScript bool           `json:"typescript"` // read by weft check and weft lsp
	JS         map[string]js  `json:"js"`
	CSS        map[string]css `json:"css"`
	Dev        *dev           `json:"dev"`
	Budget     *budget        `json:"budget"`
}

type dev struct {
	Args []string `json:"args"`
}

// DevArgs gives the app the loopback address selected by the dev server.
func (c Config) DevArgs(addr string) []string {
	args := []string{"-addr", "{addr}"}
	if c.Dev != nil && c.Dev.Args != nil {
		args = slices.Clone(c.Dev.Args)
	}
	for i, arg := range args {
		args[i] = strings.ReplaceAll(arg, "{addr}", addr)
	}
	return args
}

// HasTailwind reports whether template changes can affect the asset build.
func (c Config) HasTailwind() bool {
	for _, entry := range c.CSS {
		if entry.Tailwind {
			return true
		}
	}
	return false
}

type js struct {
	Path     string `json:"path"`
	Deferred bool   `json:"deferred"`
}

type css struct {
	Path     string `json:"path"`
	Tailwind bool   `json:"tailwind"`
}

var logicalName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
var publicPath = regexp.MustCompile(`^[-a-zA-Z0-9_.@+]+(/[-a-zA-Z0-9_.@+]+)*$`)

// Run generates or checks the build config in each named app directory.
func Run(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft build", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "check generated assets without writing")
	pages := flags.Bool("pages", false, "list the JavaScript that each page loads")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	dirs := flags.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}
	status := 0
	for _, dir := range dirs {
		if err := build(context.Background(), dir, *check, *pages, stderr); err != nil {
			fmt.Fprintf(stderr, "weft build: %s: %v\n", dir, err)
			status = 1
		}
	}
	return status
}

// ReadConfig reads and validates the app's weft.json.
func ReadConfig(dir string) (Config, error) {
	var cfg Config
	raw, err := os.ReadFile(filepath.Join(dir, "weft.json"))
	if err != nil {
		return cfg, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return cfg, errors.New("weft.json: expected exactly one JSON object")
	}
	if cfg.Output == PublicDir || cfg.Routes == PublicDir {
		return cfg, fmt.Errorf("weft.json: %s is for files served as they are; choose another output and routes directory", PublicDir)
	}
	if !token.IsIdentifier(cfg.Output) || cfg.Output == "_" || cfg.Output == "main" || strings.HasPrefix(cfg.Output, "_") {
		return cfg, errors.New("weft.json: output must be a Go package name in a direct child directory")
	}
	root, err := compiler.ResolveRoutes(dir, cfg.Routes, cfg.Output)
	if err != nil {
		return cfg, err
	}
	if cfg.Navigation && root == "" {
		return cfg, errors.New("weft.json: navigation requires file-based routes")
	}
	if root == "" && len(cfg.JS)+len(cfg.CSS) == 0 {
		return cfg, errors.New("weft.json: at least one JS or CSS entry is required")
	}
	if cfg.Dev != nil && cfg.Dev.Args != nil && !slices.ContainsFunc(cfg.Dev.Args, func(arg string) bool {
		return strings.Contains(arg, "{addr}")
	}) {
		return cfg, errors.New("weft.json: dev.args must include {addr}")
	}
	if err := cfg.Budget.validate(root != ""); err != nil {
		return cfg, err
	}
	for name, entry := range cfg.JS {
		if !logicalName.MatchString(name) || !filepath.IsLocal(entry.Path) || root != "" && strings.HasPrefix(name, "weft-route-") {
			return cfg, fmt.Errorf("weft.json: invalid JS entry %q", name)
		}
	}
	for name, entry := range cfg.CSS {
		if !logicalName.MatchString(name) || !filepath.IsLocal(entry.Path) || root != "" && strings.HasPrefix(name, "weft-route-") {
			return cfg, fmt.Errorf("weft.json: invalid CSS entry %q", name)
		}
		if _, exists := cfg.JS[name]; exists {
			return cfg, fmt.Errorf("weft.json: duplicate entry %q", name)
		}
	}
	return cfg, nil
}

func build(ctx context.Context, dir string, check, listPages bool, stderr io.Writer) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	cfg, err := ReadConfig(dir)
	if err != nil {
		return err
	}
	generated, status := compiler.GenerateApp(dir, check, stderr)
	if status != 0 {
		return errors.New("weft gen failed")
	}

	tree, app, err := buildAssets(ctx, dir, cfg, check, stderr)
	if err != nil {
		return err
	}
	pages := weighPages(cfg, generated.Pages, tree, app)
	var raw, compressed, public int
	for name, data := range tree {
		switch {
		case strings.HasPrefix(name, "raw/"):
			raw += len(data)
		case strings.HasPrefix(name, "gzip/"):
			compressed += len(data)
		case strings.HasPrefix(name, PublicDir+"/raw/"):
			public += len(data)
		}
	}
	fmt.Fprintf(stderr, "weft build: %s: %d B raw, %d B gzip variants", filepath.Join(dir, cfg.Output), raw, compressed)
	if public != 0 {
		fmt.Fprintf(stderr, ", %d B from %s", public, PublicDir)
	}
	if len(pages) != 0 {
		if p := heaviest(pages); p.path == "" {
			fmt.Fprintf(stderr, "; a page loads %s of JS", kilobytes(p.size))
		} else {
			fmt.Fprintf(stderr, "; heaviest page %s loads %s of JS", p.path, kilobytes(p.size))
		}
	}
	fmt.Fprintln(stderr)
	if listPages {
		for _, p := range pages {
			fmt.Fprintf(stderr, "%10s  %s\n", kilobytes(p.size), cmp.Or(p.path, "all eager entries"))
		}
	}
	return cfg.Budget.check(pages)
}

// buildAssets generates the deterministic output tree after the compiler has run.
func buildAssets(ctx context.Context, dir string, cfg Config, check bool, stderr io.Writer) (map[string][]byte, *bundle.App, error) {
	// Report orphaned directories before invoking the bundler in check mode.
	if check {
		orphans, err := orphanOutputs(dir, cfg.Output)
		if err != nil {
			return nil, nil, err
		}
		if len(orphans) != 0 {
			return nil, nil, fmt.Errorf("orphaned generated output: %s", strings.Join(orphans, ", "))
		}
	}
	tree, app, err := prepareAssets(ctx, dir, cfg, stderr)
	if err != nil {
		return nil, nil, err
	}
	if check {
		return tree, app, syncOutput(filepath.Join(dir, cfg.Output), tree, true)
	}
	return tree, app, PublishAssets(dir, cfg, tree)
}

// prepareAssets bundles browser assets without replacing the output package.
func prepareAssets(ctx context.Context, dir string, cfg Config, stderr io.Writer) (map[string][]byte, *bundle.App, error) {
	entries, err := jsEntries(dir, cfg)
	if err != nil {
		return nil, nil, err
	}
	var app *bundle.App
	if len(entries) > 0 {
		app, err = bundle.BuildApp(entries, bundle.Options{Minify: true, WorkingDir: dir})
		if err != nil {
			return nil, nil, err
		}
	}
	tree, err := generate(ctx, dir, cfg, app, compileTailwind, stderr)
	if err != nil {
		return nil, nil, err
	}
	return tree, app, ctx.Err()
}

// PublishAssets replaces the generated asset package and removes old builds.
func PublishAssets(dir string, cfg Config, tree map[string][]byte) error {
	orphans, err := orphanOutputs(dir, cfg.Output)
	if err != nil {
		return err
	}
	if err := syncOutput(filepath.Join(dir, cfg.Output), tree, false); err != nil {
		return err
	}
	for _, orphan := range orphans {
		if err := os.RemoveAll(orphan); err != nil {
			return err
		}
	}
	return nil
}

func jsEntries(dir string, cfg Config) (map[string]string, error) {
	root, err := compiler.ResolveRoutes(dir, cfg.Routes, cfg.Output)
	if err != nil {
		return nil, err
	}
	entries, err := compiler.RouteEntries(root)
	if err != nil {
		return nil, err
	}
	for name, entry := range cfg.JS {
		if _, exists := entries[name]; exists {
			return nil, fmt.Errorf("JS entry %q conflicts with a generated route entry", name)
		}
		entries[name] = entry.Path
	}
	return entries, nil
}

func generate(ctx context.Context, dir string, cfg Config, app *bundle.App,
	buildTailwind func(context.Context, string, string, io.Writer) ([]byte, error), stderr io.Writer,
) (map[string][]byte, error) {
	manifest := assets.Manifest{Entries: make(map[string]string), Preloads: make(map[string][]string)}
	tree := make(map[string][]byte)
	var err error
	if manifest.Public, err = addPublic(dir, cfg, tree); err != nil {
		return nil, err
	}
	files := make(map[string][]byte)
	if app != nil {
		files, manifest.Entries, manifest.Styles = maps.Clone(app.Files), maps.Clone(app.Manifest), app.Styles
		var deferred []string
		for name, entry := range cfg.JS {
			if entry.Deferred {
				if app.Styles[name] != "" {
					return nil, fmt.Errorf("deferred entry %q imports CSS, which no page would load; import it from an eager entry or a css entry", name)
				}
				deferred = append(deferred, app.Manifest[name])
			}
		}
		for name, imports := range app.StaticImports {
			if cfg.JS[name].Deferred {
				continue
			}
			for _, dep := range imports {
				if slices.Contains(deferred, dep) {
					return nil, fmt.Errorf("eager entry %q imports deferred entry %s", name, dep)
				}
			}
			manifest.Preloads[name] = append([]string{}, imports...)
		}
	}
	for name, entry := range cfg.CSS {
		if _, exists := manifest.Entries[name]; exists {
			return nil, fmt.Errorf("CSS entry %q conflicts with a JavaScript entry", name)
		}
		var data []byte
		var err error
		if entry.Tailwind {
			data, err = buildTailwind(ctx, dir, entry.Path, stderr)
		} else {
			data, err = os.ReadFile(filepath.Join(dir, entry.Path))
		}
		if err != nil {
			return nil, fmt.Errorf("CSS entry %q: %w", name, err)
		}
		data = versionURLs(data, manifest)
		digest := sha256.Sum256(data)
		url := fmt.Sprintf("%s%s-%x.css", assets.Prefix, name, digest[:8])
		manifest.Entries[name], files[url] = url, data
	}

	for url, data := range files {
		name := strings.TrimPrefix(url, assets.Prefix)
		if !publicPath.MatchString(name) {
			return nil, fmt.Errorf("unsupported public asset path %q", url)
		}
		tree["raw/"+name] = data
		if compressible(name) {
			if tree["gzip/"+name], err = compress(data); err != nil {
				return nil, err
			}
		}
	}
	data, err := json.MarshalIndent(struct {
		Generator string `json:"generator"`
		assets.Manifest
	}{generatorName, manifest}, "", "  ")
	if err != nil {
		return nil, err
	}
	tree[manifestFile] = append(data, '\n')
	previous, err := readRetained(filepath.Join(dir, cfg.Output))
	if err != nil {
		return nil, err
	}
	if err := previous.addTo(tree); err != nil {
		return nil, err
	}
	if tree[generatedFile], err = embedSource(cfg.Output, tree); err != nil {
		return nil, err
	}
	tree["assets_dev_gen.go"], err = format.Source(fmt.Appendf(nil, `%s//go:build weftdev

package %s

import (
	"os"

	"github.com/weftwood/weftwood/assets"
)

// Build serves the live asset tree published by weft dev.
var Build = assets.FromDevDir(os.Getenv("WEFT_DEV_ASSETS"), os.Getenv("WEFT_DEV_MANIFEST"))
`, generatedHeader, cfg.Output))
	return tree, err
}

// embedSource generates the production package for the files in tree.
func embedSource(pkg string, tree map[string][]byte) ([]byte, error) {
	patterns := manifestFile
	for _, dir := range []string{"raw", "gzip", PublicDir, strings.TrimSuffix(retainedDir, "/")} {
		for name := range tree {
			if strings.HasPrefix(name, dir+"/") {
				patterns += " all:" + dir
				break
			}
		}
	}
	return format.Source(fmt.Appendf(nil, `%s//go:build !weftdev

package %s

import (
	"embed"

	"github.com/weftwood/weftwood/assets"
)

//go:embed %s
var files embed.FS

// Build contains the embedded assets and their manifest.
var Build = assets.FromFS(files)
`, generatedHeader, pkg, patterns))
}

func compressible(name string) bool {
	switch path.Ext(strings.ToLower(name)) {
	case ".js", ".mjs", ".css", ".html", ".json", ".map", ".svg", ".txt", ".xml", ".wasm",
		".ico", ".ttf", ".otf", ".md", ".csv", ".webmanifest":
		return true
	}
	return false
}

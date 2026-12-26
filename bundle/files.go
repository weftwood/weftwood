package bundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/evanw/esbuild/pkg/api"
)

// Importing one of these gives its public URL.
var fileLoaders = map[string]api.Loader{
	".avif": api.LoaderFile, ".gif": api.LoaderFile, ".ico": api.LoaderFile, ".jpeg": api.LoaderFile,
	".jpg": api.LoaderFile, ".png": api.LoaderFile, ".svg": api.LoaderFile, ".webp": api.LoaderFile,
	".eot": api.LoaderFile, ".otf": api.LoaderFile, ".ttf": api.LoaderFile, ".woff": api.LoaderFile, ".woff2": api.LoaderFile,
	".mp3": api.LoaderFile, ".mp4": api.LoaderFile, ".ogg": api.LoaderFile, ".wav": api.LoaderFile, ".webm": api.LoaderFile,
	".glb": api.LoaderFile, ".wasm": api.LoaderFile,
}

// IsFile reports whether scripts and stylesheets can import name as a file.
func IsFile(name string) bool {
	return fileLoaders[strings.ToLower(filepath.Ext(name))] != 0
}

// workers collects the files of bundled workers, which are separate builds.
type workers struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (w *workers) reset() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.files = make(map[string][]byte)
}

// filesPlugin adds the ?url and ?worker imports, and leaves /paths in CSS alone.
func filesPlugin(options api.BuildOptions, w *workers) api.Plugin {
	return api.Plugin{Name: "weftwood-files", Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: `\?(url|worker|worker&url)$`},
			func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				at := strings.LastIndexByte(args.Path, '?')
				found := b.Resolve(args.Path[:at], api.ResolveOptions{
					Importer: args.Importer, Namespace: args.Namespace, ResolveDir: args.ResolveDir, Kind: args.Kind,
				})
				if len(found.Errors) != 0 {
					return api.OnResolveResult{Errors: found.Errors}, nil
				}
				if args.Path[at:] == "?url" {
					return api.OnResolveResult{Path: found.Path, Namespace: "weft-url"}, nil
				}
				return api.OnResolveResult{Path: found.Path, Suffix: args.Path[at:], Namespace: "weft-worker"}, nil
			})
		b.OnResolve(api.OnResolveOptions{Filter: `^/`},
			func(args api.OnResolveArgs) (api.OnResolveResult, error) {
				if args.Kind != api.ResolveCSSURLToken {
					return api.OnResolveResult{}, nil
				}
				return api.OnResolveResult{Path: args.Path, External: true}, nil
			})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "weft-url"},
			func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				data, err := os.ReadFile(args.Path)
				contents := string(data)
				return api.OnLoadResult{Contents: &contents, Loader: api.LoaderFile}, err
			})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "weft-worker"},
			func(args api.OnLoadArgs) (api.OnLoadResult, error) {
				location, errs, err := w.build(args.Path, options)
				if err != nil || len(errs) != 0 {
					return api.OnLoadResult{Errors: errs}, err
				}
				contents := fmt.Sprintf("export default %q;", location)
				if args.Suffix == "?worker" {
					contents = fmt.Sprintf(`export default function (options) { return new Worker(%q, { ...options, type: "module" }); }`, location)
				}
				return api.OnLoadResult{Contents: &contents, Loader: api.LoaderJS}, nil
			})
	}}
}

// build bundles a worker into one module and returns its public URL.
func (w *workers) build(entry string, options api.BuildOptions) (string, []api.Message, error) {
	options.EntryPoints, options.EntryPointsAdvanced = []string{entry}, nil
	options.EntryNames = options.AssetNames
	options.Splitting = false
	options.Plugins = []api.Plugin{runtimePlugin, filesPlugin(options, w)}
	result := api.Build(options)
	if len(result.Errors) != 0 {
		return "", result.Errors, nil
	}
	var meta struct {
		Outputs map[string]struct{ EntryPoint string }
	}
	if err := json.Unmarshal([]byte(result.Metafile), &meta); err != nil {
		return "", nil, err
	}
	location := ""
	files := make(map[string][]byte)
	for _, output := range result.OutputFiles {
		file, err := outputURL(output.Path, options)
		if err != nil {
			return "", nil, err
		}
		files[file] = output.Contents
	}
	for output, info := range meta.Outputs {
		if info.EntryPoint == "" || path.Ext(output) != ".js" {
			continue
		}
		var err error
		if location, err = outputURL(output, options); err != nil {
			return "", nil, err
		}
	}
	if location == "" {
		return "", nil, errors.New("bundle: no JavaScript output for worker " + entry)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	maps.Copy(w.files, files)
	return location, nil, nil
}

// Package bundle builds browser JavaScript for Weftwood apps with esbuild's Go
// API, in-process. The runtime is resolved from the embedded copy in package
// client, so no Node.js or node_modules is required.
package bundle

import (
	"errors"
	"fmt"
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
	r := api.Build(api.BuildOptions{
		EntryPoints:       []string{entry},
		Bundle:            true,
		Write:             false,
		Format:            api.FormatESModule,
		Target:            api.ES2020,
		MinifySyntax:      opt.Minify,
		MinifyWhitespace:  opt.Minify,
		MinifyIdentifiers: opt.Minify,
		LogLevel:          api.LogLevelSilent,
		Plugins:           []api.Plugin{runtimePlugin},
	})
	if len(r.Errors) > 0 {
		msgs := make([]string, 0, len(r.Errors))
		for _, e := range r.Errors {
			loc := ""
			if e.Location != nil {
				loc = fmt.Sprintf("%s:%d:%d: ", e.Location.File, e.Location.Line, e.Location.Column)
			}
			msgs = append(msgs, loc+e.Text)
		}
		return nil, errors.New(strings.Join(msgs, "\n"))
	}
	return r.OutputFiles[0].Contents, nil
}

var runtimePlugin = api.Plugin{
	Name: "weftwood-runtime",
	Setup: func(b api.PluginBuild) {
		b.OnResolve(api.OnResolveOptions{Filter: "^" + strings.ReplaceAll(client.ImportPath, "/", "\\/") + "$"},
			func(api.OnResolveArgs) (api.OnResolveResult, error) {
				return api.OnResolveResult{Path: "runtime.js", Namespace: "weftwood"}, nil
			})
		b.OnLoad(api.OnLoadOptions{Filter: ".*", Namespace: "weftwood"},
			func(api.OnLoadArgs) (api.OnLoadResult, error) {
				src := client.Source
				return api.OnLoadResult{Contents: &src, Loader: api.LoaderJS}, nil
			})
	},
}

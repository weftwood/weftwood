package bundle

import (
	"os"
	"path/filepath"
	"regexp"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/weftwood/weftwood/client"
)

var (
	runtimeImport = regexp.MustCompile(`(?m)^import \* as (\w+)Runtime from "@weftwood/runtime";$`)
	registration  = regexp.MustCompile(`(?m)^(\w+)Runtime\.island\(`)
	stateSignal   = regexp.MustCompile(`(?m)^(  const (\w+) = (\w+))Runtime\.signal(<[^>\n]*>)?\(`)
)

// keepStatePlugin names the state signals of generated island modules, so that
// client/src/dev.js can save and restore them. It adds no lines, which keeps
// source maps right.
var keepStatePlugin = api.Plugin{
	Name: "weftwood-keep-state",
	Setup: func(b api.PluginBuild) {
		b.OnLoad(api.OnLoadOptions{Filter: `_weft\.client\.ts$`}, func(args api.OnLoadArgs) (api.OnLoadResult, error) {
			data, err := os.ReadFile(args.Path)
			if err != nil {
				return api.OnLoadResult{}, err
			}
			code := string(data)
			if stateSignal.MatchString(code) {
				code = runtimeImport.ReplaceAllString(code, `$0 import * as ${1}Dev from "`+client.DevImportPath+`";`)
				code = registration.ReplaceAllString(code, `${1}Dev.island(`)
				code = stateSignal.ReplaceAllString(code, `${1}Dev.state${4}(${3}Root, "$2", `)
			}
			return api.OnLoadResult{Contents: &code, Loader: api.LoaderTS, ResolveDir: filepath.Dir(args.Path)}, nil
		})
	},
}

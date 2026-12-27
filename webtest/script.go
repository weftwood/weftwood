package webtest

import (
	"crypto/sha256"
	"fmt"
	"mime"
	"net/url"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/evanw/esbuild/pkg/api"
)

// The engine has no modules and lacks some new syntax, so scripts go through
// esbuild first: modules become functions that ask for their imports.

type compiledKey struct {
	sum    [sha256.Size]byte
	name   string
	module bool
}

var compiledScripts sync.Map // compiledKey to *goja.Program

func compileScript(name, source string, module bool) (*goja.Program, error) {
	key := compiledKey{sha256.Sum256([]byte(source)), name, module}
	if p, ok := compiledScripts.Load(key); ok {
		return p.(*goja.Program), nil
	}
	options := api.TransformOptions{
		Loader: api.LoaderJS, Target: api.ES2017, Sourcefile: name, LogLevel: api.LogLevelSilent,
		Supported: map[string]bool{"bigint": true},
	}
	if module {
		options.Format = api.FormatCommonJS
		options.Supported["dynamic-import"] = false
		options.Define = map[string]string{"import.meta.url": "__weftModuleURL"}
	}
	result := api.Transform(source, options)
	if len(result.Errors) > 0 {
		m := result.Errors[0]
		at := name
		if m.Location != nil {
			at = fmt.Sprintf("%s:%d:%d", name, m.Location.Line, m.Location.Column+1)
		}
		if strings.HasPrefix(m.Text, "Top-level await") {
			return nil, fmt.Errorf("%s: webtest cannot run a module with await outside a function; test this page in Chrome", at)
		}
		return nil, fmt.Errorf("%s: %s", at, m.Text)
	}
	code := string(result.Code)
	if module {
		code = "(function (require, module, exports, __weftModuleURL) { " + code + "\n})"
	}
	p, err := goja.Compile(name, code, false)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	compiledScripts.Store(key, p)
	return p, nil
}

// runScript runs a <script>. It reports whether the script could be loaded.
func (w *window) runScript(src, code string, module bool, nonce string) bool {
	where := src
	if src == "" {
		if !w.policy.inline("script-src-elem", code, nonce) {
			w.b.problem("the page's Content-Security-Policy blocks this inline script: %.100s", strings.TrimSpace(code))
			return false
		}
		where = w.b.url.String()
	} else {
		if u, err := url.Parse(src); err != nil || !sameOrigin(u) {
			w.b.note("skipped the script %s: %v", src, errOutside)
			return false
		}
		if !w.policy.allows("script-src-elem", src, nonce) {
			w.b.problem("the page's Content-Security-Policy blocks the script %s", src)
			return false
		}
	}
	if module && src != "" {
		if _, err := w.require(src); err != nil {
			w.fail(err)
			return false
		}
		return true
	}
	if src != "" {
		text, err := w.source(src)
		if err != nil {
			w.b.problem("script %v", err)
			return false
		}
		code = text
	}
	p, err := compileScript(where, code, module)
	if err != nil {
		w.b.problem("%v", err)
		return false
	}
	if module {
		_, err = w.define(where, p, w.vm.NewObject())
	} else {
		_, err = w.vm.RunProgram(p)
	}
	if err != nil {
		w.fail(err)
	}
	return true
}

func (w *window) source(src string) (string, error) {
	res, err := w.b.subresource(src, "script")
	if err != nil {
		return "", err
	}
	media, _, _ := mime.ParseMediaType(res.header.Get("Content-Type"))
	if !strings.HasSuffix(media, "javascript") && !strings.HasSuffix(media, "ecmascript") {
		return "", fmt.Errorf("GET %s has the type %q, which browsers do not run as a script", res.url.RequestURI(), media)
	}
	return string(res.body), nil
}

// require returns the exports of the module at src, running it if this page
// has not yet done so.
func (w *window) require(src string) (*goja.Object, error) {
	if m, ok := w.modules[src]; ok {
		return m.Get("exports").ToObject(w.vm), nil
	}
	text, err := w.source(src)
	if err != nil {
		return nil, fmt.Errorf("module %w", err)
	}
	p, err := compileScript(src, text, true)
	if err != nil {
		return nil, err
	}
	m := w.vm.NewObject()
	w.modules[src] = m
	exports, err := w.define(src, p, m)
	if err != nil {
		delete(w.modules, src)
	}
	return exports, err
}

func (w *window) define(src string, p *goja.Program, m *goja.Object) (*goja.Object, error) {
	vm := w.vm
	_ = m.Set("exports", vm.NewObject())
	v, err := vm.RunProgram(p)
	if err != nil {
		return nil, err
	}
	run, _ := goja.AssertFunction(v)
	require := func(f goja.FunctionCall) goja.Value {
		name := f.Argument(0).String()
		if !strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") && !strings.Contains(name, "://") {
			panic(vm.NewTypeError("Failed to resolve module specifier %q in %s; build the app's scripts with weft build", name, src))
		}
		parts := parseURL(name, src)
		if parts == nil {
			panic(vm.NewTypeError("Failed to resolve module specifier %q", name))
		}
		exports, err := w.require(parts[0].(string))
		if err != nil {
			if ex, ok := err.(*goja.Exception); ok {
				panic(ex.Value())
			}
			panic(vm.NewTypeError("Failed to load %v", err))
		}
		return exports
	}
	if _, err := run(goja.Undefined(), vm.ToValue(require), m, m.Get("exports"), vm.ToValue(src)); err != nil {
		return nil, err
	}
	return m.Get("exports").ToObject(vm), nil
}

// inlineHandler compiles an attribute such as onclick.
func (w *window) inlineHandler(tag, name, code string) goja.Value {
	if !w.policy.inline("script-src-attr", code, "") {
		w.b.problem("the page's Content-Security-Policy blocks %s=%q on <%s>", name, code, tag)
		return goja.Null()
	}
	v, err := w.vm.RunScript(name, "(function (event) { "+code+"\n})")
	if err != nil {
		w.fail(err)
		return goja.Null()
	}
	return v
}

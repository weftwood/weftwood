package lsp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	runtimejs "github.com/weftwood/weftwood/client"
	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/tsc"
)

// wantsTypeScript reports whether the weft.json nearest to dir, within the Go
// module, has "typescript": true.
func wantsTypeScript(dir string) bool {
	root := moduleRoot(dir)
	for {
		data, err := os.ReadFile(filepath.Join(dir, "weft.json"))
		if err == nil {
			var config struct {
				TypeScript bool `json:"typescript"`
			}
			return json.Unmarshal(data, &config) == nil && config.TypeScript
		}
		if dir == root || dir == filepath.Dir(dir) {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

var ownError func(string) // for tests

func hasScripts(pkg *compiler.Package) bool {
	return slices.ContainsFunc(pkg.Files, func(f compiler.File) bool { return f.Client != nil })
}

// checkScripts returns the TypeScript errors of the packages that ask for them.
func checkScripts(packages []*compiler.Package, stderr io.Writer) ([]compiler.Diagnostic, error) {
	packages = slices.DeleteFunc(slices.Clone(packages), func(pkg *compiler.Package) bool {
		return !hasScripts(pkg) || !wantsTypeScript(pkg.Dir)
	})
	if len(packages) == 0 {
		return nil, nil
	}
	binary, err := tsc.Installed()
	if err == nil && binary == "" {
		fmt.Fprintf(stderr, "weft check: downloading TypeScript %s\n", tsc.Version)
		binary, err = tsc.Install(context.Background())
	}
	if err != nil {
		return nil, err
	}
	return scriptErrors(binary, packages, readDisk)
}

// TS7016 says that an npm package has no types. Its imports then have type any.
const noTypes = "TS7016"

var scriptLine = regexp.MustCompile(`^(.+?)\((\d+),(\d+)\): error (TS\d+): (.*)$`)

// scriptErrors runs TypeScript on the generated modules of packages from one Go
// module, and on the files they import. The modules are in a temporary directory
// that TypeScript sees as one with the app.
func scriptErrors(binary string, packages []*compiler.Package, read func(string) ([]byte, error)) ([]compiler.Diagnostic, error) {
	root, err := filepath.EvalSymlinks(moduleRoot(packages[0].Dir))
	if err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp("", "weft-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	if temp, err = filepath.EvalSymlinks(temp); err != nil {
		return nil, err
	}

	types := filepath.Join(temp, "weftwood.d.ts")
	names := []string{types}
	if err := os.WriteFile(types, []byte(runtimejs.Types), 0o600); err != nil {
		return nil, err
	}
	modules := make(map[string]*compiler.File) // by path in temp
	sources := make(map[string]string)         // the same, to the path that the caller knows
	for _, pkg := range packages {
		for i := range pkg.Files {
			f := &pkg.Files[i]
			if f.Client == nil {
				continue
			}
			dir, err := filepath.EvalSymlinks(filepath.Dir(f.ClientPath))
			if err != nil {
				return nil, err
			}
			rel, err := filepath.Rel(root, dir)
			if err != nil {
				return nil, err
			}
			path := filepath.Join(temp, rel, filepath.Base(f.ClientPath))
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(path, f.Client, 0o600); err != nil {
				return nil, err
			}
			if err := linkModules(root, temp, dir); err != nil {
				return nil, err
			}
			modules[path], names = f, append(names, path)
			sources[path] = f.Path
		}
	}
	config, err := json.Marshal(map[string]any{
		"files": names,
		"compilerOptions": map[string]any{
			"strict": true, "noEmit": true, "skipLibCheck": true,
			"target": "esnext", "lib": []string{"esnext", "dom", "dom.iterable"}, "types": []string{},
			"module": "esnext", "moduleResolution": "bundler", "allowImportingTsExtensions": true, "resolveJsonModule": true,
			"rootDirs": []string{temp, root},
		},
	})
	if err != nil {
		return nil, err
	}
	project := filepath.Join(temp, "tsconfig.json")
	if err := os.WriteFile(project, config, 0o600); err != nil {
		return nil, err
	}

	cmd := exec.Command(binary, "--pretty", "false", "--project", project)
	cmd.Dir = temp
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	if exit := (*exec.ExitError)(nil); runErr != nil && !errors.As(runErr, &exit) {
		return nil, fmt.Errorf("run TypeScript: %w", runErr)
	}

	type found struct {
		path         string
		line, column int
		code         string
		message      string
	}
	var list []found
	for line := range strings.Lines(out.String()) {
		line = strings.TrimRight(line, "\r\n")
		if m := scriptLine.FindStringSubmatch(line); m != nil {
			f := found{path: filepath.FromSlash(m[1]), code: m[4], message: m[5]}
			if !filepath.IsAbs(f.path) {
				f.path = filepath.Join(temp, f.path)
			}
			f.line, _ = strconv.Atoi(m[2])
			f.column, _ = strconv.Atoi(m[3])
			list = append(list, f)
		} else if len(list) != 0 && strings.HasPrefix(line, " ") {
			list[len(list)-1].message += " " + strings.TrimSpace(line)
		}
	}
	if runErr != nil && len(list) == 0 {
		return nil, fmt.Errorf("TypeScript: %w\n%s", runErr, strings.TrimSpace(out.String()))
	}

	var result []compiler.Diagnostic
	texts := make(map[string]*text)
	load := func(path string, read func(string) ([]byte, error)) *text {
		if texts[path] == nil {
			src, err := read(path)
			if err != nil {
				return nil
			}
			texts[path] = newText(string(src))
		}
		return texts[path]
	}
	for _, e := range list {
		if e.code == noTypes {
			continue
		}
		path := e.path
		module := modules[path]
		if module == nil {
			module = &compiler.File{Path: path}
			if rel, err := filepath.Rel(temp, path); err != nil || filepath.IsLocal(rel) {
				continue
			}
		}
		t := load(path, os.ReadFile)
		if t == nil {
			continue
		}
		at := t.offset(position{e.line - 1, e.column - 1})
		if module.Client != nil {
			var ok bool
			if at, ok = module.Source(at); !ok {
				if ownError != nil {
					ownError(fmt.Sprintf("%s:%d: %s", path, e.line, e.message))
				}
				continue // in the compiler's own code
			}
			if path, t = sources[path], load(sources[path], read); t == nil {
				continue
			}
		}
		start, end := t.name(at)
		d := compiler.Diagnostic{File: path, Code: e.code, Severity: "error", Message: e.message}
		d.Line, d.Column = t.lineColumn(start)
		d.EndLine, d.EndColumn = t.lineColumn(end)
		result = append(result, d)
	}
	return result, nil
}

// linkModules makes the npm packages that files in dir can import available to
// the same place in temp.
func linkModules(root, temp, dir string) error {
	for {
		rel, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		if !filepath.IsLocal(rel) {
			rel = "." // above the Go module, as in a repository with several
		}
		from, to := filepath.Join(dir, "node_modules"), filepath.Join(temp, rel, "node_modules")
		if info, err := os.Stat(from); err == nil && info.IsDir() {
			if _, err := os.Lstat(to); errors.Is(err, os.ErrNotExist) {
				if err := linkDir(from, to); err != nil {
					return err
				}
			}
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}

func linkDir(from, to string) error {
	err := os.Symlink(from, to)
	if err != nil && runtime.GOOS == "windows" {
		// Symbolic links need a permission there; junctions do not.
		return exec.Command("cmd", "/c", "mklink", "/J", to, from).Run()
	}
	return err
}

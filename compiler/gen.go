package compiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/weftwood/weftwood/internal/atomicfile"
)

// RunGen runs the weft gen subcommand and returns a process exit code.
func RunGen(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft gen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "check generated files without writing")
	asJSON := flags.Bool("json", false, "print compiler diagnostics as JSON lines")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	dirs := flags.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}

	status := 0
	for _, dir := range dirs {
		_, code := generateDir(dir, true, *check, *asJSON, false, stderr)
		status = max(status, code)
	}
	return status
}

// DevFile holds the literal-override metadata for one compiled .weft source.
type DevFile struct {
	Path         string
	FileID       string
	Literals     []string
	SkeletonHash [32]byte
	Route        bool
}

// DevGenResult summarizes one development generation pass.
type DevGenResult struct {
	ClientChanged     bool
	RouteTableChanged bool
	Files             []DevFile
	Pages             []RoutePage
}

// GenerateApp is weft gen for one app directory. The result includes its pages.
func GenerateApp(dir string, check bool, stderr io.Writer) (DevGenResult, int) {
	return generateDir(dir, true, check, false, false, stderr)
}

// GenerateDev generates an app or a single package and removes owned outputs
// for deleted sources. It reports whether any generated client module changed.
func GenerateDev(dir string, recursive bool, stderr io.Writer) (clientChanged bool, status int) {
	res, status := generateDir(dir, recursive, false, false, true, stderr)
	return res.ClientChanged, status
}

// GenerateDevFiles generates an app or a single package, removes owned outputs
// for deleted sources, and returns per-file literal metadata for dev mode.
func GenerateDevFiles(dir string, recursive bool, stderr io.Writer) (DevGenResult, int) {
	return generateDir(dir, recursive, false, false, true, stderr)
}

func generateDir(dir string, recursive, check, asJSON, prune bool, stderr io.Writer) (res DevGenResult, status int) {
	dir = filepath.Clean(dir)
	encoder := json.NewEncoder(stderr)
	fail := func(err error) {
		fmt.Fprintln(stderr, err)
		status = 1
	}
	report := func(d Diagnostic) {
		if asJSON {
			if err := encoder.Encode(d); err != nil {
				fail(err)
			}
		} else if d.Severity == "warning" {
			fmt.Fprintln(stderr, d.String()+" (warning)")
		} else {
			fmt.Fprintln(stderr, d.String())
		}
		if d.Severity == "error" {
			status = 1
		}
	}
	roots := make(map[string]bool)
	compiled := make(compileCache)
	if recursive {
		root, err := owningRoutes(dir)
		if err != nil {
			fail(err)
			return DevGenResult{}, status
		}
		if root != "" {
			res = generateRoutes(root, compiled, check, report, fail)
			return res, status
		}
	}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			fail(err)
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if roots[path] {
				routes := generateRoutes(path, compiled, check, report, fail)
				res.ClientChanged = res.ClientChanged || routes.ClientChanged
				res.RouteTableChanged = res.RouteTableChanged || routes.RouteTableChanged
				res.Files = append(res.Files, routes.Files...)
				if filepath.Dir(path) == dir { // not of an app inside this one
					res.Pages = routes.Pages
				}
				return filepath.SkipDir
			}
			if path != dir && (!recursive || name == "vendor" || name == "node_modules" ||
				strings.HasPrefix(name, ".") || strings.ContainsAny(name, "[]()")) {
				return filepath.SkipDir
			}
			if recursive {
				if path != dir {
					if _, err := os.Stat(filepath.Join(path, "weft.json")); errors.Is(err, fs.ErrNotExist) {
						return nil
					}
				}
				root, err := configuredRoutes(path)
				if err != nil {
					fail(err)
				} else if root != "" {
					roots[root] = true
				}
			}
			return nil
		}
		if path == dir {
			fail(fmt.Errorf("weft gen: %s is not a directory", dir))
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		if suffix := generatedSuffix(name); suffix != "" {
			owned, err := hasHeader(path, routeHeader)
			if err != nil {
				fail(err)
				return nil
			}
			if owned {
				removed, err := pruneRouteOutput(path, check)
				if err != nil {
					fail(err)
				}
				res.ClientChanged = res.ClientChanged || removed && suffix == "_weft.client.ts"
				return nil
			}
			if !check && !prune {
				return nil
			}
			removed, err := syncOrphan(path, suffix, check)
			if err != nil {
				fail(err)
			}
			res.ClientChanged = res.ClientChanged || (removed && suffix == "_weft.client.ts")
		}
		if !strings.HasSuffix(name, ".weft") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			fail(err)
			return nil
		}
		out, diags := compiled.compile(path, src)
		for _, d := range diags {
			report(d)
		}
		if out.Go != nil {
			base := strings.TrimSuffix(path, ".weft")
			if _, err := syncGenerated(base+"_weft.go", out.Go, check); err != nil {
				fail(err)
			}
			target := base + "_weft.client.ts"
			var changed bool
			var err error
			if out.Client != nil {
				changed, err = syncGenerated(target, out.Client, check)
			} else {
				changed, err = staleClient(target, check)
			}
			if err != nil {
				fail(err)
			}
			res.ClientChanged = res.ClientChanged || changed
			res.Files = append(res.Files, DevFile{
				Path:         path,
				FileID:       out.FileID,
				Literals:     out.Literals,
				SkeletonHash: out.SkeletonHash,
			})
		}
		return nil
	})
	if err != nil {
		fail(err)
	}
	return res, status
}

// compileCache holds the packages compiled in one pass. Routes look at the
// components they use before the walk may have reached them.
type compileCache map[string]compileResult

type compileResult struct {
	out   Output
	diags []Diagnostic
}

func (c compileCache) compile(path string, src []byte) (Output, []Diagnostic) {
	result, ok := c[path]
	if !ok {
		result.out, result.diags = CompileAssets(path, src)
		c[path] = result
	}
	return result.out, result.diags
}

func generatedSuffix(name string) string {
	for _, suffix := range []string{"_weft.go", "_weft.client.ts"} {
		if strings.HasSuffix(name, suffix) {
			return suffix
		}
	}
	return ""
}

func staleClient(path string, check bool) (bool, error) {
	generated, err := hasGeneratedHeader(path)
	if err != nil || !generated {
		return false, err
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date (source has no islands)", path)
	}
	err = os.Remove(path)
	return err == nil, err
}

func syncOrphan(path, suffix string, check bool) (bool, error) {
	src := strings.TrimSuffix(path, suffix) + ".weft"
	_, err := os.Stat(src)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	generated, err := hasGeneratedHeader(path)
	if err != nil {
		return false, err
	}
	if !generated {
		return false, nil
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date (source %s is missing)", path, src)
	}
	err = os.Remove(path)
	return err == nil, err
}

// IsGenerated reports whether weft wrote the file.
func IsGenerated(path string) (bool, error) { return hasGeneratedHeader(path) }

func hasGeneratedHeader(path string) (bool, error) {
	return hasHeader(path, generatedHeader)
}

func hasHeader(path, want string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() {
		return false, err
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	header := make([]byte, len(want))
	if _, err := io.ReadFull(f, header); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return string(header) == want, nil
}

func syncGenerated(path string, out []byte, check bool) (bool, error) {
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, out) {
		return false, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date", path)
	}
	// Rename a complete file into place so readers never see partial output.
	f, err := os.CreateTemp(filepath.Dir(path), ".weft-gen-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o644); err == nil {
		_, err = f.Write(out)
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return false, errors.Join(err, closeErr)
	}
	err = atomicfile.Rename(f.Name(), path)
	return err == nil, err
}

package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/weftwood/weftwood/compiler"
)

// Check runs weft check: every error in the .weft and Go files of an app,
// without writing any.
func Check(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft check", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "print one JSON object per problem")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: weft check [-json] [dir]\n\nReports compiler errors, Go type errors, go vet problems and, with \"typescript\": true\nin weft.json, TypeScript errors in islands. It writes no files to the app.")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	problems, failure := checkApp(dir, stderr)
	status := 0
	for _, d := range problems {
		if d.Severity == "error" {
			status = 1
		}
		if *asJSON {
			line, err := json.Marshal(d)
			if err != nil {
				fmt.Fprintln(stderr, "weft check:", err)
				return 1
			}
			fmt.Fprintf(stdout, "%s\n", line)
		} else if d.Severity == "warning" {
			fmt.Fprintf(stdout, "%s (warning)\n", d)
		} else {
			fmt.Fprintln(stdout, d)
		}
	}
	if failure != nil {
		fmt.Fprintln(stderr, "weft check:", failure)
		return 1
	}
	return status
}

func checkApp(dir string, stderr io.Writer) ([]compiler.Diagnostic, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	if moduleRoot(root) == "" {
		return nil, fmt.Errorf("%s is not in a Go module", dir)
	}
	var result []compiler.Diagnostic
	failed := false
	add := func(list []compiler.Diagnostic) {
		for _, d := range list {
			failed = failed || d.Severity == "error"
			if rel, err := filepath.Rel(root, d.File); err == nil && filepath.IsAbs(d.File) {
				d.File = filepath.Join(dir, rel)
			}
			result = append(result, d)
		}
	}
	var packages []*compiler.Package
	done := make(analyses)
	err = eachPackage(root, readDisk, done, func(pkg *compiler.Package) error {
		add(pkg.Diagnostics)
		for _, f := range pkg.Files {
			add(f.Diagnostics)
		}
		packages = append(packages, pkg)
		return nil
	})
	if err != nil || failed {
		return result, err // Go errors would only repeat these
	}
	for _, pkg := range packages {
		// Without imports this only parses, which finds out what they are.
		imports := check(pkg, readDisk, make(map[string][]byte), nil).imports()
		add(check(pkg, readDisk, make(map[string][]byte), loadExports(pkg.Dir, imports, nil, done)).goErrors())
	}
	list, err := checkScripts(packages, stderr)
	if err != nil {
		return result, err
	}
	add(list)
	if failed {
		// The errors of the imported package are in the list too.
		isImport := func(d compiler.Diagnostic) bool { return strings.HasSuffix(d.Message, ": "+brokenImport) }
		if causes := slices.DeleteFunc(slices.Clone(result), isImport); len(causes) != 0 {
			result = causes
		}
		return result, nil
	}
	list, err = vet(root, done)
	add(list)
	return result, err
}

var vetLine = regexp.MustCompile(`^(?:vet(?:\.exe)?: )?(.+?\.(?:go|weft)):(\d+):(\d+): (.+)$`)

// vet covers the Go files outside .weft packages, tests, and go vet's own checks.
func vet(root string, done analyses) ([]compiler.Diagnostic, error) {
	temp, err := os.MkdirTemp("", "weft-check-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	args := []string{"vet"}
	overlay, err := writeOverlay(root, temp, "", readDisk, done)
	if err != nil {
		return nil, err
	}
	if overlay != "" {
		args = append(args, "-overlay", overlay)
	}
	cmd := goCommand(root, append(args, "./...")...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	if runErr == nil {
		return nil, nil
	}
	var result []compiler.Diagnostic
	for line := range strings.Lines(out.String()) {
		m := vetLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		d := compiler.Diagnostic{File: m[1], Code: goError, Severity: "error", Message: m[4]}
		d.Line, _ = strconv.Atoi(m[2])
		d.Column, _ = strconv.Atoi(m[3])
		if !filepath.IsAbs(d.File) {
			d.File = filepath.Join(root, d.File)
		}
		result = append(result, d)
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("go vet: %w\n%s", runErr, strings.TrimSpace(out.String()))
	}
	return result, nil
}

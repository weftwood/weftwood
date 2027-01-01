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
	var causes []compiler.Diagnostic  // of imports that do not compile
	reported := make(map[string]bool) // directories of packages with errors of their own
	for _, pkg := range packages {
		// Without imports this only parses, which finds out what they are.
		imports := check(pkg, readDisk, make(map[string][]byte), nil).imports()
		exports := loadExports(pkg.Dir, imports, nil, done)
		for _, d := range check(pkg, readDisk, make(map[string][]byte), exports).goErrors() {
			if list := exports.causesOf(d); len(list) != 0 {
				causes = append(causes, list...)
				continue
			}
			add([]compiler.Diagnostic{d})
			reported[pkg.Dir] = true
		}
	}
	seen := make(map[compiler.Diagnostic]bool)
	for _, d := range causes {
		if !seen[d] && !reported[generatedFrom(d.File)] {
			add([]compiler.Diagnostic{d})
		}
		seen[d] = true
	}
	list, err := checkScripts(packages, stderr)
	if err != nil {
		return result, err
	}
	add(list)
	if failed {
		return result, nil
	}
	list, err = vet(root, done)
	add(list)
	return result, err
}

// generatedFrom returns the directory of the package that a .weft file or its Go
// belongs to, or "" for other files.
func generatedFrom(path string) string {
	dir := filepath.Dir(path)
	if strings.HasSuffix(path, "_weft.go") {
		return dir
	}
	if !strings.HasSuffix(path, ".weft") {
		return ""
	}
	if owner, err := compiler.PackageDir(dir); err == nil {
		return owner
	}
	return dir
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
	over, err := writeOverlay(root, temp, "", readDisk, done)
	if err != nil {
		return nil, err
	}
	if over.file != "" {
		args = append(args, "-overlay", over.file)
	}
	cmd := goCommand(root, append(args, "./...")...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	if runErr == nil {
		return nil, nil
	}
	result := goOutput(out.String(), root, over, nil)
	if len(result) == 0 {
		return nil, fmt.Errorf("go vet: %w\n%s", runErr, strings.TrimSpace(out.String()))
	}
	return result, nil
}

// generatedPlace is what the Go compiler adds to a place in a .weft file.
var generatedPlace = regexp.MustCompile(`\[[^\[\]]*\.go:\d+:\d+\]`)

// goOutput reads the errors that the go command printed when it ran in dir. The
// compiler names .weft files from the directory of their package, which follows
// from the line "# import/path" above its errors and from packages.
func goOutput(out, dir string, over overlay, packages map[string]string) []compiler.Diagnostic {
	var result []compiler.Diagnostic
	from := ""
	follows := false // an indented line is then part of the last error
	for line := range strings.Lines(generatedPlace.ReplaceAllString(out, "")) {
		if follows && strings.HasPrefix(line, "\t") {
			result[len(result)-1].Message += "\n" + strings.TrimRight(line, "\r\n")
			continue
		}
		m := vetLine.FindStringSubmatch(strings.TrimSpace(line))
		if follows = m != nil; !follows {
			if header, ok := strings.CutPrefix(line, "# "); ok {
				name, _, _ := strings.Cut(strings.TrimSpace(header), " ")
				from = packages[name]
			}
			continue
		}
		d := compiler.Diagnostic{File: m[1], Code: goError, Severity: "error", Message: explain(compiler.SourceNames(m[4]))}
		d.Line, _ = strconv.Atoi(m[2])
		d.Column, _ = strconv.Atoi(m[3])
		if !filepath.IsAbs(d.File) {
			base := dir
			if from != "" && strings.HasSuffix(d.File, ".weft") {
				base = from
			}
			d.File = filepath.Join(base, d.File)
		}
		d.File = over.original(d.File)
		result = append(result, d)
	}
	return result
}

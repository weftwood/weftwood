// Package scaffold implements weft new.
package scaffold

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/weftwood/weftwood/internal/appbuild"
	"github.com/weftwood/weftwood/internal/uikit"
)

// The .tmpl suffix keeps the files out of this module's packages, and the
// missing dots keep them in the embedded file system.
//
//go:embed template all:saas
var templates embed.FS

const framework = "github.com/weftwood/weftwood"

var (
	validName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	validModule = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._~-]*(/[A-Za-z0-9_~-][A-Za-z0-9._~-]*)*$`)
)

// Run runs weft new. Version is the released version of this command, or ""
// if it was built from a checkout.
func Run(args []string, version string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft new", flag.ContinueOnError)
	flags.SetOutput(stderr)
	module := flags.String("module", "", "Go module path (default: the directory's name)")
	saas := flags.Bool("saas", false, "start with accounts, teams, billing, jobs and a database")
	local := flags.String("local", "", "use the Weftwood checkout in this directory instead of a release")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: weft new [-saas] [-module path] [-local dir] directory")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	if flags.NArg() != 1 {
		flags.Usage()
		return 2
	}
	dir := flags.Arg(0)
	if err := write(dir, *module, *local, version, *saas); err != nil {
		fmt.Fprintf(stderr, "weft new: %v\n", err)
		return 1
	}
	components := []string{"button", "card", "input", "label", "textarea"}
	if *saas {
		components = append(components, "badge", "auth")
	}
	if err := uikit.Run("add", dir, components, io.Discard); err != nil {
		fmt.Fprintf(stderr, "weft new: %v\n", err)
		return 1
	}
	// The generated packages have to exist before go mod tidy looks at imports.
	unfinished := func(steps string) int {
		fmt.Fprintf(stderr, "\nweft new: %s was created but is not ready. Fix the problem above, then run in it:\n  %s\n", dir, steps)
		return 1
	}
	if status := appbuild.Run([]string{dir}, stderr); status != 0 {
		return unfinished("weft build && go mod tidy")
	}
	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir, tidy.Stdout, tidy.Stderr = dir, stderr, stderr
	if err := tidy.Run(); err != nil {
		fmt.Fprintf(stderr, "go mod tidy: %v\n", err)
		return unfinished("go mod tidy")
	}

	fmt.Fprintf(stdout, "\nCreated %s. Start it with:\n\n", dir)
	if filepath.Clean(dir) != "." {
		fmt.Fprintf(stdout, "  cd %s\n", dir)
	}
	fmt.Fprint(stdout, "  go tool weft dev\n\nThen open http://127.0.0.1:3000. README.md covers the rest.\n")
	return 0
}

// write creates the app's files in dir, which must be empty or a new
// repository.
func write(dir, module, local, version string, saas bool) error {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	name := filepath.Base(absolute)
	if module == "" {
		module = name
	} else {
		name = module[strings.LastIndex(module, "/")+1:]
	}
	if !validName.MatchString(name) || !validModule.MatchString(module) {
		return fmt.Errorf("%q cannot be a Go module path; choose one with -module, such as example.com/shop", module)
	}
	if standardPackage(module) {
		return fmt.Errorf("%q is a package of the Go standard library; choose another module path with -module, such as example.com/%s", module, name)
	}
	requirement, err := require(local, version)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != ".git" && entry.Name() != "LICENSE" {
			return fmt.Errorf("%s is not empty: it contains %s", dir, entry.Name())
		}
	}

	replacer := strings.NewReplacer("MODULE_PATH", module, "APP_NAME", name)
	// The saas directory adds to the plain app and replaces some of its files.
	if err := copyTemplates("template", dir, requirement, replacer, func(path string) bool {
		return saas && strings.HasPrefix(path, "app/messages")
	}); err != nil || !saas {
		return err
	}
	return copyTemplates("saas", dir, requirement, replacer, func(string) bool { return false })
}

func copyTemplates(root, dir, requirement string, replacer *strings.Replacer, skip func(string) bool) error {
	return fs.WalkDir(templates, root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := templates.ReadFile(path)
		if err != nil {
			return err
		}
		content := replacer.Replace(string(data))
		target := strings.TrimSuffix(strings.TrimPrefix(path, root+"/"), ".tmpl")
		if skip(target) {
			return nil
		}
		switch target {
		case "gitignore", "dockerignore", "github/workflows/ci.yml":
			target = "." + target
		case "go.mod":
			content += requirement
		}
		target = filepath.Join(dir, filepath.FromSlash(target))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if name, ok := strings.CutSuffix(target, ".append.md"); ok {
			return extend(name+".md", content)
		}
		return os.WriteFile(target, []byte(content), 0o644)
	})
}

// extend adds what only the saas app has to a file about both.
func extend(path, content string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	text := strings.Replace(string(data), "app/messages/page.weft", "app/(app)/teams/[team]/page.weft", 1)
	return os.WriteFile(path, []byte(text+content), 0o644)
}

// standardPackage reports whether module would clash with a package such as
// log. The first part of other module paths usually contains a dot.
func standardPackage(module string) bool {
	if first, _, _ := strings.Cut(module, "/"); strings.Contains(first, ".") {
		return false
	}
	cmd := exec.Command("go", "list", "-find", "-f", "{{.Standard}}", module)
	cmd.Dir = os.TempDir()
	out, err := cmd.Output()
	return err == nil && strings.TrimSpace(string(out)) == "true"
}

// require returns the go.mod lines that select Weftwood. Without any, go mod
// tidy picks the latest release.
func require(local, version string) (string, error) {
	if local == "" {
		if version == "" {
			return "", nil
		}
		return fmt.Sprintf("\nrequire %s %s\n", framework, version), nil
	}
	path, err := filepath.Abs(local)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(path, "cmd", "weft")); err != nil {
		return "", fmt.Errorf("-local: %s is not a Weftwood checkout", local)
	}
	return fmt.Sprintf("\nrequire %s v0.0.0\n\nreplace %s => %q\n", framework, framework, path), nil
}

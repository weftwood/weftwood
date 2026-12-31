package scaffold

import (
	"bytes"
	"go/format"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/navtest"
	"github.com/weftwood/weftwood/internal/tsc"
)

func TestWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-shop")
	if err := write(dir, "", "", "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".gitignore", ".dockerignore", ".github/workflows/ci.yml", "Dockerfile", "README.md", "AGENTS.md", "CLAUDE.md",
		"app/layout.weft", "app/page.weft", "app/messages/page.weft", "public/icon.svg", "main.go", "main_test.go", "weft.json"} {
		if files[want] == "" {
			t.Errorf("%s is missing", want)
		}
	}
	for name, content := range files {
		if strings.Contains(content, "MODULE_PATH") || strings.Contains(content, "APP_NAME") || strings.HasSuffix(name, ".tmpl") {
			t.Errorf("%s still has a placeholder", name)
		}
		if strings.HasSuffix(name, ".go") {
			if out, err := format.Source([]byte(content)); err != nil || string(out) != content {
				t.Errorf("%s is not formatted: %v", name, err)
			}
		}
		if strings.HasSuffix(name, ".weft") {
			if out, diags := compiler.Format(name, []byte(content), nil); string(out) != content {
				t.Errorf("%s is not formatted: %v", name, diags)
			}
		}
	}
	if mod := files["go.mod"]; !strings.HasPrefix(mod, "module my-shop\n") || !strings.Contains(mod, "\nrequire github.com/weftwood/weftwood v1.2.3\n") {
		t.Errorf("go.mod:\n%s", mod)
	}
	if !strings.Contains(files["main.go"], `"my-shop/webassets"`) || !strings.Contains(files["app/page.weft"], "Welcome to my-shop") {
		t.Error("the module path or name was not filled in")
	}
}

func TestWriteRefuses(t *testing.T) {
	full := t.TempDir()
	keep := filepath.Join(full, "main.go")
	if err := os.WriteFile(keep, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	for name, args := range map[string][3]string{
		"a directory with files": {full, "example.com/shop", ""},
		"a space":                {filepath.Join(empty, "my shop"), "", ""},
		"a hidden directory":     {filepath.Join(empty, ".shop"), "", ""},
		"a flag as module":       {empty, "-x/../y", ""},
		"a quote":                {empty, `a"b`, ""},
		"an absolute module":     {empty, "/shop", ""},
		"a trailing slash":       {empty, "example.com/", ""},
		"a standard package":     {filepath.Join(empty, "log"), "", ""},
		"a standard path":        {empty, "net/http", ""},
		"no checkout":            {empty, "example.com/shop", empty},
	} {
		if err := write(args[0], args[1], args[2], ""); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if data, _ := os.ReadFile(keep); string(data) != "mine" {
		t.Error("an existing file was changed")
	}
	if entries, _ := os.ReadDir(empty); len(entries) != 0 {
		t.Errorf("a refused app left %v", entries)
	}

	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := write(repo, "example.com/shop", "", ""); err != nil {
		t.Errorf("a new repository: %v", err)
	}
}

// TestNew creates an app and does what its README and CI do. The directory is
// called app, like many containers', and so is the routes package inside it.
func TestNew(t *testing.T) {
	if testing.Short() {
		t.Skip("builds an app")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "app")
	var stdout, stderr bytes.Buffer
	if status := Run([]string{"-local", root, "-module", "example.com/acme/app", dir}, "", &stdout, &stderr); status != 0 {
		t.Fatalf("weft new = %d\n%s", status, stderr.String())
	}
	if !strings.Contains(stdout.String(), "go tool weft dev") {
		t.Errorf("no next step in %q", stdout.String())
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	run("go", "mod", "tidy", "-diff")
	run("go", "tool", "weft", "build", "-check")
	run("go", "vet", "./...")
	run("go", "test", "./...")
	// weft test runs an island as it is now, not as it was built before.
	page := filepath.Join(dir, "app", "page.weft")
	source, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, bytes.Replace(source, []byte("n => n + step"), []byte("n => n + 2 * step"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	failing := exec.Command("go", "tool", "weft", "test", "./...", "-run", "Home")
	failing.Dir, failing.Env = dir, append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := failing.CombinedOutput(); err == nil || !strings.Contains(string(out), `See("4")`) {
		t.Errorf("weft test after an edit that breaks the counter: %v\n%s", err, out)
	}
	if err := os.WriteFile(page, source, 0o644); err != nil {
		t.Fatal(err)
	}
	run("go", "tool", "weft", "test")
	run("go", "build", "-o", "bin/", ".") // adds .exe on Windows; os/exec finds the file without it
	if out := run("gofmt", "-l", "."); out != "" {
		t.Errorf("not formatted: %s", out)
	}
	for _, pkg := range strings.Fields(run("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".")) {
		if !strings.HasPrefix(pkg, "github.com/weftwood/weftwood/") && !strings.HasPrefix(pkg, "example.com/acme/app") {
			t.Errorf("the binary contains %s", pkg)
		}
	}
	t.Run("agent guide", func(t *testing.T) { checkAgentGuide(t, dir, run) })
	t.Run("chrome", func(t *testing.T) { inChrome(t, filepath.Join(dir, "bin", "app")) })
}

func inChrome(t *testing.T, binary string) {
	b := navtest.New(t, 3*time.Minute)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	base := "http://" + addr
	cmd := exec.Command(binary, "-addr", addr)
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	for range 100 {
		if res, err := http.Get(base + "/readyz"); err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}

	b.Load(base + "/")
	b.Mark()
	b.Run(chromedp.Click(`button[aria-label="Increase"]`, chromedp.ByQuery))
	b.WaitJS(`document.querySelector("output").textContent === "4"`)
	b.Do(chromedp.Click(`nav a[href="/messages"]`, chromedp.ByQuery))
	b.Do(chromedp.SetValue(`input[name="name"]`, "Ada", chromedp.ByQuery),
		chromedp.SetValue(`textarea[name="text"]`, "Hello", chromedp.ByQuery),
		chromedp.Click(`button[type="submit"]`, chromedp.ByQuery))
	var text string
	b.Eval(`document.querySelector("main li").innerText.replace(/\s+/g, " ")`, &text)
	if text != "Ada Hello" || !b.Marked() {
		t.Errorf("message = %q, without a page load: %v", text, b.Marked())
	}
	if p := b.Problems(); len(p) != 0 {
		t.Errorf("browser problems: %v", p)
	}
}

// The code in AGENTS.md has to compile, and weft check has to say so.
func checkAgentGuide(t *testing.T, dir string, run func(...string) string) {
	t.Helper()
	guide, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	samples := regexp.MustCompile("(?ms)^```weft (\\S+)\n(.*?)^```$").FindAllStringSubmatch(string(guide), -1)
	if len(samples) != 2 {
		t.Fatalf("found %d samples", len(samples))
	}
	for _, sample := range samples {
		path := filepath.Join(dir, filepath.FromSlash(sample[1]))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sample[2]), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Otherwise the first check says that it downloads this.
	if binary, err := tsc.Installed(); err == nil && binary == "" {
		if _, err := tsc.Install(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if out := run("go", "tool", "weft", "check"); out != "" {
		t.Errorf("weft check: %s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "components", "stepper_weft.go")); err == nil {
		t.Error("weft check wrote a file")
	}
	run("go", "tool", "weft", "build")
	run("go", "vet", "./...")
	for _, command := range []string{"docs", "docs routing forms", "docs file uploads"} {
		if !strings.Contains(string(guide), "go tool weft "+command) {
			t.Errorf("AGENTS.md does not mention weft %s", command)
		}
		run(append([]string{"go", "tool", "weft"}, strings.Fields(command)...)...)
	}
}

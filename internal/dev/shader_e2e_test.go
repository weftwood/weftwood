package dev

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/navtest"
)

// A shader edit reaches the page without a Go build, and a shader that does not
// compile is shown with its .weft line.
func TestE2EChromeDevShader(t *testing.T) {
	b := navtest.New(t, 60*time.Second)
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	for _, name := range []string{"assets", "render", "route", "serve", "internal/address", "internal/negotiate", "internal/timing", "examples/shader"} {
		if err := os.CopyFS(filepath.Join(work, name), os.DirFS(filepath.Join(root, name))); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(work, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(work, "weft")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "./cmd/weft")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build weft: %v\n%s", err, output)
	}
	app := filepath.Join(work, "examples/shader")
	address, log, _ := startDevCLI(t, binary, "127.0.0.1:0", app)

	file := filepath.Join(app, "app/page.weft")
	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const last = "color = vec4(rgb, 1.0);"
	before, _, ok := strings.Cut(string(source), last)
	if !ok {
		t.Fatalf("%s does not contain %q", file, last)
	}
	edit := func(line string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(strings.Replace(string(source), last, line, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const drawn = `document.querySelector("canvas")?.dataset.shader === "ready" && !document.querySelector("weft-dev-overlay")`

	b.Load("http://" + address + "/")
	b.WaitJS(drawn)
	builds := strings.Count(log.String(), "go build #")
	edit("color = vec4(missing, 1.0);")
	b.WaitJS(fmt.Sprintf(`document.querySelector("weft-dev-overlay")?.shadowRoot.textContent.includes("page.weft:%d: 'missing'")`, strings.Count(before, "\n")+1))
	edit("color = vec4(0.0, 1.0, 0.0, 1.0);")
	b.WaitJS(drawn)
	if got := strings.Count(log.String(), "go build #"); got != builds {
		t.Fatalf("shader edits ran go build %d times", got-builds)
	}
}

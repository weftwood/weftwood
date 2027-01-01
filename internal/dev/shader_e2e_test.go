package dev

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/weftwood/weftwood/internal/navtest"
)

// A shader edit reaches the page without a Go build, and a shader that does not
// compile is shown with its .weft line.
func TestE2EChromeDevShader(t *testing.T) {
	b := navtest.New(t, 3*time.Minute)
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
	binary := buildCLI(t, root, work)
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

	// This has timed out on a Windows machine without a sign of the cause. Not a Cleanup:
	// Chrome is gone by then.
	defer func() {
		if t.Failed() {
			var state string
			b.Eval(`(() => {
				const canvas = document.querySelector("canvas"), gl = canvas?.getContext("webgl2");
				return JSON.stringify({
					shader: canvas?.dataset.shader, context: !!gl, lost: gl?.isContextLost(), hidden: document.hidden,
					overlay: document.querySelector("weft-dev-overlay")?.shadowRoot.textContent,
					newContext: !!document.createElement("canvas").getContext("webgl2"),
				});
			})()`, &state)
			t.Logf("the page: %s, problems: %q", state, b.Problems())
		}
	}()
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

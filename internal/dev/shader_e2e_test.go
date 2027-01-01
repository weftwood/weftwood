package dev

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

	// Not a Cleanup: Chrome is gone by then.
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

// On a slow machine, an island can fail before the page hears the first "ok" from the
// server, which must not hide the error.
func TestE2EChromeDevIslandErrorStays(t *testing.T) {
	b := navtest.New(t, time.Minute)
	next := make(chan string)
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<!doctype html><title>x</title><canvas></canvas><script type="module" src="/__weft/dev.js"></script>`)
	})
	mux.HandleFunc("/__weft/dev.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = io.WriteString(w, browserModule)
	})
	mux.HandleFunc("/__weft/events", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_ = http.NewResponseController(w).Flush()
		for {
			select {
			case <-r.Context().Done():
				return
			case kind := <-next:
				fmt.Fprintf(w, "event: %s\ndata: {\"diagnostics\":[],\"log\":\"from the build\"}\n\n", kind)
				_ = http.NewResponseController(w).Flush()
			}
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	b.Load(server.URL + "/")
	shows := func(kind, want string) {
		t.Helper()
		next <- kind
		b.WaitJS(fmt.Sprintf(`(document.querySelector("weft-dev-overlay")?.shadowRoot.querySelectorAll("pre")[1].textContent ?? "") === %q`, want))
		time.Sleep(50 * time.Millisecond) // and it stays
		b.WaitJS(fmt.Sprintf(`(document.querySelector("weft-dev-overlay")?.shadowRoot.querySelectorAll("pre")[1].textContent ?? "") === %q`, want))
	}
	shows("error", "from the build")
	shows("ok", "")
	b.Eval(`document.querySelector("canvas").dispatchEvent(new CustomEvent("weftwood:island-error", { bubbles: true, detail: new Error("from the island") })), true`, nil)
	shows("ok", "from the island")
	shows("error", "from the build")
	shows("ok", "from the island")
	b.Eval(`document.querySelector("canvas").remove(), true`, nil) // as after a link to another page
	shows("ok", "")
}

package dev

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Two pages of a running app get a helper with the same name, and lose it again.
func TestE2EDevPrivateNames(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the CLI")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	write := func(name, src string) {
		t.Helper()
		file := filepath.Join(work, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	page := func(text, helper string) string {
		return "package app\n" + helper + "\ncomponent Page() { <h1>" + text + " {levelLabel()}</h1> }\n"
	}
	const first, second = "func levelLabel() string { return \"first\" }", "func levelLabel() string { return \"second\" }"
	write("go.mod", "module example.com/app\n\ngo 1.26.0\n\nrequire github.com/weftwood/weftwood v0.0.0\n\nreplace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n")
	write("weft.json", `{"output":"webassets","routes":"app"}`)
	write("main.go", `package main

import (
	"flag"
	"log"

	"example.com/app/app"
	"example.com/app/webassets"
	"github.com/weftwood/weftwood/route"
	"github.com/weftwood/weftwood/serve"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()
	handler := webassets.Build.Mount(app.Routes(route.Options{Assets: webassets.Build}))
	if err := serve.Run(handler, serve.Options{Addr: *addr}); err != nil {
		log.Fatal(err)
	}
}
`)
	write("app/page.weft", page("A", first))
	write("app/b/page.weft", page("B", ""))
	binary := buildCLI(t, root, work)
	address, log, _ := startDevCLI(t, binary, "127.0.0.1:0", work)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	waitFor := func(path, marker string) string {
		t.Helper()
		tick := time.NewTicker(40 * time.Millisecond)
		defer tick.Stop()
		for {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			if res, err := http.DefaultClient.Do(req); err == nil {
				body, err := io.ReadAll(res.Body)
				res.Body.Close()
				if err == nil && strings.Contains(string(body), marker) {
					return string(body)
				}
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("%s did not show %q: %v\n%s", path, marker, ctx.Err(), log.String())
			}
		}
	}
	generated := func(name, want string) {
		t.Helper()
		files, _ := filepath.Glob(filepath.Join(work, "app", "route_*_weft.go"))
		for _, file := range files {
			if src, err := os.ReadFile(file); err == nil && strings.Contains(string(src), name) {
				if !strings.Contains(string(src), want) {
					t.Errorf("no %q in\n%s", want, src)
				}
				return
			}
		}
		t.Errorf("no file with %q", name)
	}

	waitFor("/", "A first")
	waitFor("/b", "B first")
	generated("//line page.weft", "func levelLabel()")

	write("app/b/page.weft", page("B", second))
	waitFor("/b", "B second")
	waitFor("/", "A first")
	generated("//line page.weft", "_levelLabel()")

	// Only the text changes, which needs no build, and then a type error.
	write("app/page.weft", page("A2", first))
	waitFor("/", "A2 first")
	write("app/page.weft", page("A3", strings.Replace(first, `"first"`, "1 + levelLabel()", 1)))
	tick := time.NewTicker(40 * time.Millisecond)
	defer tick.Stop()
	for !strings.Contains(log.String(), "page.weft:2:61: invalid operation: 1 + levelLabel() (mismatched types") {
		select {
		case <-tick.C:
		case <-ctx.Done():
			t.Fatalf("the error of Go is not there:\n%s", log.String())
		}
	}
	write("app/page.weft", page("A4", first))
	waitFor("/", "A4 first")

	write("app/b/page.weft", page("B", ""))
	waitFor("/b", "B first")
	generated("//line page.weft", "func levelLabel()")
}

func TestBuildFailureNames(t *testing.T) {
	f := buildFailure("GO", errors.New("exit status 1"), "page.weft:2:3: undefined: weftRouteed57407ef0415afb_note")
	if len(f.Diagnostics) != 1 || f.Diagnostics[0].Message != "undefined: note" || strings.Contains(f.Log, "weftRoute") {
		t.Errorf("%+v", f)
	}
}

package compiler

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func tempModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "go.mod"), []byte("module fixture\n\ngo 1.26.0\n"+
		"require github.com/weftwood/weftwood v0.0.0\n"+
		"replace github.com/weftwood/weftwood => "+strconv.Quote(root)+"\n"))
	return dir
}

func goCommand(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	// Only for commands that hang. A first -race build takes 30 s on a busy machine.
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func compileIn(t *testing.T, dir, name, src string) {
	t.Helper()
	weft := filepath.Join(dir, name+".weft")
	write(t, weft, []byte(src))
	out, diags := Compile(weft, []byte(src))
	if len(diags) != 0 {
		t.Fatalf("Compile: %v", diags)
	}
	write(t, filepath.Join(dir, name+"_weft.go"), out)
}

func TestExecution(t *testing.T) {
	dir := tempModule(t)
	for _, name := range []string{"page", "layout"} {
		src := read(t, filepath.Join("testdata", "execution", name+".weft"))
		compileIn(t, dir, name, string(src))
	}
	write(t, filepath.Join(dir, "page_test.go"), read(t, "testdata/execution/page_test.go"))
	out, err := goCommand(t, dir, "test", "-count=1", ".")
	if err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}
}

func TestComponentsOfAnotherPackage(t *testing.T) {
	dir := tempModule(t)
	if err := os.Mkdir(filepath.Join(dir, "components"), 0o755); err != nil {
		t.Fatal(err)
	}
	compileIn(t, dir, "components/card", `package components

component Card(Title string, Open bool, Level int) {
	<section data-level={Level} hidden={Open}><h2>{Title}</h2>{children}</section>
}
`)
	compileIn(t, dir, "page", `package fixture

import ui "fixture/components"

type LiveProps struct{ Name string }

component Page(ui_name string) {
	<ui.Card Title="Out" Level={1}>
		<ui.Card Title={ui_name} Open Level={2} />
		<p>{ui_name}</p>
	</ui.Card>
	<Live Name={ui_name} />
}

island component Live(props LiveProps) {
	state n = 1
	<div><output>{n}</output><server:ui.Card Title={props.Name} /></div>
}
`)
	write(t, filepath.Join(dir, "page_test.go"), []byte(`package fixture
import ("strings"; "testing")
func TestPage(t *testing.T) {
	var out strings.Builder
	if err := Page(&out, PageProps{"a<b"}, nil); err != nil { t.Fatal(err) }
	const want = `+"`"+`<section data-level="1"><h2>Out</h2><section data-level="2" hidden><h2>a&lt;b</h2></section><p>a&lt;b</p></section>`+"`"+`
	if got := out.String(); !strings.HasPrefix(got, want) || strings.Count(got, "<h2>a&lt;b</h2>") != 2 { t.Fatalf("got %s", got) }
}
`))
	if out, err := goCommand(t, dir, "test", "-count=1", "."); err != nil {
		t.Fatalf("go test: %v\n%s", err, out)
	}

	compileIn(t, dir, "missing", "package fixture\n\nimport ui \"fixture/components\"\n\ncomponent Broken() {\n  <ui.Crad />\n}\n")
	if out, err := goCommand(t, dir, "build", "."); err == nil || !strings.Contains(out, "missing.weft:6:") || !strings.Contains(out, "undefined: ui.Crad") {
		t.Fatalf("go build: %v\n%s", err, out)
	}
}

func TestGoSourceMapping(t *testing.T) {
	t.Run("build", func(t *testing.T) {
		dir := tempModule(t)
		compileIn(t, dir, "build", "package fixture\ncomponent Broken() {\n  <span>{missingName}</span>\n}\n")
		out, err := goCommand(t, dir, "build", ".")
		if err == nil || !strings.Contains(out, "build.weft:3:10: undefined: missingName") {
			t.Fatalf("go build: %v\n%s", err, out)
		}
	})
	t.Run("vet", func(t *testing.T) {
		dir := tempModule(t)
		compileIn(t, dir, "vet", "package fixture\nimport \"fmt\"\ncomponent Broken() {\n  <span>{fmt.Sprintf(\"%d\", \"text\")}</span>\n}\n")
		out, err := goCommand(t, dir, "vet", ".")
		if err == nil || !strings.Contains(out, "vet.weft:4:23: fmt.Sprintf format %d") {
			t.Fatalf("go vet: %v\n%s", err, out)
		}
	})
	t.Run("panic", func(t *testing.T) {
		dir := tempModule(t)
		compileIn(t, dir, "panic", "package fixture\ncomponent Broken(items []string) {\n  <span>{items[1]}</span>\n}\n")
		write(t, filepath.Join(dir, "panic_test.go"), []byte(`package fixture
import ("io"; "testing")
func TestPanic(t *testing.T) { _ = Broken(io.Discard, BrokenProps{}, nil) }
`))
		out, err := goCommand(t, dir, "test", ".")
		if err == nil || !strings.Contains(out, "index out of range") || !strings.Contains(out, "panic.weft:3") {
			t.Fatalf("go test: %v\n%s", err, out)
		}
	})
	t.Run("unsupported_type", func(t *testing.T) {
		dir := tempModule(t)
		compileIn(t, dir, "types", "package fixture\ncomponent Broken(ok bool) {\n  <span>{ok}</span>\n}\n")
		out, err := goCommand(t, dir, "build", ".")
		if err == nil || !strings.Contains(out, "types.weft:3:10:") || !strings.Contains(out, "bool does not satisfy") {
			t.Fatalf("go build: %v\n%s", err, out)
		}
	})
}

func TestGen(t *testing.T) {
	dir := t.TempDir()
	src := []byte("package p\ncomponent Page() { <p>Hello</p> }\n")
	path := filepath.Join(dir, "page.weft")
	target := filepath.Join(dir, "page_weft.go")
	write(t, path, src)
	for _, skip := range []string{"vendor", "node_modules", ".hidden"} {
		sub := filepath.Join(dir, skip)
		if err := os.Mkdir(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(sub, "invalid.weft"), []byte("garbage"))
	}
	var stderr bytes.Buffer
	run := func(want int, args ...string) {
		t.Helper()
		stderr.Reset()
		if got := RunGen(append(args, dir), &stderr); got != want {
			t.Fatalf("RunGen %v = %d, want %d: %s", args, got, want, &stderr)
		}
	}
	run(1, "-check")
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("check wrote %s: %v", target, err)
	}
	run(0)
	run(0, "-check")
	write(t, target, []byte("stale"))
	run(1, "-check")
	if got := string(read(t, target)); got != "stale" {
		t.Fatalf("check modified stale file: %q", got)
	}
	run(0)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	run(1, "-check")
	if !strings.Contains(stderr.String(), "source") {
		t.Fatalf("missing stale-source report: %s", &stderr)
	}
	write(t, path, []byte("package p\ncomponent Page() { <p> }"))
	run(1, "-json")
	var d Diagnostic
	if err := json.NewDecoder(&stderr).Decode(&d); err != nil || d.Code != tagError ||
		d.Line != 2 || d.Severity != "error" {
		t.Fatalf("bad JSON diagnostic: %+v, %v", d, err)
	}
}

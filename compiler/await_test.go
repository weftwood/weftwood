package compiler

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/route"
)

func TestAwaitSyntaxAndCodegen(t *testing.T) {
	src := `package views

import "github.com/weftwood/weftwood/route"

type Stat struct{ Label string }

component StatsTable(Rows []Stat) {
	<table>
		<tbody>
			for _, row := range Rows {
				<tr><td>{row.Label}</td></tr>
			}
		</tbody>
	</table>
}

component Page(stats route.Later[[]Stat], ready route.Later[string], show bool) {
	<h1>Dashboard</h1>
	<p>
		await the results quietly
	</p>
	<p>
		awaiting := 1
	</p>
	<p>Please await x := y</p>
	await s := stats {
		<StatsTable Rows={s} />
	} pending {
		<p>Loading…</p>
	} failed {
		<p>Could not load the stats.</p>
	}
	pending items are listed below
	await _ := ready {
		<p>Done</p>
	}
	failed items are listed below
	if show {
		await msg := ready {
			<p>{msg}</p>
		} pending {
			<p>Waiting</p>
		}
		await msg2 := ready {
			<p>{msg2}</p>
		} failed {
			<p>Nope</p>
		}
	}
	<table>
		<tbody>
			await rows := stats {
				for _, r := range rows {
					<tr><td>{r.Label}</td></tr>
				}
			} pending {
				<tr><td>Loading rows</td></tr>
			}
		</tbody>
	</table>
}
`
	out, diags := Compile("page.weft", []byte(src))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	code := string(out)
	for _, want := range []string{
		"await the results quietly",
		"awaiting := 1",
		"Please await x := y",
		"pending items are listed below",
		"failed items are listed below",
		"Late.Await",
		"Late.AwaitValue",
		"_ = ",
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated Go missing %q:\n%s", want, code)
		}
	}
}

func TestAwaitDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		code string
		msg  string
		line int
		col  int
	}{
		{
			name: "island_await",
			src: `package views
type Props struct{ Label string }
island component Bad(props Props) {
	<div>
		await x := props.Label {
			<p>{x}</p>
		}
	</div>
}
`,
			code: "WEFT0027",
			msg:  "not supported in island",
			line: 5,
			col:  3,
		},
		{
			name: "island_keyed_row_await",
			src: `package views
type Row struct{ ID string }
type Props struct{ Rows []Row }
island component Bad(props Props) {
	<ul>
		for _, row := range props.Rows key={row.ID} {
			<li>
				await x := row.ID {
					<span>{x}</span>
				}
			</li>
		}
	</ul>
}
`,
			code: "WEFT0027",
			msg:  "not supported in island",
			line: 8,
			col:  5,
		},
		{
			name: "pending_after_failed",
			src: `package views
component Bad(x int) {
	await v := x {
		<p>{v}</p>
	} failed {
		<p>err</p>
	} pending {
		<p>wait</p>
	}
}
`,
			code: "WEFT0001",
			msg:  "pending must appear before failed",
			line: 7,
			col:  4,
		},
		{
			name: "svg_await",
			src: `package views
component Bad(x int) {
	<svg viewBox="0 0 10 10">
		await v := x {
			<rect width="1" height="1" />
		}
	</svg>
}
`,
			code: "WEFT0016",
			msg:  "SVG children must be static",
			line: 4,
			col:  3,
		},
		{
			name: "nesting_error_inside_await",
			src: `package views
component Bad(x int) {
	<p>
		await v := x {
			<div>{v}</div>
		}
	</p>
}
`,
			code: "WEFT0005",
			msg:  "<div> cannot occur inside <p>",
			line: 5,
			col:  5,
		},
		{
			name: "missing_expr",
			src: `package views
component Bad() {
	await v := {
		<p>{v}</p>
	}
}
`,
			code: "WEFT0002",
			msg:  "expected expression",
			line: 3,
			col:  13,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diags := Compile("bad.weft", []byte(tc.src))
			if len(diags) == 0 {
				t.Fatalf("expected diagnostic %s, got none", tc.code)
			}
			d := diags[0]
			if d.Code != tc.code || !strings.Contains(d.Message, tc.msg) || d.Line != tc.line || d.Column != tc.col {
				t.Fatalf("got %+v, want code=%s msg~=%q at %d:%d", d, tc.code, tc.msg, tc.line, tc.col)
			}
		})
	}
}

func TestAwaitGoTypeErrorPosition(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping go build check in -short mode")
	}
	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	goMod := "module example.com/awaittest\n\ngo 1.26.0\n\nrequire github.com/weftwood/weftwood v0.0.0\nreplace github.com/weftwood/weftwood => " + repoRoot + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(goMod), 0o644); err != nil {
		t.Fatal(err)
	}

	// Wrong EXPR type (int instead of route.Later[T]) must point to line 4 of bad.weft.
	badSrc := `package bad

component Page(count int) {
	await stats := count {
		<p>{stats}</p>
	}
}
`
	out, diags := Compile("bad.weft", []byte(badSrc))
	if len(diags) != 0 {
		t.Fatalf("unexpected compiler diagnostics: %v", diags)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.weft"), []byte(badSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad_weft.go"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "build", ".")
	cmd.Dir = dir
	combined, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected go build to fail for non-Later await expression")
	}
	if !strings.Contains(string(combined), "bad.weft:4:") {
		t.Fatalf("expected Go error pointing at bad.weft:4:, got:\n%s", combined)
	}

	// Valid await with wrong prop type on NAME must point to the prop usage line.
	badPropSrc := `package bad

import "github.com/weftwood/weftwood/route"

component Show(Name string) {
	<p>{Name}</p>
}

component Page(num route.Later[int]) {
	await n := num {
		<Show Name={n} />
	}
}
`
	out, diags = Compile("bad.weft", []byte(badPropSrc))
	if len(diags) != 0 {
		t.Fatalf("unexpected compiler diagnostics: %v", diags)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.weft"), []byte(badPropSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad_weft.go"), out, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("go", "build", ".")
	cmd.Dir = dir
	combined, err = cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected go build to fail for wrong prop type")
	}
	if !strings.Contains(string(combined), "bad.weft:11:") {
		t.Fatalf("expected Go error pointing at bad.weft:11:, got:\n%s", combined)
	}
}

func TestAwaitRouteDiscoveryAndLateEntry(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/streamapp\n\ngo 1.26.0\n")
	write("weft.json", `{"output":"webassets","routes":"app"}`)
	write("widgets/badge.weft", `package widgets

type BadgeProps struct{ Label string }

island component Badge(props BadgeProps) {
	state n = 0
	<button type="button" on:click={() => n.update(x => x + 1)}>{props.Label} {n}</button>
}
`)
	write("app/page.weft", `package app

import (
	"context"
	"net/http"

	"example.com/streamapp/widgets"
	"github.com/weftwood/weftwood/route"
)

type Data struct {
	Label route.Later[string]
}

func load(r *http.Request, _ Params) (Data, error) {
	return Data{
		Label: route.Go(r, func(context.Context) (string, error) { return "ready", nil }),
	}, nil
}

component Page(data Data) {
	<h1>Stream</h1>
	await label := data.Label {
		<widgets.Badge Label={label} />
	} pending {
		<p>Loading…</p>
	}
}
`)
	var stderr bytes.Buffer
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatalf("weft gen failed (%d):\n%s", code, stderr.String())
	}

	// Page's client entry must import widgets.Badge even though Badge is ONLY inside await.
	pageClient, err := os.ReadFile(filepath.Join(dir, "app/page_weft.client.ts"))
	if err != nil {
		t.Fatalf("missing page client entry: %v", err)
	}
	if !strings.Contains(string(pageClient), "../widgets/badge_weft.client.ts") {
		t.Fatalf("page client entry missed island inside await:\n%s", pageClient)
	}

	// routes_late_weft.client.ts must be generated and exposed via RouteEntries.
	lateClient, err := os.ReadFile(filepath.Join(dir, "app", routeLateJSFile))
	if err != nil {
		t.Fatalf("missing %s: %v", routeLateJSFile, err)
	}
	if !strings.Contains(string(lateClient), "@weftwood/runtime/late") {
		t.Fatalf("unexpected late entry:\n%s", lateClient)
	}
	entries, err := RouteEntries(filepath.Join(dir, "app"))
	if err != nil {
		t.Fatal(err)
	}
	if entries[route.LateEntry] == "" {
		t.Fatalf("RouteEntries missing %s: %v", route.LateEntry, entries)
	}

	// -check passes on clean output.
	stderr.Reset()
	if code := RunGen([]string{"-check", dir}, &stderr); code != 0 {
		t.Fatalf("weft gen -check failed:\n%s", stderr.String())
	}

	// Removing await prunes routes_late_weft.client.ts.
	write("app/page.weft", `package app

component Page() {
	<h1>Fast</h1>
}
`)
	stderr.Reset()
	if code := RunGen([]string{dir}, &stderr); code != 0 {
		t.Fatalf("weft gen after removing await failed:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "app", routeLateJSFile)); !os.IsNotExist(err) {
		t.Fatalf("expected %s to be pruned, stat err = %v", routeLateJSFile, err)
	}
}

func TestAwaitSkeletonHash(t *testing.T) {
	a := `package p
import "github.com/weftwood/weftwood/route"
component C(x route.Later[string]) {
	await v := x {
		<p>Hello {v}</p>
	} pending {
		<p>Loading…</p>
	} failed {
		<p>Oops</p>
	}
}
`
	// Only static text changed: skeleton hash must stay equal.
	b := `package p
import "github.com/weftwood/weftwood/route"
component C(x route.Later[string]) {
	await v := x {
		<p>Hi {v}</p>
	} pending {
		<p>Please wait</p>
	} failed {
		<p>Error!</p>
	}
}
`
	// Structural change (removed failed block): skeleton hash must differ.
	c := `package p
import "github.com/weftwood/weftwood/route"
component C(x route.Later[string]) {
	await v := x {
		<p>Hello {v}</p>
	} pending {
		<p>Loading…</p>
	}
}
`
	oa, da := CompileAssets("c.weft", []byte(a))
	ob, db := CompileAssets("c.weft", []byte(b))
	oc, dc := CompileAssets("c.weft", []byte(c))
	if len(da) != 0 || len(db) != 0 || len(dc) != 0 {
		t.Fatalf("unexpected diags: %v %v %v", da, db, dc)
	}
	if oa.SkeletonHash != ob.SkeletonHash {
		t.Fatal("text-only change inside await altered SkeletonHash")
	}
	if oa.SkeletonHash == oc.SkeletonHash {
		t.Fatal("structural change inside await kept SkeletonHash identical")
	}
}

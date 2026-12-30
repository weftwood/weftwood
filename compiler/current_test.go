package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCurrentCodegen(t *testing.T) {
	src := `package views

component Nav(href string) {
	<nav>
		<a class="link" href="/docs" weft:current>Docs</a>
		<a href="/guides" weft:current="section">Guides</a>
		<a href={href} weft:current>Dynamic</a>
		<a href="/plain">Plain</a>
	</nav>
}
`
	out, diags := CompileAssets("nav.weft", []byte(src))
	if len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	if !out.hasCurrent {
		t.Fatal("expected hasCurrent to be true")
	}
	code := string(out.Go)
	for _, want := range []string{
		`<a class=\"link\" data-weft-current=\"\" href=\"/docs\">Docs</a>`,
		`<a data-weft-current=\"section\" href=\"/guides\">Guides</a>`,
		`<a data-weft-current=\"\" href=\"`,
		`<a href=\"/plain\">Plain</a>`,
	} {
		if !strings.Contains(code, want) {
			t.Errorf("generated Go missing %q:\n%s", want, code)
		}
	}

	plain, diags := CompileAssets("plain.weft", []byte("package views\ncomponent P() {\n\t<a href=\"/\">Home</a>\n}\n"))
	if len(diags) != 0 || plain.hasCurrent {
		t.Errorf("plain component: hasCurrent=%v diags=%v", plain.hasCurrent, diags)
	}

	formatted, err := Format("nav.weft", []byte(src), nil)
	if err != nil || string(formatted) != src {
		t.Errorf("Format failed (%v):\n%s", err, formatted)
	}
}

func TestCurrentDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, src, code, message string
	}{
		{
			"non-anchor element",
			"package p\ncomponent C() { <div weft:current>x</div> }\n",
			componentError, "only supported on <a>",
		},
		{
			"component call",
			"package p\ncomponent Link() { <a href=\"/\">x</a> }\ncomponent C() { <Link weft:current /> }\n",
			componentError, "belongs on an <a> element",
		},
		{
			"missing href",
			"package p\ncomponent C() { <a weft:current>x</a> }\n",
			componentError, "requires an href",
		},
		{
			"missing href section",
			"package p\ncomponent C() { <a weft:current=\"section\">x</a> }\n",
			componentError, "requires an href",
		},
		{
			"with static aria-current",
			"package p\ncomponent C() { <a href=\"/\" aria-current=\"page\" weft:current>x</a> }\n",
			componentError, "remove aria-current",
		},
		{
			"with dynamic aria-current",
			"package p\ncomponent C(cur string) { <a href=\"/\" aria-current={cur} weft:current>x</a> }\n",
			componentError, "remove aria-current",
		},
		{
			"in island",
			"package p\ntype P struct{}\nisland component I(p P) { <a href=\"/\" weft:current>x</a> }\n",
			islandError, "not supported in island",
		},
		{
			"inlined component in island",
			"package p\ntype P struct{}\ncomponent Nav() { <a href=\"/\" weft:current>x</a> }\nisland component I(p P) { <div><Nav /></div> }\n",
			islandError, "not supported in island",
		},
		{
			"value page",
			"package p\ncomponent C() { <a href=\"/\" weft:current=\"page\">x</a> }\n",
			componentError, `use weft:current or weft:current="section"`,
		},
		{
			"value empty",
			"package p\ncomponent C() { <a href=\"/\" weft:current=\"\">x</a> }\n",
			componentError, `use weft:current or weft:current="section"`,
		},
		{
			"value other",
			"package p\ncomponent C() { <a href=\"/\" weft:current=\"true\">x</a> }\n",
			componentError, `use weft:current or weft:current="section"`,
		},
		{
			"dynamic value",
			"package p\ncomponent C(m string) { <a href=\"/\" weft:current={m}>x</a> }\n",
			componentError, `use weft:current or weft:current="section"`,
		},
		{
			"svg anchor",
			"package p\ncomponent C() { <svg><a href=\"#x\" weft:current/></svg> }\n",
			svgError, "unsupported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, diags := CompileAssets("file.weft", []byte(tc.src))
			if out.Go != nil {
				t.Fatalf("expected compile error, got Go output")
			}
			if len(diags) == 0 || diags[0].Code != tc.code || diags[0].Severity != "error" || !strings.Contains(diags[0].Message, tc.message) {
				t.Fatalf("got %v, want code=%s message containing %q", diags, tc.code, tc.message)
			}
		})
	}
}

func TestCurrentRouteStage(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"go.mod": "module example.com/cur\n\ngo 1.26\n",
		"app/layout.weft": "package app\n\nimport (\n\t\"github.com/weftwood/weftwood/render\"\n\t\"example.com/cur/parts\"\n)\n\n" +
			"component Layout(head render.Children) {\n\t<html lang=\"en\"><head>{head}</head><body><parts.Nav />{children}</body></html>\n}\n",
		"app/page.weft":       "package app\n\ncomponent Page() {\n\t<p>Home</p>\n}\n",
		"app/other/page.weft": "package app\n\ncomponent Page() {\n\t<a href=\"/other\" weft:current>Other</a>\n}\n",
		"parts/nav.weft":      "package parts\n\ncomponent Nav() {\n\t<nav><a href=\"/\" weft:current>Home</a></nav>\n}\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, path, []byte(src))
	}
	var stderr bytes.Buffer
	if status := RunGen([]string{dir}, &stderr); status != 0 {
		t.Fatalf("RunGen status %d: %s", status, stderr.String())
	}
	table, err := os.ReadFile(filepath.Join(dir, "app", routeGoFile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(table)
	// Layout uses parts.Nav (Current: true), /other page uses weft:current directly
	// (Current: true), and root / page does not.
	if !strings.Contains(text, "Current: true") {
		t.Fatalf("expected Current: true in route table:\n%s", text)
	}
	// / page stage should NOT have Current: true, while /other page stage should.
	if count := strings.Count(text, "Current: true"); count != 4 {
		// Root layout appears in 3 endpoints (/, /other, unmatched) + /other page = 4.
		t.Errorf("got %d Current: true entries, want 4:\n%s", count, text)
	}
}

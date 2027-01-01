package lsp

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
)

func TestSrcset(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles the imports of a module")
	}
	p := newProject(t, `
-- weft.json --
{}
-- ui/photo.weft --
package ui

import "github.com/weftwood/weftwood/render"

component Photo(URL string, Sources []render.ImageSource) {
	<p>ü <img src={URL} srcset={Sources} alt=""></p>
}
`)
	path := filepath.Join(p.root, "ui/photo.weft")
	src := p.files[path]
	p.open(path, src)
	p.wait(path, none)
	waitForGo(p.client, path, src, "srcset={Sour|ces}")
	if got := p.hover(path, src, "srcset={Sour|ces}"); !strings.Contains(got, "Sources []render.ImageSource") {
		t.Errorf("hover: %q", got)
	}

	for _, tc := range []struct{ expr, at, want string }{
		{"URL", "URL", "cannot use URL (variable of type string) in srcset={...}, which takes []render.ImageSource"},
		{`"/a.jpg 2x"`, `"`, `cannot use "/a.jpg 2x" (untyped string constant) in srcset={...}, which takes []render.ImageSource`},
		{"Sources[0]", "Sources", "cannot use Sources[0] (variable of struct type render.ImageSource) in srcset={...}, which takes []render.ImageSource"},
	} {
		wrong := strings.Replace(src, "srcset={Sources}", "srcset={"+tc.expr+"}", 1)
		p.change(path, wrong)
		p.wait(path, func(list []diagnostic) bool {
			return len(list) == 1 && list[0].Message == tc.want &&
				newText(wrong).offset(list[0].Range.Start) == strings.Index(wrong, "srcset={")+len("srcset={")
		})
	}

	// weft check says the same.
	p.write("ui/photo.weft", strings.Replace(src, "srcset={Sources}", "srcset={URL}", 1))
	var out, errs bytes.Buffer
	if status := Check([]string{"-json", p.root}, &out, &errs); status == 0 {
		t.Error("weft check found no error")
	}
	var d compiler.Diagnostic
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatalf("%v: %s%s", err, &out, &errs)
	}
	if d.Line != 6 || d.Column != 31 || !strings.Contains(d.Message, "which takes []render.ImageSource") {
		t.Errorf("weft check: %v", d)
	}
}

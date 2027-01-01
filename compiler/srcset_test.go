package compiler

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler/testdata/srcset"
	"github.com/weftwood/weftwood/render"
)

func TestSrcsetInComponents(t *testing.T) {
	small := []render.ImageSource{{URL: "/w=4,q=7/a.jpg", Width: 400}, {URL: "/b.jpg", Width: 800}}
	var b bytes.Buffer
	if err := srcset.Photos(&b, srcset.PhotosProps{}, nil); err != nil || b.Len() != 0 {
		t.Fatalf("%v: %s", err, &b)
	}
	photos := []srcset.Photo{{URL: "/a.jpg", Alt: "A", Sources: small, Avif: []render.ImageSource{{URL: "/a.avif", Density: 2}}}, {URL: "/c.jpg"}}
	if err := srcset.Photos(&b, srcset.PhotosProps{Items: photos}, nil); err != nil {
		t.Fatal(err)
	}
	const rest = ` sizes="(min-width: 60rem) 50vw, 100vw" width="1600" height="900" alt="`
	want := `<picture><source type="image/svg+xml" srcset="/a.avif 2x" sizes="50vw"><img src="/a.jpg" srcset="/w=4,q=7/a.jpg 400w, /b.jpg 800w"` + rest + `A"></picture>` +
		`<picture><source type="image/svg+xml" sizes="50vw"><img src="/c.jpg"` + rest + `"></picture>`
	if b.String() != want {
		t.Errorf("got  %s\nwant %s", &b, want)
	}

	// The way to have such a picture in an island.
	b.Reset()
	if err := srcset.Frame(&b, srcset.FrameProps{Title: "a", Sources: small}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), ` srcset="/w=4,q=7/a.jpg 400w, /b.jpg 800w"`) {
		t.Errorf("island: %s", &b)
	}

	// A fixed value stays as it is.
	b.Reset()
	if err := srcset.Fixed(&b, srcset.FixedProps{}, nil); err != nil {
		t.Fatal(err)
	}
	if want := `<img src="/a.jpg" srcset="/a.jpg 480w, /b.jpg 800w" sizes="100vw" alt="">`; b.String() != want {
		t.Errorf("got %s, want %s", &b, want)
	}
}

func TestSrcsetErrors(t *testing.T) {
	const call = "call it as <server:Name .../>"
	dir := tempModule(t)
	routeFile(t, dir, "parts.weft", `package p

import "github.com/weftwood/weftwood/render"

component Pic(Sources []render.ImageSource) { <img srcset={Sources} alt=""> }
component Text(S string) { <picture><source srcset={S}></picture> }
`)
	for _, tc := range []struct{ name, src, at, want string }{
		{"other element", "component P(s S) {\n<div srcset={s}></div>\n}", "4:6", `dynamic "srcset" on <div>`},
		{"custom element", "component P(s S) {\n<my-img srcset={s}></my-img>\n}", "4:9", `dynamic "srcset" on <my-img>`},
		{"preload", "component P(s S) {\n<link imagesrcset={s}>\n}", "4:7", `dynamic "imagesrcset" on <link>`},
		{"island", "type T struct{ S string }\nisland component I(p T) {\n<div><img srcset={p.S} alt=\"\"></div>\n}", "5:11", call},
		{"source in an island", "type T struct{ S string }\nisland component I(p T) {\n<picture><source srcset={p.S}></picture>\n}", "5:18", call},
		{"component in an island", "type T struct{ S []string }\nisland component I(p T) {\n<div><Pic /></div>\n}", "5:7", "use <server:Pic .../>"},
		{"text in an island", "type T struct{ S string }\nisland component I(p T) {\n<div><Text S={p.S} /></div>\n}", "5:7", call},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, diags := CompileAssets(filepath.Join(dir, "x.weft"), []byte("package p\n\n"+tc.src+"\n"))
			if out.Go != nil || len(diags) != 1 || !strings.Contains(diags[0].String(), "x.weft:"+tc.at+": WEFT00") || !strings.Contains(diags[0].Message, tc.want) {
				t.Errorf("got %v, want %s %s", diags, tc.at, tc.want)
			}
		})
	}
}

// Without weft check, the error of Go has to say what srcset takes.
func TestSrcsetTypeError(t *testing.T) {
	dir := tempModule(t)
	compileIn(t, dir, "types", "package fixture\ncomponent P(text string) {\n  <img src=\"/a\" srcset={text} alt=\"\">\n}\n")
	out, err := goCommand(t, dir, "build", ".")
	if err == nil || !strings.Contains(out, "types.weft:3:25:") || !strings.Contains(out, "[]render.ImageSource") {
		t.Fatalf("go build: %v\n%s", err, out)
	}
}

func TestSrcsetFormat(t *testing.T) {
	src := read(t, "testdata/srcset/pictures.weft")
	if out, diags := Format("pictures.weft", src, nil); len(diags) != 0 || !bytes.Equal(out, src) {
		t.Errorf("%v\n%s", diags, out)
	}
}

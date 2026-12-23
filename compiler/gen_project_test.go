package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// A container often builds in /app, which must not look like a routes
// directory called app.
func TestGenProjectInDirectoryCalledApp(t *testing.T) {
	for _, marker := range []string{"weft.json", "go.mod"} {
		dir := filepath.Join(t.TempDir(), "app")
		for name, content := range map[string]string{
			marker:               map[string]string{"weft.json": `{"routes":"app"}`, "go.mod": "module example.test/saas\n"}[marker],
			"app/page.weft":      "package app\n\ncomponent Page() {\n\t<p>Home</p>\n}\n",
			"emails/layout.weft": "package emails\n\ncomponent Layout(Title string) {\n\t<p>{Title}</p>\n}\n",
		} {
			path := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// The project, and a directory inside its routes.
		for _, arg := range []string{dir, filepath.Join(dir, "app")} {
			var stderr bytes.Buffer
			if status := RunGen([]string{arg}, &stderr); status != 0 {
				t.Fatalf("%s: weft gen %s = %d\n%s", marker, arg, status, stderr.String())
			}
		}
		for _, want := range []string{"app/routes_weft.go", "emails/layout_weft.go"} {
			if _, err := os.Stat(filepath.Join(dir, want)); err != nil {
				t.Errorf("%s: %v", marker, err)
			}
		}
	}
}

package guide

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/docs"
)

func run(t *testing.T, want int, args ...string) string {
	t.Helper()
	var out, errs bytes.Buffer
	if got := Run(args, "v1.2.3", &out, &errs); got != want {
		t.Fatalf("weft docs %v = %d, want %d\n%s", args, got, want, errs.String())
	}
	return out.String() + errs.String()
}

func TestTopicsAreComplete(t *testing.T) {
	internal := map[string]bool{"design": true, "spec": true} // about Weftwood itself
	files, err := fs.Glob(docs.Files, "*.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if name := strings.TrimSuffix(file, ".md"); known(name) == internal[name] {
			t.Errorf("%s: list it in docs.Topics, or here as internal", file)
		}
	}
	for _, topic := range docs.Topics {
		if text := run(t, 0, topic.Name); !strings.HasPrefix(text, "# ") {
			t.Errorf("%s starts with %.40q", topic.Name, text)
		}
	}
}

func TestDocs(t *testing.T) {
	if list := run(t, 0); !strings.Contains(list, "v1.2.3") || !strings.Contains(list, "routing") {
		t.Errorf("list: %s", list)
	}
	forms := run(t, 0, "routing", "forms")
	if !strings.HasPrefix(forms, "## Forms and actions\n") || !strings.Contains(forms, "### File uploads") || strings.Contains(forms, "## Typed links") {
		t.Errorf("section with its subsections: %.200s", forms)
	}
	if got := run(t, 1, "routing", "nothing here"); !strings.Contains(got, "Forms and actions") {
		t.Errorf("missing section: %s", got)
	}
	if got := run(t, 0, "file", "uploads"); !strings.Contains(got, `weft docs routing "File uploads"`) {
		t.Errorf("search: %s", got)
	}
	run(t, 1, "xyzzy")
	if got := split("# A\n```sh\n# comment\n```\n## B\n"); len(got) != 2 || got[1].title != "B" {
		t.Errorf("split: %+v", got)
	}
}

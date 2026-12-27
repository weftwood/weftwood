package lsp

import (
	"io/fs"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/weftwood/weftwood/compiler"
)

// Half-written files must not crash the server or give positions outside them.
func TestHalfWrittenFiles(t *testing.T) {
	var paths []string
	err := filepath.WalkDir("../../examples", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() && (entry.Name() == "node_modules" || entry.Name() == "libraries") {
			return filepath.SkipDir
		}
		if strings.HasSuffix(path, ".weft") {
			path, err = filepath.Abs(path)
			paths = append(paths, path)
		}
		return err
	})
	if err != nil || len(paths) < 20 {
		t.Fatalf("found %d files: %v", len(paths), err)
	}
	crash = func(r any) { t.Errorf("panic: %v", r) }
	defer func() { crash = nil }()
	rng := rand.New(rand.NewPCG(1, 2))
	s := newServer("test", discard{}, t.Output())
	modules := make(map[string]*module)
	rounds, answered := 6, 0
	if testing.Short() {
		rounds = 1
	}
	for i, path := range paths {
		if testing.Short() && i%4 != 0 {
			continue // the editor job in CI runs them all
		}
		original, err := readDisk(path)
		if err != nil {
			t.Fatal(err)
		}
		s.docs[path] = original
		s.dirty[path] = true
		if testing.Short() {
			// Compiling the imports is slow. Go checks the code without them.
			pkg, err := compiler.AnalyzePackage(filepath.Dir(path), s.read)
			if err != nil {
				t.Fatal(err)
			}
			s.exports[pkg.Dir], s.loading[pkg.Dir] = &exports{}, true
		}
		s.refresh()
		if dir := s.owner[path]; !testing.Short() && s.loading[dir] {
			r := <-s.loaded
			s.loading[dir], s.exports[dir], s.dirty[path] = false, r.exports, true
			s.refresh()
		}
		for round := range rounds {
			a := rng.IntN(len(original) + 1)
			b := min(a+rng.IntN(40), len(original))
			src := string(original[:a]) + []string{"", "{", "<", "}", "\"", ".", "é😀", "component X("}[rng.IntN(8)] + string(original[b:])
			if rng.IntN(4) == 0 {
				src = src[:a]
			}
			s.docs[path] = []byte(src)
			s.dirty[path] = true
			tx := newText(src)
			for _, at := range []int{a, rng.IntN(len(src) + 1)} {
				for _, method := range []string{"hover", "definition", "completion", "documentSymbol"} {
					s.answer("textDocument/"+method, path, tx.position(at))
				}
			}
			checkNames(t, s, modules, path, src, a, rng)
			if round%2 == 0 && checkNames(t, s, modules, path, string(original), rng.IntN(len(original)), rng) {
				answered++
			}
			for _, d := range s.published[path] {
				if end := tx.offset(d.Range.End); end < tx.offset(d.Range.Start) || tx.position(end) != d.Range.End {
					t.Errorf("%s: %+v is outside the text", path, d)
				}
			}
		}
		delete(s.docs, path)
	}
	if answered == 0 {
		t.Error("no name had an answer")
	}
	t.Logf("%d names had an answer", answered)
}

// checkNames asks for the name after an offset. Many answers are errors, but the
// others must be inside the text. It reports whether there was one.
func checkNames(t *testing.T, s *server, modules map[string]*module, path, src string, at int, rng *rand.Rand) bool {
	t.Helper()
	tx := newText(src)
	for at < len(src) && !wordByte(src[at]) {
		at++
	}
	method := []string{"references", "prepareRename", "rename"}[rng.IntN(3)]
	docs := map[string][]byte{path: []byte(src)}
	result, _ := s.answerNames(modules, nameRequest{method: "textDocument/" + method, path: path, at: tx.position(at), name: "Fresh", docs: docs})
	var ranges []textRange
	switch result := result.(type) {
	case []location:
		for _, l := range result {
			if l.URI == uriOf(path) {
				ranges = append(ranges, l.Range)
			}
		}
	case map[string]any:
		if method == "prepareRename" {
			ranges = append(ranges, result["range"].(textRange))
			break
		}
		for _, e := range result["changes"].(map[string][]textEdit)[uriOf(path)] {
			ranges = append(ranges, e.Range)
		}
	}
	for _, r := range ranges {
		if start, end := tx.offset(r.Start), tx.offset(r.End); end <= start || tx.position(start) != r.Start || tx.position(end) != r.End {
			t.Errorf("%s: %s gives %+v, which is outside the text", path, method, r)
		}
	}
	return len(ranges) != 0
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

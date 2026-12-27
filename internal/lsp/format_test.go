package lsp

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func (c *client) format(path string) (edits []textEdit, null bool) {
	c.t.Helper()
	raw := c.request("textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(path)}, "options": map[string]any{"tabSize": 4, "insertSpaces": true},
	})
	if err := json.Unmarshal(raw, &edits); err != nil {
		c.t.Fatal(err)
	}
	return edits, string(raw) == "null"
}

// applyText makes edits as an editor does. They refer to the text before all of them.
func applyText(t *testing.T, src string, edits []textEdit) string {
	t.Helper()
	tx := newText(src)
	end := len(src) + 1
	for _, e := range slices.Backward(edits) {
		from, to := tx.offset(e.Range.Start), tx.offset(e.Range.End)
		if from > to || to > end {
			t.Fatalf("edits overlap: %+v", edits)
		}
		src, end = src[:from]+e.NewText+src[to:], from
	}
	return src
}

func TestFormatting(t *testing.T) {
	c := start(t)
	path := filepath.Join(t.TempDir(), "page.weft")
	const src = "package views\n\ncomponent Page(N int) {\n  <p  title=\"é😀\"   hidden>{ N }</p>\n\n\n\n\t<b>ok</b>\n  if N>1 {\n    <i>a</i>\n  }\n}\n"
	const want = "package views\n\ncomponent Page(N int) {\n\t<p title=\"é😀\" hidden>{N}</p>\n\n\t<b>ok</b>\n\tif N > 1 {\n\t\t<i>a</i>\n\t}\n}\n"
	// The file is on disk in another form, or not at all.
	c.open(path, src)
	edits, _ := c.format(path)
	if got := applyText(t, src, edits); got != want {
		t.Errorf("got %q", got)
	}
	for _, e := range edits {
		if line := e.Range.Start.Line; line < 3 || line == 7 || line > 10 {
			t.Errorf("an edit of a line that is right: %+v", e)
		}
	}
	c.change(path, want)
	if edits, null := c.format(path); null || len(edits) != 0 {
		t.Errorf("formatted text has edits %+v", edits)
	}
	c.change(path, strings.Replace(src, "</p>", "", 1))
	if edits, null := c.format(path); !null {
		t.Errorf("a file with errors has edits %+v", edits)
	}
	c.change(path, strings.ReplaceAll(src, "\n", "\r\n"))
	edits, _ = c.format(path)
	if got := applyText(t, strings.ReplaceAll(src, "\n", "\r\n"), edits); got != strings.ReplaceAll(want, "\n", "\r\n") {
		t.Errorf("with CRLF: %q", got)
	}
}

// The types of an island can be in an unsaved file.
func TestFormattingReadsOpenFiles(t *testing.T) {
	dir := t.TempDir()
	props, page := filepath.Join(dir, "props.weft"), filepath.Join(dir, "page.weft")
	if err := os.WriteFile(props, []byte("package views\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := start(t)
	c.open(props, "package views\n\ntype PageProps struct {\n\tN int\n}\n")
	const src = "package views\n\nisland component Page(props PageProps) {\n<p>{ props.N }</p>\n}\n"
	c.open(page, src)
	edits, _ := c.format(page)
	if got := applyText(t, src, edits); !strings.Contains(got, "\n\t<p>{props.N}</p>\n") {
		t.Errorf("got %q", got)
	}
}

func TestLineEdits(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	pieces := []string{"a", "é", "😀", " ", "\t", "\n", "\n", "\r\n", "{", "ê"}
	text := func() string {
		var b strings.Builder
		for range rng.IntN(30) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		return b.String()
	}
	for range 20000 {
		before, after := text(), text()
		if got := applyText(t, before, lineEdits(before, after)); got != after {
			t.Fatalf("%q to %q gives %q", before, after, got)
		}
	}
}

func TestFormattingIsFast(t *testing.T) {
	path, src := example(t, "workbench/board.weft")
	s := newServer("test", discard{}, t.Output())
	for _, kind := range []string{"formatted", "to format"} {
		s.docs[path] = []byte(src)
		out := applyText(t, src, s.format(path).([]textEdit))
		if kind == "to format" {
			out = strings.ReplaceAll(out, "\n", "\n ")
		}
		s.docs[path] = []byte(out)
		times := make([]time.Duration, 100)
		for i := range times {
			start := time.Now()
			if s.format(path) == nil {
				t.Fatal("no answer")
			}
			times[i] = time.Since(start)
		}
		slices.Sort(times)
		t.Logf("%s: p50 %v, p90 %v", kind, times[50], times[90])
	}
}

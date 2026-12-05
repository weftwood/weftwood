package render

import (
	"strings"
	"testing"
)

func TestTextEscapes(t *testing.T) {
	var b strings.Builder
	Text(&b, `<script>alert("x")</script> & 'q'`)
	got := b.String()
	if strings.ContainsAny(got, `<>"'`) {
		t.Fatalf("unescaped output: %s", got)
	}
}

func TestIslandStateIsEscaped(t *testing.T) {
	type wire struct {
		Title string `json:"title"`
	}
	var b strings.Builder
	if err := IslandOpen(&b, "div", "Card", "", wire{Title: `"><img src=x onerror=alert(1)>`}); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	if strings.Count(got, `"`) != 6 || strings.Contains(got, "<img") {
		t.Fatalf("state broke out of its attribute: %s", got)
	}
	if !strings.Contains(got, `data-on="load"`) {
		t.Fatalf("default activation missing: %s", got)
	}
}

func TestIslandRejectsBadNames(t *testing.T) {
	var b strings.Builder
	if err := IslandOpen(&b, `div onclick="x"`, "Card", OnLoad, nil); err == nil {
		t.Fatal("expected error for attribute injection via tag")
	}
}

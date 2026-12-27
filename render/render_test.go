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
	if err := IslandOpen(&b, "div", "Card", "", wire{Title: `' onclick='"><img src=x onerror=alert(1)>`}); err != nil {
		t.Fatal(err)
	}
	got := b.String()
	attrs := attributes(t, got)
	if len(attrs) != 4 || attrs["data-state"] != `{"title":"' onclick='\"\u003e\u003cimg src=x onerror=alert(1)\u003e"}` || strings.Contains(got, "<img") {
		t.Fatalf("state broke out of its attribute: %s", got)
	}
	if !strings.Contains(got, `data-on="load"`) || !strings.Contains(got, `data-weft="`+ABIVersion+`"`) {
		t.Fatalf("default activation or ABI missing: %s", got)
	}
}

func TestIslandRejectsBadNames(t *testing.T) {
	var b strings.Builder
	if err := IslandOpen(&b, `div onclick="x"`, "Card", OnLoad, nil); err == nil {
		t.Fatal("expected error for attribute injection via tag")
	}
}

func TestIslandModuleAttrsEscape(t *testing.T) {
	var b strings.Builder
	if err := IslandAttrs(&b, "Card", OnInteraction, nil, `/assets/card-XYZ.js?q="x"&y=2`); err != nil {
		t.Fatal(err)
	}
	want := ` data-island="Card" data-on="interaction" data-state='null' data-weft="0" data-module="/assets/card-XYZ.js?q=&#34;x&#34;&amp;y=2"`
	if b.String() != want {
		t.Fatalf("got %s, want %s", &b, want)
	}
}

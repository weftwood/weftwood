//go:build !weftdev

package render

import (
	"bytes"
	"testing"
)

func TestWriteStaticProdIgnoresEnv(t *testing.T) {
	t.Setenv("WEFT_DEV_LITERALS", "/nonexistent/path")
	t.Setenv("WEFT_DEV_LITERALS_BUILD", "build-1")
	var b bytes.Buffer
	if err := WriteStatic(&b, "app/page.weft", 0, "<h1>Compiled</h1>"); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "<h1>Compiled</h1>" {
		t.Fatalf("got %q, want compiled literal", got)
	}
}

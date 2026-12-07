//go:build weftdev

package render

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func encodeTestSnapshot(build string, gen uint64, files map[string][]string) []byte {
	var buf []byte
	buf = append(buf, staticMagic...)
	buf = binary.BigEndian.AppendUint64(buf, gen)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(build)))
	buf = append(buf, build...)
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(files)))
	for id, slots := range files {
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(id)))
		buf = append(buf, id...)
		buf = binary.BigEndian.AppendUint32(buf, uint32(len(slots)))
		for _, lit := range slots {
			buf = binary.BigEndian.AppendUint32(buf, uint32(len(lit)))
			buf = append(buf, lit...)
		}
	}
	pad := byte(gen % 64)
	buf = append(buf, pad)
	buf = append(buf, make([]byte, pad)...)
	return buf
}

func writeAtomic(t *testing.T, path string, data []byte) {
	t.Helper()
	f, err := os.CreateTemp(filepath.Dir(path), ".snap-*")
	if err != nil {
		t.Fatal(err)
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		t.Fatal(err)
	}
}

func TestWriteStaticDevOverridesAndFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "literals-1.bin")
	store := newStaticStore(path, "build-1")

	prev := devStatics
	devStatics = store
	t.Cleanup(func() { devStatics = prev })

	renderOne := func(fileID string, slot int, lit string) string {
		t.Helper()
		var b bytes.Buffer
		if err := WriteStatic(&b, fileID, slot, lit); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	// Missing snapshot file falls back to compiled literal.
	if got := renderOne("a.weft", 0, "<p>compiled</p>"); got != "<p>compiled</p>" {
		t.Fatalf("missing file: got %q", got)
	}

	// Publish generation 1.
	writeAtomic(t, path, encodeTestSnapshot("build-1", 1, map[string][]string{
		"a.weft": {"<p>live-1</p>", "<p>slot-1</p>"},
		"b.weft": {"<div>b-1</div>"},
	}))
	if got := renderOne("a.weft", 0, "<p>compiled</p>"); got != "<p>live-1</p>" {
		t.Fatalf("gen 1 slot 0: got %q", got)
	}
	if got := renderOne("a.weft", 1, "<p>compiled-1</p>"); got != "<p>slot-1</p>" {
		t.Fatalf("gen 1 slot 1: got %q", got)
	}
	if got := renderOne("b.weft", 0, "<div>old</div>"); got != "<div>b-1</div>" {
		t.Fatalf("gen 1 b.weft: got %q", got)
	}
	// Out of range and unknown file fall back to compiled literal.
	if got := renderOne("a.weft", 2, "<p>fallback</p>"); got != "<p>fallback</p>" {
		t.Fatalf("out of range slot: got %q", got)
	}
	if got := renderOne("unknown.weft", 0, "<p>fallback</p>"); got != "<p>fallback</p>" {
		t.Fatalf("unknown file: got %q", got)
	}

	// Mismatched build token must be rejected; previous valid snapshot stays active.
	writeAtomic(t, path, encodeTestSnapshot("build-2", 2, map[string][]string{
		"a.weft": {"<p>wrong-build</p>"},
	}))
	if got := renderOne("a.weft", 0, "<p>compiled</p>"); got != "<p>live-1</p>" {
		t.Fatalf("wrong build token applied: got %q", got)
	}

	// Corrupt/truncated file must be rejected.
	writeAtomic(t, path, []byte("WFTL\x01corrupt"))
	if got := renderOne("a.weft", 0, "<p>compiled</p>"); got != "<p>live-1</p>" {
		t.Fatalf("corrupt snapshot applied: got %q", got)
	}

	// Same-length update with gen 2 applies immediately.
	writeAtomic(t, path, encodeTestSnapshot("build-1", 2, map[string][]string{
		"a.weft": {"<p>live-2</p>", "<p>slot-2</p>"},
		"b.weft": {"<div>b-2</div>"},
	}))
	if got := renderOne("a.weft", 0, "<p>compiled</p>"); got != "<p>live-2</p>" {
		t.Fatalf("gen 2 slot 0: got %q", got)
	}
	if got := renderOne("b.weft", 0, "<div>old</div>"); got != "<div>b-2</div>" {
		t.Fatalf("gen 2 b.weft: got %q", got)
	}
}

func TestWriteStaticDevConcurrentReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "literals-race.bin")
	store := newStaticStore(path, "build-race")
	writeAtomic(t, path, encodeTestSnapshot("build-race", 1, map[string][]string{
		"page.weft": {"v0"},
	}))

	var wg sync.WaitGroup
	done := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
					got := store.lookup("page.weft", 0, "fallback")
					if got == "" || (got != "fallback" && got[0] != 'v') {
						t.Errorf("unexpected value: %q", got)
						return
					}
				}
			}
		})
	}
	for gen := uint64(2); gen <= 40; gen++ {
		writeAtomic(t, path, encodeTestSnapshot("build-race", gen, map[string][]string{
			"page.weft": {fmt.Sprintf("v%d", gen)},
		}))
	}
	close(done)
	wg.Wait()
	if got := store.lookup("page.weft", 0, "fallback"); got != "v40" {
		t.Fatalf("final value = %q, want v40", got)
	}
}

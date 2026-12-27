package tsc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pack(t *testing.T, files map[string]string) (data []byte, digest string) {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	w := tar.NewWriter(zipped)
	for name, text := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha512.Sum512(out.Bytes())
	return out.Bytes(), base64.StdEncoding.EncodeToString(sum[:])
}

func TestInstall(t *testing.T) {
	binary := "package/lib/" + filepath.Base(binaryIn(""))
	good, digest := pack(t, map[string]string{binary: "tool", "package/lib/lib.d.ts": "types", "package/LICENSE": "license"})
	escape, escapeDigest := pack(t, map[string]string{"package/../../evil": "x"})
	served := good
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if served == nil {
			http.NotFound(w, r)
			return
		}
		w.Write(served)
	}))
	t.Cleanup(server.Close)
	parent := t.TempDir()
	dir := filepath.Join(parent, "1.0")
	fails := func(digest, want string) {
		t.Helper()
		err := install(t.Context(), server.Client(), server.URL, digest, dir)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("error %v, want %q", err, want)
		}
		if left, _ := os.ReadDir(parent); len(left) != 0 {
			t.Fatalf("a failed download left %v", left)
		}
	}
	fails("AAAA", "SHA-512 mismatch")
	served = escape
	fails(escapeDigest, "unexpected file")
	served = nil
	fails(digest, "404")

	served = good
	for range 2 { // the second finds the files of the first, as when two processes download
		if err := install(t.Context(), server.Client(), server.URL, digest, dir); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(binaryIn(dir))
	if err != nil || info.Size() != 4 {
		t.Fatalf("binary: %v, %v", info, err)
	}
	if filepath.Separator == '/' && info.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", info.Mode())
	}
	if left, _ := os.ReadDir(parent); len(left) != 1 {
		t.Fatalf("left %v", left)
	}
}

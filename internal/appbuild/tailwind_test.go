package appbuild

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

func TestInstallTailwind(t *testing.T) {
	data := "#!/bin/sh\necho tailwind\n"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/tailwind-test" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, data)
	}))
	t.Cleanup(server.Close)

	binary := tailwindBinary{"tailwind-test", fmt.Sprintf("%x", sha256.Sum256([]byte(data)))}
	cache := t.TempDir()
	mismatch := binary
	mismatch.sha256 = strings.Repeat("0", 64)
	if _, err := installTailwind(t.Context(), server.Client(), server.URL, cache, mismatch); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("digest mismatch: %v", err)
	}
	if files, err := os.ReadDir(cache); err != nil || len(files) != 0 {
		t.Fatalf("mismatched download left files behind: %v, %v", files, err)
	}

	path, err := installTailwind(t.Context(), server.Client(), server.URL, cache, binary)
	if err != nil || path != filepath.Join(cache, binary.name) || requests.Load() != 2 {
		t.Fatalf("initial download: %s %v, requests=%d", path, err, requests.Load())
	}
	if runtime.GOOS != "windows" {
		output, err := exec.CommandContext(t.Context(), path).Output()
		if err != nil || string(output) != "tailwind\n" {
			t.Fatalf("cached executable: %q, %v", output, err)
		}
	}
	if _, err := installTailwind(t.Context(), server.Client(), server.URL, cache, binary); err != nil || requests.Load() != 2 {
		t.Fatalf("cache reuse: %v, requests=%d", err, requests.Load())
	}
	if err := os.WriteFile(path, []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := installTailwind(t.Context(), server.Client(), server.URL, cache, binary); err != nil || requests.Load() != 3 {
		t.Fatalf("cache repair: %v, requests=%d", err, requests.Load())
	}
}

func TestTailwindOverride(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture is a shell script")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "tailwind")
	script := `#!/bin/sh
test "$*" = "--input app.css --output - --minify" || exit 1
cat app.css
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WEFT_TAILWIND_BIN", path)
	if err := os.WriteFile(filepath.Join(dir, "app.css"), []byte("body{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := compileTailwind(t.Context(), dir, "app.css", io.Discard)
	if err != nil || string(data) != "body{}" {
		t.Fatalf("compile with override: %q, %v", data, err)
	}
}

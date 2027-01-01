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
	"time"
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

func TestVerifiedTailwindRehashesRewrittenBinary(t *testing.T) {
	name := filepath.Join(t.TempDir(), "tailwindcss")
	good := []byte("verified tailwind")
	if err := os.WriteFile(name, good, 0o755); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(good))
	if !verifiedTailwind(name, digest) || !verifiedTailwind(name, digest) {
		t.Fatal("expected the original binary to verify")
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	// Same size, later modification time: the memo must not vouch for it.
	if err := os.WriteFile(name, []byte("tampered tailwind"), 0o755); err != nil {
		t.Fatal(err)
	}
	later := info.ModTime().Add(time.Second)
	if err := os.Chtimes(name, later, later); err != nil {
		t.Fatal(err)
	}
	if verifiedTailwind(name, digest) {
		t.Fatal("rewritten binary passed verification")
	}
}

func TestEnsureExecutableLeavesExecutableAlone(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureExecutable(plain); err != nil {
		t.Fatal(err)
	}
	// Windows has no permission to execute, so compare with a file that has all of 0o755.
	model := filepath.Join(dir, "model")
	if err := os.WriteFile(model, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(model, 0o755); err != nil {
		t.Fatal(err)
	}
	want, _ := os.Stat(model)
	if info, _ := os.Stat(plain); info.Mode() != want.Mode() {
		t.Fatalf("mode = %v, want %v", info.Mode(), want.Mode())
	}
	// 0o711 is executable for everyone; a chmod would rewrite it to 0o755.
	exe := filepath.Join(dir, "exe")
	if err := os.WriteFile(exe, nil, 0o711); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(exe, 0o711); err != nil { // defeat the umask
		t.Fatal(err)
	}
	want, _ = os.Stat(exe)
	if err := ensureExecutable(exe); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(exe); info.Mode() != want.Mode() {
		t.Fatalf("mode = %v, want an untouched %v", info.Mode(), want.Mode())
	}
}

// A class of a component with base: must lose to any class of its caller, which
// needs a selector without specificity.
func TestBaseVariantHasNoSpecificity(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the Tailwind CLI")
	}
	template, err := os.ReadFile("../scaffold/template/app.css.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	var variant string
	for line := range strings.Lines(string(template)) {
		if strings.HasPrefix(line, "@custom-variant base ") {
			variant = line
		}
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"app.css":   "@import \"tailwindcss\" source(none);\n@source \"./page.weft\";\n" + variant,
		"page.weft": `<p class="base:w-full w-40 base:sm:text-lg"></p>`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	css, err := compileTailwind(t.Context(), dir, "app.css", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`:where(.base\:w-full){width:100%}`, `:where(.base\:sm\:text-lg)`, `.w-40{`} {
		if !strings.Contains(string(css), want) {
			t.Errorf("no %s in\n%s", want, css)
		}
	}
}

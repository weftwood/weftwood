package appbuild

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/weftwood/weftwood/internal/atomicfile"
	"github.com/weftwood/weftwood/internal/execgroup"
)

const tailwindVersion = "v4.3.5"
const tailwindRelease = "https://github.com/tailwindlabs/tailwindcss/releases/download/" + tailwindVersion
const maxTailwindSize = 128 << 20

type tailwindBinary struct {
	name   string
	sha256 string
}

// SHA-256 values are the digest fields published by GitHub at
// https://api.github.com/repos/tailwindlabs/tailwindcss/releases/tags/v4.3.5.
var tailwindBinaries = map[string]tailwindBinary{
	"darwin/arm64":     {"tailwindcss-macos-arm64", "f3f4f5d1727e2b693b8f1c9a1492b5dd87008c86ea286bee1589cb458e6235fc"},
	"darwin/amd64":     {"tailwindcss-macos-x64", "a63702686a3ed048b3135d84a73be49ea9d47f880c9b20e54b3ef60934ad8cdf"},
	"linux/arm64":      {"tailwindcss-linux-arm64", "ffcd0d21dbd7c605dc12743ff0c0b47debc963c86b399674084c1c8f2c96ecad"},
	"linux/amd64":      {"tailwindcss-linux-x64", "e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc"},
	"linux/arm64/musl": {"tailwindcss-linux-arm64-musl", "564dad3028c029b0c69042c66a7a79873ed7289b73fcb7b37973fbf79cb9a32f"},
	"linux/amd64/musl": {"tailwindcss-linux-x64-musl", "bb050edd13f15006d872a9bb1772b908618a8df6806d30bf095cba26a09e640b"},
	"windows/amd64":    {"tailwindcss-windows-x64.exe", "2803583268c53f4713e89943e211081fddb186c0a4a7d07b5c342c6ae853ec95"},
}

func compileTailwind(ctx context.Context, dir, input string, stderr io.Writer) ([]byte, error) {
	binary, err := resolveTailwind(ctx)
	if err != nil {
		return nil, err
	}
	cmd := execgroup.CommandContext(ctx, binary, "--input", input, "--output", "-", "--minify")
	cmd.Dir, cmd.Stderr = dir, stderr
	return cmd.Output()
}

func resolveTailwind(ctx context.Context) (string, error) {
	if override := os.Getenv("WEFT_TAILWIND_BIN"); override != "" {
		return filepath.Abs(override)
	}
	platform := runtime.GOOS + "/" + runtime.GOARCH
	if runtime.GOOS == "linux" {
		// musl's ldd reports its libc even when it exits unsuccessfully.
		data, _ := execgroup.CommandContext(ctx, "ldd", "--version").CombinedOutput()
		if strings.Contains(strings.ToLower(string(data)), "musl") {
			platform += "/musl"
		}
	}
	binary, ok := tailwindBinaries[platform]
	if !ok {
		return "", fmt.Errorf("Tailwind %s is unavailable for %s; set WEFT_TAILWIND_BIN", tailwindVersion, platform)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "weftwood", "tailwind", tailwindVersion)
	client := &http.Client{Timeout: 2 * time.Minute}
	return installTailwind(ctx, client, tailwindRelease, dir, binary)
}

func installTailwind(ctx context.Context, client *http.Client, release, dir string, binary tailwindBinary) (string, error) {
	target := filepath.Join(dir, binary.name)
	if verifiedTailwind(target, binary.sha256) {
		return target, ensureExecutable(target)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, release+"/"+binary.name, nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download Tailwind %s: %s", binary.name, res.Status)
	}

	file, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(res.Body, maxTailwindSize+1))
	if err := errors.Join(copyErr, file.Chmod(0o755), file.Close()); err != nil {
		return "", err
	}
	if n > maxTailwindSize {
		return "", fmt.Errorf("Tailwind binary %s exceeds the download size limit", binary.name)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != binary.sha256 {
		return "", fmt.Errorf("Tailwind SHA-256 mismatch for %s: got %s, expected %s", binary.name, got, binary.sha256)
	}
	if err := atomicfile.Rename(file.Name(), target); err != nil {
		return "", err
	}
	return target, nil
}

// ensureExecutable changes the mode only when it must. On macOS, any chmod
// makes the next launch re-assess the 84 MB binary, which costs ~450 ms.
func ensureExecutable(name string) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o111 == 0o111 {
		return nil
	}
	return os.Chmod(name, 0o755)
}

type verifiedFile struct {
	info   os.FileInfo
	digest string
}

// verified remembers binaries hashed by this process, so a long-running
// weft dev session hashes the cached binary once instead of on every edit.
var verified sync.Map // path -> verifiedFile

func verifiedTailwind(name, digest string) bool {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxTailwindSize {
		return false
	}
	if v, ok := verified.Load(name); ok {
		prev := v.(verifiedFile)
		if prev.digest == digest && os.SameFile(prev.info, info) &&
			prev.info.Size() == info.Size() && prev.info.ModTime().Equal(info.ModTime()) {
			return true
		}
	}
	file, err := os.Open(name)
	if err != nil {
		return false
	}
	defer file.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil || hex.EncodeToString(hash.Sum(nil)) != digest {
		verified.Delete(name)
		return false
	}
	verified.Store(name, verifiedFile{info, digest})
	return true
}

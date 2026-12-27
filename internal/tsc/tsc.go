// Package tsc installs TypeScript's native compiler, which needs no Node.js.
package tsc

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const Version = "7.1.2"

const registry = "https://registry.npmjs.org/@typescript/"

const (
	maxArchive = 64 << 20
	maxFile    = 128 << 20
)

type archive struct {
	name   string
	sha512 string
}

// The checksums are the dist.integrity fields of the npm registry.
var archives = map[string]archive{
	"darwin/amd64":  {"typescript-darwin-x64", "M6lYqP/RRk/R7qhC1/1w529Ta9j+xPmPC07VVqJffPRDcSeV6gapFu3z6kpjv8pt5D3ukjjonG7OZ+6laa4A9Q=="},
	"darwin/arm64":  {"typescript-darwin-arm64", "ROVgh8dtipoZEPF/9iT0KXjmSYYqEvJkE0lZ04hCOXuJM7aaZk/cqorkjTTxTg5flNNmgTkinIMKLso7xsqQAA=="},
	"linux/amd64":   {"typescript-linux-x64", "LSv/JtN5OWFCbptROBUlqgGaYF1f7oF8jDCvrZiGIUQJZZEfCWI6QPVzV3L/o8at0PavPSzrjVhfUPdpJvg0cg=="},
	"linux/arm64":   {"typescript-linux-arm64", "zq0kYEeJC23DfgGqh8muxOJEAhNxbWpsHpjz1iSex7sO7mX5tGZsLPmIGQO7IkJPQYNLxSQRX4FHpvH094uT1w=="},
	"windows/amd64": {"typescript-win32-x64", "SNVdGaIOq1Ju3DwgbFp6ZgO3mLjR2Glav8VZkTVcfl3yrVVnU5XXKHLHzSNuuQzh/eB72A/+ekqeJ3vr8ofvgQ=="},
	"windows/arm64": {"typescript-win32-arm64", "rX04yghyJ/j+MHeTZ4tF+UEGxJd5ou3vN8/MhEP1HyiGwxDx+di6AWv7jfQppBW5L31d9eIraIgkI64SDwYiFA=="},
}

// Installed returns the path of the compiler, or "" if it must be downloaded.
func Installed() (string, error) {
	if override := os.Getenv("WEFT_TSC_BIN"); override != "" {
		return filepath.Abs(override)
	}
	dir, err := directory()
	if err != nil {
		return "", err
	}
	binary := binaryIn(dir)
	if _, err := os.Stat(binary); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return binary, nil
}

// Install downloads the compiler to the user's cache directory.
func Install(ctx context.Context) (string, error) {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	a, ok := archives[platform]
	if !ok {
		return "", fmt.Errorf("TypeScript %s is unavailable for %s; set WEFT_TSC_BIN", Version, platform)
	}
	dir, err := directory()
	if err != nil {
		return "", err
	}
	url := registry + a.name + "/-/" + a.name + "-" + Version + ".tgz"
	if err := install(ctx, &http.Client{Timeout: 2 * time.Minute}, url, a.sha512, dir); err != nil {
		return "", fmt.Errorf("download TypeScript %s: %w", Version, err)
	}
	return binaryIn(dir), nil
}

func directory() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "weftwood", "typescript", Version), nil
}

func binaryIn(dir string) string {
	name := "tsc"
	if runtime.GOOS == "windows" {
		name = "tsc.exe"
	}
	return filepath.Join(dir, "lib", name)
}

// install puts the files of an npm package in dir, all of them or none.
func install(ctx context.Context, client *http.Client, url, digest, dir string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errors.New(res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxArchive+1))
	if err != nil {
		return err
	}
	if len(data) > maxArchive {
		return errors.New("the archive is too large")
	}
	sum := sha512.Sum512(data)
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != digest {
		return fmt.Errorf("SHA-512 mismatch: got %s, expected %s", got, digest)
	}
	parent := filepath.Dir(dir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(parent, ".download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	if err := unpack(data, temp); err != nil {
		return err
	}
	if err := os.Chmod(temp, 0o755); err != nil {
		return err
	}
	if err := os.Rename(temp, dir); err != nil {
		if _, statErr := os.Stat(binaryIn(dir)); statErr == nil {
			return nil // another process was faster
		}
		return err
	}
	return nil
}

func unpack(data []byte, dir string) error {
	zipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	files := tar.NewReader(zipped)
	for {
		header, err := files.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name, ok := strings.CutPrefix(header.Name, "package/")
		if header.Typeflag != tar.TypeReg {
			continue
		}
		if name = filepath.FromSlash(name); !ok || !filepath.IsLocal(name) || header.Size > maxFile {
			return fmt.Errorf("unexpected file %q in the archive", header.Name)
		}
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if path == binaryIn(dir) {
			mode = 0o755
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, files)
		if err := errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
}

package compiler

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// RunGen runs the weft gen subcommand and returns a process exit code.
func RunGen(args []string, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft gen", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "check generated files without writing")
	asJSON := flags.Bool("json", false, "print compiler diagnostics as JSON lines")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	dirs := flags.Args()
	if len(dirs) == 0 {
		dirs = []string{"."}
	}

	status := 0
	for _, dir := range dirs {
		_, code := generateDir(dir, true, *check, *asJSON, false, stderr)
		status = max(status, code)
	}
	return status
}

// GenerateDev generates an app or a single package and removes owned outputs
// for deleted sources. It reports whether any generated client module changed.
func GenerateDev(dir string, recursive bool, stderr io.Writer) (clientChanged bool, status int) {
	return generateDir(dir, recursive, false, false, true, stderr)
}

func generateDir(dir string, recursive, check, asJSON, prune bool, stderr io.Writer) (clientChanged bool, status int) {
	encoder := json.NewEncoder(stderr)
	fail := func(err error) {
		fmt.Fprintln(stderr, err)
		status = 1
	}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			fail(err)
			return nil
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != dir && (!recursive || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if path == dir {
			fail(fmt.Errorf("weft gen: %s is not a directory", dir))
			return nil
		}
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") {
			return nil
		}
		if suffix := generatedSuffix(name); (check || prune) && suffix != "" {
			removed, err := syncOrphan(path, suffix, check)
			if err != nil {
				fail(err)
			}
			clientChanged = clientChanged || (removed && suffix == "_weft.client.ts")
		}
		if !strings.HasSuffix(name, ".weft") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			fail(err)
			return nil
		}
		out, diags := CompileAssets(path, src)
		for _, d := range diags {
			if asJSON {
				if err := encoder.Encode(d); err != nil {
					fail(err)
				}
			} else if d.Severity == "warning" {
				fmt.Fprintln(stderr, d.String()+" (warning)")
			} else {
				fmt.Fprintln(stderr, d.String())
			}
			if d.Severity == "error" {
				status = 1
			}
		}
		if out.Go != nil {
			base := strings.TrimSuffix(path, ".weft")
			if _, err := syncGenerated(base+"_weft.go", out.Go, check); err != nil {
				fail(err)
			}
			target := base + "_weft.client.ts"
			var changed bool
			var err error
			if out.Client != nil {
				changed, err = syncGenerated(target, out.Client, check)
			} else {
				changed, err = staleClient(target, check)
			}
			if err != nil {
				fail(err)
			}
			clientChanged = clientChanged || changed
		}
		return nil
	})
	if err != nil {
		fail(err)
	}
	return clientChanged, status
}

func generatedSuffix(name string) string {
	for _, suffix := range []string{"_weft.go", "_weft.client.ts"} {
		if strings.HasSuffix(name, suffix) {
			return suffix
		}
	}
	return ""
}

func staleClient(path string, check bool) (bool, error) {
	generated, err := hasGeneratedHeader(path)
	if err != nil || !generated {
		return false, err
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date (source has no islands)", path)
	}
	err = os.Remove(path)
	return err == nil, err
}

func syncOrphan(path, suffix string, check bool) (bool, error) {
	src := strings.TrimSuffix(path, suffix) + ".weft"
	_, err := os.Stat(src)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	generated, err := hasGeneratedHeader(path)
	if err != nil {
		return false, err
	}
	if !generated {
		return false, nil
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date (source %s is missing)", path, src)
	}
	err = os.Remove(path)
	return err == nil, err
}

func hasGeneratedHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	header := make([]byte, len(generatedHeader))
	if _, err := io.ReadFull(f, header); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return false, nil
		}
		return false, err
	}
	return string(header) == generatedHeader, nil
}

func syncGenerated(path string, out []byte, check bool) (bool, error) {
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, out) {
		return false, nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if check {
		return false, fmt.Errorf("weft gen: %s is out of date", path)
	}
	// Rename a complete file into place so readers never see partial output.
	f, err := os.CreateTemp(filepath.Dir(path), ".weft-gen-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o644); err == nil {
		_, err = f.Write(out)
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return false, errors.Join(err, closeErr)
	}
	err = os.Rename(f.Name(), path)
	return err == nil, err
}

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
	encoder := json.NewEncoder(stderr)
	fail := func(err error) {
		fmt.Fprintln(stderr, err)
		status = 1
	}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				fail(err)
				return nil
			}
			name := entry.Name()
			if entry.IsDir() {
				if path != dir && (name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".")) {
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
			if *check && strings.HasSuffix(name, "_weft.go") {
				if err := checkOrphan(path); err != nil {
					fail(err)
				}
			}
			if !strings.HasSuffix(name, ".weft") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				fail(err)
				return nil
			}
			out, diags := Compile(path, src)
			for _, d := range diags {
				if *asJSON {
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
			if out != nil {
				target := strings.TrimSuffix(path, ".weft") + "_weft.go"
				if err := syncGenerated(target, out, *check); err != nil {
					fail(err)
				}
			}
			return nil
		})
		if err != nil {
			fail(err)
		}
	}
	return status
}

func checkOrphan(path string) error {
	src := strings.TrimSuffix(path, "_weft.go") + ".weft"
	_, err := os.Stat(src)
	if err == nil {
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	header := make([]byte, len(generatedHeader))
	if _, err := io.ReadFull(f, header); err == nil && string(header) == generatedHeader {
		return fmt.Errorf("weft gen: %s is out of date (source %s is missing)", path, src)
	} else if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	return nil
}

func syncGenerated(path string, out []byte, check bool) error {
	old, err := os.ReadFile(path)
	if err == nil && bytes.Equal(old, out) {
		return nil
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if check {
		return fmt.Errorf("weft gen: %s is out of date", path)
	}
	// Rename a complete file into place so readers never see partial output.
	f, err := os.CreateTemp(filepath.Dir(path), ".weft-gen-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0o644); err == nil {
		_, err = f.Write(out)
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(f.Name(), path)
}

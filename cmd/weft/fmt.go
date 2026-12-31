package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/atomicfile"
)

func runFormat(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft fmt", flag.ContinueOnError)
	flags.SetOutput(stderr)
	check := flags.Bool("check", false, "list unformatted files without writing")
	if err := flags.Parse(args); errors.Is(err, flag.ErrHelp) {
		return 0
	} else if err != nil {
		return 2
	}
	paths := flags.Args()
	if len(paths) == 0 {
		paths = []string{"."}
	}
	status := 0
	fail := func(err error) {
		fmt.Fprintln(stderr, "weft fmt:", err)
		status = 1
	}
	format := func(path string) {
		src, err := os.ReadFile(path)
		if err != nil {
			fail(err)
			return
		}
		out, diags := compiler.Format(path, src, nil)
		for _, d := range diags {
			fmt.Fprintln(stderr, d)
			status = 1
		}
		if len(diags) != 0 || bytes.Equal(out, src) {
			return
		}
		fmt.Fprintln(stdout, path)
		if *check {
			status = 1
		} else if err := replaceFile(path, out); err != nil {
			fail(err)
		}
	}
	for _, root := range paths {
		info, err := os.Stat(root)
		if err != nil {
			fail(err)
			continue
		}
		if !info.IsDir() {
			if strings.HasSuffix(root, ".weft") {
				format(root)
			} else {
				fail(fmt.Errorf("%s is not a .weft file", root))
			}
			continue
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				fail(err)
				return nil
			}
			name := entry.Name()
			hidden := path != root && strings.HasPrefix(name, ".")
			if entry.IsDir() {
				if hidden || path != root && (name == "vendor" || name == "node_modules") {
					return filepath.SkipDir
				}
				return nil
			}
			if !hidden && entry.Type().IsRegular() && strings.HasSuffix(name, ".weft") {
				format(path)
			}
			return nil
		})
		if err != nil {
			fail(err)
		}
	}
	return status
}

// replaceFile renames a complete file into place, with the permissions of the
// old one.
func replaceFile(path string, data []byte) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".weft-fmt-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(info.Mode().Perm()); err == nil {
		_, err = f.Write(data)
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return atomicfile.Rename(f.Name(), path)
}

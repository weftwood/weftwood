package uikit

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

const lockPath = "weft-ui.lock.json"

type lock struct {
	RegistryVersion string            `json:"registryVersion"`
	Files           map[string]record `json:"files"`
}

type record struct {
	Component       string `json:"component"`
	SHA256          string `json:"sha256"`
	RegistryVersion string `json:"registryVersion"`
	Source          string `json:"source"`
	License         string `json:"license"`
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func readLock(root *os.Root) (lock, error) {
	data, err := root.ReadFile(lockPath)
	if errors.Is(err, fs.ErrNotExist) {
		return lock{Files: map[string]record{}}, nil
	}
	if err != nil {
		return lock{}, err
	}
	var state lock
	if err := json.Unmarshal(data, &state); err != nil {
		return lock{}, fmt.Errorf("read %s: %w", lockPath, err)
	}
	if state.RegistryVersion == "" || state.Files == nil {
		return lock{}, fmt.Errorf("invalid %s", lockPath)
	}
	return state, nil
}

func localFile(root *os.Root, path string) ([]byte, bool, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := root.ReadFile(path)
	return data, true, err
}

// Run executes a registry operation in the given application directory.
func Run(command, dir string, names []string, output io.Writer) error {
	return builtin.run(command, dir, names, output)
}

func (r registry) run(command, dir string, names []string, output io.Writer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if command != "diff" {
		// Serialize installers so lockfile writes cannot omit a concurrent add.
		const guard = ".weft-ui-install"
		if err := root.Mkdir(guard, 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("another weft add/update appears to be running; if not, remove %s", filepath.Join(dir, guard))
			}
			return fmt.Errorf("acquire %s: %w", guard, err)
		}
		defer root.Remove(guard)
	}
	state, err := readLock(root)
	if err != nil {
		return err
	}
	if command != "add" {
		installed := make(map[string]bool)
		for _, file := range state.Files {
			installed[file.Component] = true
		}
		if len(names) == 0 {
			names = slices.Sorted(maps.Keys(installed))
		}
		for _, name := range names {
			if !installed[name] {
				return fmt.Errorf("%q is not installed", name)
			}
		}
	}
	ctx, err := resolveAppContext(root, dir)
	if err != nil {
		return err
	}
	files, err := r.files(names, ctx)
	if err != nil {
		return err
	}
	if command == "diff" {
		return diffFiles(root, files, output)
	}
	return r.install(command, root, state, files, output)
}

type change struct {
	file    sourceFile
	write   bool
	current []byte
	exists  bool
}

func (r registry) install(command string, root *os.Root, state lock, files []sourceFile, output io.Writer) error {
	var changes []change
	var conflicts []error
	for _, file := range files {
		data, exists, err := localFile(root, file.path)
		if err != nil {
			return err
		}
		baseline, installed := state.Files[file.path]
		if command == "add" && installed {
			if !exists {
				conflicts = append(conflicts, fmt.Errorf("%s is tracked but missing", file.path))
			}
			continue
		}
		matches := exists && bytes.Equal(data, file.data)
		unchanged := installed && exists && digest(data) == baseline.SHA256
		switch {
		case matches || unchanged || (!exists && !installed):
			if !installed || baseline != file.record || !matches {
				changes = append(changes, change{file, !matches, data, exists})
			}
		case !installed:
			conflicts = append(conflicts, fmt.Errorf("%s exists and differs from the registry", file.path))
		case !exists:
			conflicts = append(conflicts, fmt.Errorf("%s is tracked but missing", file.path))
		default:
			conflicts = append(conflicts, fmt.Errorf("%s is locally modified; see weft diff", file.path))
		}
	}
	if command == "add" && len(conflicts) != 0 {
		return errors.Join(conflicts...)
	}
	if len(changes) == 0 {
		return errors.Join(conflicts...)
	}
	for _, change := range changes {
		if err := apply(root, change); err != nil {
			return errors.Join(append(conflicts, err)...)
		}
		state.Files[change.file.path] = change.file.record
	}
	state.RegistryVersion = r.version
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	if err := replace(root, lockPath, append(data, '\n'), true); err != nil {
		return err
	}
	for _, change := range changes {
		fmt.Fprintf(output, "%s %s\n", command, change.file.path)
	}
	return errors.Join(conflicts...)
}

func apply(root *os.Root, change change) error {
	if !change.write {
		return nil
	}
	path := change.file.path
	if err := root.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, exists, err := localFile(root, path)
	if err != nil {
		return err
	}
	if exists != change.exists || !bytes.Equal(data, change.current) {
		return fmt.Errorf("%s changed during installation", path)
	}
	return replace(root, path, change.file.data, exists)
}

func replace(root *os.Root, path string, data []byte, overwrite bool) error {
	temp := filepath.Join(filepath.Dir(path), ".weft-ui-"+rand.Text())
	f, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	defer root.Remove(temp)
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if overwrite {
		return root.Rename(temp, path)
	}
	return root.Link(temp, path)
}

// Package uikit implements weft's copy-in component registry.
package uikit

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/weftwood/weftwood/ui"
)

const version = "0.1.0"

type component struct {
	files []string
	deps  []string
}

type registry struct {
	version string
	source  fs.FS
	items   map[string]component
}

var builtin = registry{version, ui.Source, map[string]component{
	"theme":        {files: []string{"ui.css", "LICENSE"}},
	"field-error":  {files: []string{"field-error.weft"}, deps: []string{"theme"}},
	"input":        {files: []string{"input.weft"}, deps: []string{"field-error"}},
	"textarea":     {files: []string{"textarea.weft"}, deps: []string{"field-error"}},
	"button":       {files: []string{"button.weft"}, deps: []string{"theme"}},
	"label":        {files: []string{"label.weft"}, deps: []string{"theme"}},
	"card":         {files: []string{"card.weft"}, deps: []string{"theme"}},
	"badge":        {files: []string{"badge.weft"}, deps: []string{"theme"}},
	"checkbox":     {files: []string{"checkbox.weft"}, deps: []string{"theme"}},
	"switch":       {files: []string{"switch.weft"}, deps: []string{"theme"}},
	"dialog":       {files: []string{"dialog.weft"}, deps: []string{"theme"}},
	"theme-toggle": {files: []string{"theme-toggle.weft"}, deps: []string{"theme"}},
	"combobox":     {files: []string{"combobox.weft", "combobox.ts"}, deps: []string{"theme"}},
}}

type sourceFile struct {
	path string
	data []byte
	record
}

func (r registry) files(names []string) ([]sourceFile, error) {
	var files []sourceFile
	seen := make(map[string]bool)
	var visit func(string) error
	visit = func(name string) error {
		if seen[name] {
			return nil
		}
		item, ok := r.items[name]
		if !ok {
			return fmt.Errorf("unknown registry component %q", name)
		}
		seen[name] = true
		for _, dep := range item.deps {
			if err := visit(dep); err != nil {
				return err
			}
		}
		for _, filename := range item.files {
			source := "registry/" + filename
			if strings.HasSuffix(filename, ".weft") {
				source += ".tmpl"
			}
			data, err := fs.ReadFile(r.source, source)
			if err != nil {
				return err
			}
			files = append(files, sourceFile{"components/" + filename, data, record{
				Component: name, SHA256: digest(data), RegistryVersion: r.version,
				Source: "github.com/weftwood/weftwood/ui/" + source, License: "MIT",
			}})
		}
		return nil
	}
	for _, name := range names {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(files, func(a, b sourceFile) int { return strings.Compare(a.path, b.path) })
	return files, nil
}

// Package uikit implements weft's copy-in component registry.
package uikit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/weftwood/weftwood/ui"
)

const version = "0.11.0"

type targetKind uint8

const (
	targetComponents targetKind = iota
	targetRoutes
	targetEmails
)

type entryFile struct {
	source string
	dest   string
	target targetKind
	tmpl   bool
}

type component struct {
	files   []string
	entries []entryFile
	deps    []string
}

type registry struct {
	version string
	source  fs.FS
	items   map[string]component
}

type appContext struct {
	RoutesPackage    string
	ComponentsImport string
	EmailsImport     string
}

var builtin = registry{version, ui.Source, map[string]component{
	"theme":        {files: []string{"ui.css", "LICENSE"}},
	"field-error":  {files: []string{"field-error.weft"}, deps: []string{"theme"}},
	"input":        {files: []string{"input.weft"}, deps: []string{"field-error"}},
	"textarea":     {files: []string{"textarea.weft"}, deps: []string{"field-error"}},
	"select":       {files: []string{"select.weft"}, deps: []string{"field-error"}},
	"alert":        {files: []string{"alert.weft"}, deps: []string{"theme"}},
	"tabs":         {files: []string{"tabs.weft"}, deps: []string{"theme"}},
	"tooltip":      {files: []string{"tooltip.weft"}, deps: []string{"theme"}},
	"button":       {files: []string{"button.weft"}, deps: []string{"theme"}},
	"label":        {files: []string{"label.weft"}, deps: []string{"theme"}},
	"card":         {files: []string{"card.weft"}, deps: []string{"theme"}},
	"badge":        {files: []string{"badge.weft"}, deps: []string{"theme"}},
	"checkbox":     {files: []string{"checkbox.weft"}, deps: []string{"theme"}},
	"radio":        {files: []string{"radio.weft"}, deps: []string{"field-error"}},
	"switch":       {files: []string{"switch.weft"}, deps: []string{"theme"}},
	"dialog":       {files: []string{"dialog.weft"}, deps: []string{"theme"}},
	"menu":         {files: []string{"menu.weft"}, deps: []string{"theme"}},
	"sheet":        {files: []string{"sheet.weft"}, deps: []string{"theme"}},
	"toast":        {files: []string{"toast.weft"}, deps: []string{"theme"}},
	"theme-toggle": {files: []string{"theme-toggle.weft"}, deps: []string{"theme"}},
	"combobox":     {files: []string{"combobox.weft", "combobox.ts"}, deps: []string{"theme"}},
	"table":        {files: []string{"table.weft"}, deps: []string{"theme"}},
	"date-picker":  {files: []string{"date-picker.weft"}, deps: []string{"field-error"}},
	"auth": {
		entries: []entryFile{
			{source: "auth/auth.go.tmpl", dest: "auth.go", target: targetRoutes, tmpl: true},
			{source: "auth/auth_email.go.tmpl", dest: "auth_email.go", target: targetRoutes, tmpl: true},
			{source: "auth/login.weft.tmpl", dest: "(auth)/login/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/signup.weft.tmpl", dest: "(auth)/signup/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/signup-confirm.weft.tmpl", dest: "(auth)/signup/confirm/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/forgot-password.weft.tmpl", dest: "(auth)/forgot-password/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/reset-password.weft.tmpl", dest: "(auth)/reset-password/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/logout.weft.tmpl", dest: "(auth)/logout/page.weft", target: targetRoutes, tmpl: true},
			{source: "auth/emails.weft.tmpl", dest: "auth.weft", target: targetEmails},
		},
		deps: []string{"input", "button", "label", "card", "field-error", "email"},
	},
	"email": {entries: []entryFile{
		{source: "LICENSE", dest: "LICENSE", target: targetEmails},
		{source: "email/layout.weft.tmpl", dest: "layout.weft", target: targetEmails},
		{source: "email/button.weft.tmpl", dest: "button.weft", target: targetEmails},
		{source: "email/welcome.weft.tmpl", dest: "welcome.weft", target: targetEmails},
	}},
}}

type sourceFile struct {
	path string
	data []byte
	record
}

func (c component) allEntries() []entryFile {
	if len(c.files) == 0 {
		return c.entries
	}
	out := make([]entryFile, 0, len(c.files)+len(c.entries))
	for _, filename := range c.files {
		src := filename
		if strings.HasSuffix(filename, ".weft") {
			src += ".tmpl"
		}
		out = append(out, entryFile{
			source: src,
			dest:   filename,
			target: targetComponents,
		})
	}
	return append(out, c.entries...)
}

func (r registry) files(names []string, ctx appContext) ([]sourceFile, error) {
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
		for _, entry := range item.allEntries() {
			source := "registry/" + entry.source
			data, err := fs.ReadFile(r.source, source)
			if err != nil {
				return err
			}
			if entry.tmpl {
				data, err = renderTemplate(source, data, ctx)
				if err != nil {
					return err
				}
			}
			destDir := "components"
			switch entry.target {
			case targetRoutes:
				destDir = ctx.RoutesPackage
			case targetEmails:
				destDir = "emails"
			}
			files = append(files, sourceFile{destDir + "/" + entry.dest, data, record{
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

func renderTemplate(name string, src []byte, ctx appContext) ([]byte, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Parse(string(src))
	if err != nil {
		return nil, fmt.Errorf("parse template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, ctx); err != nil {
		return nil, fmt.Errorf("render template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

func resolveAppContext(root *os.Root, dir string) (appContext, error) {
	routesDir, err := resolveRoutesDir(root)
	if err != nil {
		return appContext{}, err
	}
	appImport := resolveAppImport(dir)
	return appContext{
		RoutesPackage:    routesDir,
		ComponentsImport: path.Join(appImport, "components"),
		EmailsImport:     path.Join(appImport, "emails"),
	}, nil
}

func resolveRoutesDir(root *os.Root) (string, error) {
	routesDir := "app"
	data, err := root.ReadFile("weft.json")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("read weft.json: %w", err)
	}
	if err == nil {
		var cfg struct {
			Routes string `json:"routes"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			return "", fmt.Errorf("parse weft.json: %w", err)
		}
		if cfg.Routes != "" {
			routesDir = cfg.Routes
		}
	}
	if !token.IsIdentifier(routesDir) || routesDir == "main" || routesDir == "_" ||
		strings.HasPrefix(routesDir, "_") || routesDir == "vendor" {
		return "", fmt.Errorf("weft.json: routes %q must name a Go package in a direct child directory", routesDir)
	}
	return routesDir, nil
}

func resolveAppImport(dir string) string {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "example.com/app"
	}
	cur := absDir
	for {
		modFile := filepath.Join(cur, "go.mod")
		if modPath, ok := readModulePath(modFile); ok {
			rel, err := filepath.Rel(cur, absDir)
			if err == nil {
				rel = filepath.ToSlash(rel)
				if rel == "." {
					return modPath
				}
				return path.Join(modPath, rel)
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return "example.com/app"
}

func readModulePath(goModPath string) (string, bool) {
	f, err := os.Open(goModPath)
	if err != nil {
		return "", false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if idx := strings.Index(line, "//"); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "module")
		if !ok || len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
			continue
		}
		mod := strings.TrimSpace(rest)
		if strings.HasPrefix(mod, `"`) {
			unquoted, err := strconv.Unquote(mod)
			if err != nil || unquoted == "" {
				return "", false
			}
			return unquoted, true
		}
		if fields := strings.Fields(mod); len(fields) == 1 {
			return fields[0], true
		}
		return "", false
	}
	return "", false
}

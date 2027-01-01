package lsp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/weftwood/weftwood/compiler"
	"github.com/weftwood/weftwood/internal/tsc"
)

var crash func(any) // for tests

const typingPause = 25 * time.Millisecond

// Run serves the language server protocol on in and out.
func Run(args []string, version string, in io.Reader, out, stderr io.Writer) int {
	flags := flag.NewFlagSet("weft lsp", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Bool("stdio", true, "use standard input and output, the only transport")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	s := newServer(version, out, stderr)
	return s.serve(in)
}

type server struct {
	version string
	out     *writer
	log     io.Writer

	docs      map[string][]byte // open files
	good      map[string][]byte // .weft file → its last Go
	packages  map[string]*checked
	owner     map[string]string // .weft file → package directory
	exports   map[string]*exports
	loading   map[string]bool
	stale     map[string]bool // packages whose imports may have changed
	dirty     map[string]bool // .weft files to check again
	published map[string][]diagnostic

	goDocs map[string][]byte // open Go files, only for the requests about names
	edits  int               // counts changes of open files
	names  chan nameRequest
	named  chan nameResult

	loaded   chan loadResult
	shutdown bool

	installing bool       // or tried to
	installed  chan error // TypeScript
	// The package directories in which TypeScript runs, each with the package to
	// check next if it changed in the meantime.
	scripts  map[string]*compiler.Package
	scripted chan scriptResult
}

type loadResult struct {
	dir     string
	exports *exports
}

type scriptResult struct {
	dir  string
	list []compiler.Diagnostic
	err  error
}

func newServer(version string, out, stderr io.Writer) *server {
	return &server{
		version: version, out: &writer{w: out}, log: stderr,
		docs: make(map[string][]byte), good: make(map[string][]byte), packages: make(map[string]*checked),
		owner: make(map[string]string), exports: make(map[string]*exports), loading: make(map[string]bool),
		stale: make(map[string]bool), dirty: make(map[string]bool), published: make(map[string][]diagnostic),
		loaded: make(chan loadResult, 16), installed: make(chan error, 1),
		goDocs: make(map[string][]byte), named: make(chan nameResult, 100),
		scripts: make(map[string]*compiler.Package), scripted: make(chan scriptResult, 16),
	}
}

func (s *server) serve(in io.Reader) int {
	messages := make(chan message)
	failed := make(chan error, 1)
	go func() {
		r := bufio.NewReader(in)
		for {
			m, err := readMessage(r)
			if err != nil {
				failed <- err
				return
			}
			messages <- m
		}
	}()
	timer := time.NewTimer(0)
	for {
		select {
		case m := <-messages:
			if m.Method == "exit" {
				if s.shutdown {
					return 0
				}
				return 1
			}
			s.handle(m)
			if len(s.dirty) != 0 {
				timer.Reset(typingPause)
			}
		case <-timer.C:
			s.refresh()
		case r := <-s.loaded:
			s.loading[r.dir] = false
			s.exports[r.dir] = r.exports
			for path, dir := range s.owner {
				if dir == r.dir {
					s.dirty[path] = true
				}
			}
			s.refresh()
		case err := <-s.installed:
			if err != nil {
				fmt.Fprintln(s.log, "weft lsp:", err)
				continue
			}
			for path := range s.owner {
				s.dirty[path] = true
			}
			s.refresh()
		case r := <-s.named:
			s.replyNames(r)
		case r := <-s.scripted:
			next := s.scripts[r.dir]
			delete(s.scripts, r.dir)
			if next != nil {
				s.checkScripts(next)
				continue
			}
			if r.err != nil {
				fmt.Fprintln(s.log, "weft lsp:", r.err)
				continue
			}
			c := s.packages[r.dir]
			c.scripts = r.list
			s.publish(c)
		case err := <-failed:
			if !errors.Is(err, io.EOF) {
				fmt.Fprintln(s.log, "weft lsp:", err)
			}
			return 1
		}
	}
}

func (s *server) read(path string) ([]byte, error) {
	if src, ok := s.docs[path]; ok {
		return src, nil
	}
	return readDisk(path)
}

// refresh checks the packages of changed files and publishes what changed.
func (s *server) refresh() {
	done := make(map[string]bool)
	for _, path := range slices.Sorted(maps.Keys(s.dirty)) {
		if done[s.owner[path]] {
			continue
		}
		pkg, err := compiler.AnalyzePackage(filepath.Dir(path), s.read)
		if err != nil {
			fmt.Fprintln(s.log, "weft lsp:", err)
			continue
		}
		done[pkg.Dir] = true
		for _, f := range pkg.Files {
			s.owner[f.Path] = pkg.Dir
		}
		s.owner[path] = pkg.Dir
		c := check(pkg, s.read, s.good, s.exports[pkg.Dir])
		if last := s.packages[pkg.Dir]; last != nil {
			c.scripts = last.scripts // until the new ones are known
		}
		s.packages[pkg.Dir] = c
		s.checkScripts(pkg)
		s.publish(c)
		s.load(c)
	}
	clear(s.dirty)
}

// checkScripts looks for the TypeScript errors of a package in the background,
// one run at a time. The first time, it downloads TypeScript.
func (s *server) checkScripts(pkg *compiler.Package) {
	if !hasScripts(pkg) || !wantsTypeScript(pkg.Dir) {
		s.packages[pkg.Dir].scripts = nil
		return
	}
	if waiting, running := s.scripts[pkg.Dir]; running {
		if waiting != pkg {
			s.scripts[pkg.Dir] = pkg
		}
		return
	}
	binary, err := tsc.Installed()
	if err != nil {
		fmt.Fprintln(s.log, "weft lsp:", err)
		return
	}
	if binary == "" {
		if !s.installing {
			s.installing = true
			go func() {
				_, err := tsc.Install(context.Background())
				s.installed <- err
			}()
		}
		return
	}
	s.scripts[pkg.Dir] = nil
	docs := maps.Clone(s.docs)
	go func() {
		list, err := scriptErrors(binary, []*compiler.Package{pkg}, func(path string) ([]byte, error) {
			if src, ok := docs[path]; ok {
				return src, nil
			}
			return readDisk(path)
		})
		s.scripted <- scriptResult{pkg.Dir, list, err}
	}()
}

func (s *server) publish(c *checked) {
	for path, list := range c.diagnostics() {
		if old, ok := s.published[path]; ok && slices.Equal(old, list) {
			continue
		}
		s.published[path] = list
		_ = s.out.notify("textDocument/publishDiagnostics", map[string]any{"uri": uriOf(path), "diagnostics": list})
	}
}

// load looks up the imports of a package in the background when it has new ones
// or when another package changed.
func (s *server) load(c *checked) {
	have := s.exports[c.Dir]
	missing := have == nil || s.stale[c.Dir]
	wanted := c.imports()
	for _, path := range wanted {
		missing = missing || have.files[path] == "" && have.failed[path] == ""
	}
	if !missing || s.loading[c.Dir] {
		return
	}
	s.loading[c.Dir], s.stale[c.Dir] = true, false
	docs := maps.Clone(s.docs)
	go func() {
		s.loaded <- loadResult{c.Dir, loadExports(c.Dir, wanted, docs, nil)}
	}()
}

func (c *checked) imports() []string {
	paths := make(map[string]bool)
	for _, f := range c.files {
		for _, spec := range f.Imports {
			if path, err := strconv.Unquote(spec.Path.Value); err == nil && path != "" && path != "unsafe" && path != "C" {
				paths[path] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(paths))
}

func goCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	return cmd
}

// loadExports compiles the imports. Generated files on disk can be old or
// missing, so the go command gets the ones that belong to the current text.
func loadExports(dir string, imports []string, docs map[string][]byte, done analyses) *exports {
	fail := func(why string) *exports {
		return (&exports{files: make(map[string]string), failed: make(map[string]string), dirs: make(map[string]string)}).fail(imports, why)
	}
	temp, err := os.MkdirTemp("", "weft-lsp-")
	if err != nil {
		return fail(err.Error())
	}
	defer os.RemoveAll(temp)
	read := func(path string) ([]byte, error) {
		if src, ok := docs[path]; ok {
			return src, nil
		}
		return readDisk(path)
	}
	over, err := writeOverlay(dir, temp, dir, read, done)
	if err != nil {
		return fail(err.Error())
	}
	return listExports(dir, over, imports)
}

func listExports(dir string, over overlay, imports []string) *exports {
	result := &exports{files: make(map[string]string), failed: make(map[string]string), dirs: make(map[string]string), causes: make(map[string][]compiler.Diagnostic)}
	args := []string{"list", "-e", "-export", "-deps", "-json=ImportPath,Dir,Export,Standard,Error,DepsErrors"}
	if over.file != "" {
		args = append(args, "-overlay", over.file)
	}
	cmd := goCommand(dir, append(append(args, "--"), imports...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg struct {
			ImportPath, Dir, Export string
			Standard                bool
			Error                   *listError
			DepsErrors              []*listError
		}
		if decoder.Decode(&pkg) != nil {
			break
		}
		result.dirs[pkg.ImportPath] = pkg.Dir
		if pkg.Dir != "" && !pkg.Standard && !strings.Contains(pkg.Dir, "@") {
			result.local = append(result.local, pkg.Dir) // not in the module cache
		}
		if pkg.Export != "" {
			result.files[pkg.ImportPath] = pkg.Export
			continue
		}
		problems := pkg.DepsErrors
		if pkg.Error != nil {
			problems = append([]*listError{pkg.Error}, problems...)
		}
		for _, e := range problems {
			for _, d := range e.diagnostics(dir, over, result.dirs) {
				if !slices.Contains(result.causes[pkg.ImportPath], d) {
					result.causes[pkg.ImportPath] = append(result.causes[pkg.ImportPath], d)
				}
			}
		}
		if len(problems) != 0 && len(result.causes[pkg.ImportPath]) == 0 {
			result.failed[pkg.ImportPath] = problems[0].String()
		}
	}
	if err != nil && len(result.files) == 0 {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return result.fail(imports, text)
		}
		return result.fail(imports, err.Error())
	}
	return result.fail(imports, "the package has errors")
}

// listError is an error of go list. Err has the output of the Go compiler, or a
// message about the import at Pos.
type listError struct {
	ImportStack []string
	Pos, Err    string
}

func (e *listError) diagnostics(dir string, over overlay, packages map[string]string) []compiler.Diagnostic {
	text := e.Err
	if e.Pos != "" {
		text = e.Pos + ": " + text
	}
	return goOutput(text, dir, over, packages)
}

func (e *listError) String() string {
	text := strings.TrimSpace(e.Err)
	if n := len(e.ImportStack); n > 1 && strings.HasPrefix(text, "import cycle") {
		cycle := e.ImportStack[slices.Index(e.ImportStack, e.ImportStack[n-1]):]
		text += ": " + strings.Join(cycle, " imports ")
	}
	return text
}

// fail sets the reason for the imports that have no compiled form or reason yet.
func (e *exports) fail(imports []string, why string) *exports {
	for _, path := range imports {
		if e.files[path] == "" && e.failed[path] == "" {
			e.failed[path] = why
		}
	}
	return e
}

// overlay has the code that the go command reads in place of the files on disk.
type overlay struct {
	file string // for the -overlay flag, or "" if the code on disk is right
	// dirs has the directory of each package by the name that its temporary one
	// has. The name is always the same, because go vet repeats what it printed
	// before for a package, with the temporary paths of that time.
	dirs map[string]string
}

// original returns the path that people know for one in an error of the go command.
func (o overlay) original(path string) string {
	parts := strings.Split(path, string(filepath.Separator))
	for i, part := range parts {
		if dir := o.dirs[part]; dir != "" {
			return filepath.Join(dir, filepath.Join(parts[i+1:]...))
		}
	}
	return path
}

// writeOverlay passes the generated code of the module's .weft packages to the go
// command, except for the package in the directory skip.
func writeOverlay(dir, temp, skip string, read func(string) ([]byte, error), done analyses) (overlay, error) {
	over := overlay{dirs: make(map[string]string)}
	root := moduleRoot(dir)
	if root == "" {
		return over, nil
	}
	replace := make(map[string]string)
	add := func(path string, code []byte) error {
		if old, err := os.ReadFile(path); code == nil || err == nil && bytes.Equal(old, code) {
			return nil
		}
		dir := filepath.Dir(path)
		name := fmt.Sprintf("weft-%x", sha256.Sum256([]byte(dir)))[:25]
		over.dirs[name] = dir
		file := filepath.Join(temp, name, filepath.Base(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		replace[path] = file
		return os.WriteFile(file, code, 0o600)
	}
	err := eachPackage(root, read, done, func(pkg *compiler.Package) error {
		if pkg.Dir == skip {
			return nil
		}
		current := map[string]bool{pkg.TablePath: true}
		for _, f := range pkg.Files {
			current[f.GoPath] = true
			if err := add(f.GoPath, f.Go); err != nil {
				return err
			}
		}
		if err := add(pkg.TablePath, pkg.Table); err != nil {
			return err
		}
		// Code of a deleted .weft file stays until the next build. An empty
		// replacement hides it from the go command.
		entries, err := os.ReadDir(pkg.Dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			path := filepath.Join(pkg.Dir, entry.Name())
			if !strings.HasSuffix(path, "_weft.go") || current[path] {
				continue
			}
			if generated, err := compiler.IsGenerated(path); err != nil {
				return err
			} else if generated {
				replace[path] = ""
			}
		}
		return nil
	})
	if err != nil || len(replace) == 0 {
		return over, err
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		return over, err
	}
	over.file = filepath.Join(temp, "overlay.json")
	return over, os.WriteFile(over.file, data, 0o600)
}

func moduleRoot(dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// analyses keeps the packages that a command has analyzed, by directory. The
// server has none, because its files change.
type analyses map[string]*compiler.Package

var analyze = compiler.AnalyzePackage // for tests

// eachPackage analyzes the packages with .weft files under root.
func eachPackage(root string, read func(string) ([]byte, error), done analyses, do func(*compiler.Package) error) error {
	seen := make(map[string]bool)
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := entry.Name()
		if entry.IsDir() {
			if path != root && (strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules" || name == "vendor" || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		dir := filepath.Dir(path)
		if !strings.HasSuffix(name, ".weft") || seen[dir] {
			return nil
		}
		seen[dir] = true
		owner, err := compiler.PackageDir(dir)
		if err != nil {
			return err
		}
		if owner != dir && seen[owner] {
			return nil // another file of the same routes
		}
		seen[owner] = true
		pkg := done[owner]
		if pkg == nil {
			if pkg, err = analyze(owner, read); err != nil {
				return err
			}
			if done != nil {
				done[owner] = pkg
			}
		}
		return do(pkg)
	})
}

type documentParams struct {
	TextDocument struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"textDocument"`
	Position       position `json:"position"`
	ContentChanges []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
}

func (s *server) handle(m message) {
	request := len(m.ID) != 0
	fail := func(code int, text string) {
		if request {
			_ = s.out.send(message{ID: m.ID, Error: &rpcError{code, text}})
		}
	}
	if m.Method == "" {
		return // a reply to one of our requests
	}
	if s.shutdown && request {
		fail(invalidRequest, "the server is shutting down")
		return
	}
	switch m.Method {
	case "initialize":
		_ = s.out.reply(m.ID, map[string]any{
			"serverInfo": map[string]string{"name": "weft", "version": s.version},
			"capabilities": map[string]any{
				"textDocumentSync":           map[string]any{"openClose": true, "change": 1, "save": true},
				"hoverProvider":              true,
				"definitionProvider":         true,
				"documentSymbolProvider":     true,
				"documentFormattingProvider": true,
				"referencesProvider":         true,
				"renameProvider":             map[string]any{"prepareProvider": true},
				"completionProvider":         map[string]any{"triggerCharacters": []string{".", "<"}},
			},
		})
		return
	case "shutdown":
		s.shutdown = true
		_ = s.out.reply(m.ID, nil)
		return
	case "workspace/didChangeWatchedFiles":
		s.changed()
		return
	}
	if !strings.HasPrefix(m.Method, "textDocument/") {
		fail(methodNotFound, "unsupported method "+m.Method)
		return
	}
	var p documentParams
	if err := json.Unmarshal(m.Params, &p); err != nil {
		fail(invalidParams, err.Error())
		return
	}
	path, ok := pathOf(p.TextDocument.URI)
	switch m.Method {
	case "textDocument/references", "textDocument/prepareRename", "textDocument/rename":
		if ok && request && (strings.HasSuffix(path, ".weft") || strings.HasSuffix(path, ".go")) {
			s.askNames(m, path, p.Position)
			return
		}
	case "textDocument/didOpen", "textDocument/didChange", "textDocument/didClose":
		s.edits++
		if strings.HasSuffix(path, ".go") {
			s.changeGo(m.Method, path, p)
		}
	}
	if !ok || !strings.HasSuffix(path, ".weft") {
		if request {
			_ = s.out.reply(m.ID, nil)
		}
		return
	}
	switch m.Method {
	case "textDocument/didOpen":
		s.docs[path] = []byte(p.TextDocument.Text)
		s.dirty[path] = true
	case "textDocument/didChange":
		if n := len(p.ContentChanges); n != 0 {
			s.docs[path] = []byte(p.ContentChanges[n-1].Text)
			s.dirty[path] = true
		}
	case "textDocument/didSave":
		s.changed()
	case "textDocument/didClose":
		delete(s.docs, path)
		s.dirty[path] = true
	case "textDocument/hover", "textDocument/definition", "textDocument/documentSymbol", "textDocument/completion", "textDocument/formatting":
		_ = s.out.reply(m.ID, s.answer(m.Method, path, p.Position))
	default:
		fail(methodNotFound, "unsupported method "+m.Method)
	}
}

// changed runs after a save: packages may import what was saved.
func (s *server) changed() {
	for path := range s.docs {
		s.dirty[path] = true
	}
	for dir := range s.exports {
		s.stale[dir] = true
	}
}

func (s *server) answer(method, path string, at position) (result any) {
	// One bad answer must not end the editor's session.
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(s.log, "weft lsp: %s failed: %v\n%s", method, r, debug.Stack())
			result = nil
			if crash != nil {
				crash(r)
			}
		}
	}()
	if method == "textDocument/formatting" {
		return s.format(path)
	}
	if len(s.dirty) != 0 {
		s.refresh()
	}
	c := s.packages[s.owner[path]]
	if c == nil || c.texts[path] == nil {
		return nil
	}
	t := c.texts[path]
	offset := t.offset(at)
	switch method {
	case "textDocument/documentSymbol":
		return c.symbols(path)
	case "textDocument/completion":
		return map[string]any{"isIncomplete": false, "items": s.complete(c, path, offset)}
	}
	if c.info == nil {
		return nil // still loading
	}
	if method == "textDocument/definition" {
		if l := c.definition(path, offset, s.read); l != nil {
			return l
		}
		return nil
	}
	if text := c.hover(path, offset); text != "" {
		start, end := t.word(offset)
		return map[string]any{
			"contents": map[string]string{"kind": "markdown", "value": "```go\n" + text + "\n```"},
			"range":    t.span(start, end),
		}
	}
	return nil
}

func (s *server) complete(c *checked, path string, offset int) []completionItem {
	items := []completionItem{}
	t := c.texts[path]
	if tag, ok := tagAt(t.src, offset); ok {
		start := tag.at
		if tag.attr {
			start = offset
			for start > 0 && (wordByte(t.src[start-1]) || t.src[start-1] == ':' || t.src[start-1] == '-') {
				start--
			}
		}
		return c.tagCompletions(path, tag, offset, t.span(start, offset))
	}
	if c.types == nil {
		return items
	}
	start, end := t.word(offset)
	src, dot := repair(t.src, start, end)
	read := func(p string) ([]byte, error) {
		if p == path {
			return []byte(src), nil
		}
		return s.read(p)
	}
	pkg, err := compiler.AnalyzePackage(filepath.Dir(path), read)
	if err != nil {
		return items
	}
	repaired := check(pkg, read, maps.Clone(s.good), s.exports[c.Dir])
	if repaired.info == nil || repaired.broken[path] {
		return items
	}
	if dot >= 0 {
		return append(items, repaired.members(path, dot)...)
	}
	return append(items, repaired.names(path, start)...)
}

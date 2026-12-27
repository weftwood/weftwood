package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"runtime/debug"
	"strings"
)

// nameRequest is a request to find or rename a name. These look at the whole
// module, so they run beside the server, one at a time. Typing does not wait.
type nameRequest struct {
	id       json.RawMessage
	method   string
	path     string
	at       position
	name     string // the new one
	declared bool   // include the declaration
	docs     map[string][]byte
	edits    int // the server's count at this time
}

type nameResult struct {
	id     json.RawMessage
	edits  int
	result any
	err    error
}

const (
	requestFailed   = -32803
	contentModified = -32801
)

func (s *server) changeGo(method, path string, p documentParams) {
	switch n := len(p.ContentChanges); {
	case method == "textDocument/didOpen":
		s.goDocs[path] = []byte(p.TextDocument.Text)
	case method == "textDocument/didClose":
		delete(s.goDocs, path)
	case n != 0:
		s.goDocs[path] = []byte(p.ContentChanges[n-1].Text)
	}
}

// askNames passes a request on, with the text of the open files as it is now.
func (s *server) askNames(m message, path string, at position) {
	var p struct {
		NewName string `json:"newName"`
		Context struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	_ = json.Unmarshal(m.Params, &p)
	docs := maps.Clone(s.docs)
	maps.Copy(docs, s.goDocs)
	r := nameRequest{m.ID, m.Method, path, at, p.NewName, p.Context.IncludeDeclaration, docs, s.edits}
	if s.names == nil {
		s.names = make(chan nameRequest, 100)
		go func() {
			modules := make(map[string]*module)
			for r := range s.names {
				result, err := s.answerNames(modules, r)
				s.named <- nameResult{r.id, r.edits, result, err}
			}
		}()
	}
	s.names <- r
}

// replyNames answers, unless the text changed and positions are no longer right.
func (s *server) replyNames(r nameResult) {
	switch {
	case r.edits != s.edits:
		_ = s.out.send(message{ID: r.id, Error: &rpcError{contentModified, "the text changed; try again"}})
	case r.err != nil:
		_ = s.out.send(message{ID: r.id, Error: &rpcError{requestFailed, r.err.Error()}})
	default:
		_ = s.out.reply(r.id, r.result)
	}
}

func (s *server) answerNames(modules map[string]*module, r nameRequest) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			fmt.Fprintf(s.log, "weft lsp: %s failed: %v\n%s", r.method, p, debug.Stack())
			result, err = nil, errors.New("weft lsp failed; its log says more")
			clear(modules)
			if crash != nil {
				crash(p)
			}
		}
	}()
	root := moduleRoot(filepath.Dir(r.path))
	if root == "" {
		return nil, errors.New("this file is not in a Go module")
	}
	m := modules[root]
	if m == nil {
		m = newModule(root)
		modules[root] = m
	}
	err = m.load(func(path string) ([]byte, error) {
		if src, ok := r.docs[path]; ok {
			return src, nil
		}
		return nil, errNotOpen
	}, r.path)
	if err != nil {
		return nil, err
	}
	return m.answer(r)
}

func (m *module) answer(r nameRequest) (any, error) {
	src, err := m.current(r.path)
	if err != nil {
		return nil, err
	}
	doc := newText(string(src))
	offset := doc.offset(r.at)
	if r.method == "textDocument/rename" {
		edits, err := m.rename(r.path, offset, strings.TrimSpace(r.name))
		if err != nil {
			return nil, err
		}
		changes := make(map[string][]textEdit)
		for path, list := range edits {
			src, err := m.current(path)
			if err != nil {
				return nil, err
			}
			t := newText(string(src))
			for _, e := range list {
				changes[uriOf(path)] = append(changes[uriOf(path)], textEdit{t.span(e.start, e.end), e.text})
			}
		}
		return map[string]any{"changes": changes}, nil
	}
	t, err := m.find(r.path, offset)
	if r.method == "textDocument/prepareRename" {
		if err == nil && t != nil {
			err = m.refusal(t)
		}
		if err != nil || t == nil {
			return nil, err
		}
		start, end := doc.word(offset)
		return map[string]any{"range": doc.span(start, end), "placeholder": t.name}, nil
	}
	if err != nil || t == nil {
		return nil, nil // there is nothing to show
	}
	list := []location{}
	for _, u := range m.uses(t).list {
		if u.file == t.file && t.id != nil && u.at == t.at && !r.declared {
			continue
		}
		length := len(t.name)
		if u.props {
			length += len("Props")
		}
		list = append(list, location{uriOf(u.file.path), u.file.lines().span(u.at, u.at+length)})
	}
	return list, nil
}

// Package render holds the small set of helpers that compiled Weftwood
// components use to write HTML. Until the compiler exists, components are
// hand-written Go functions that call these helpers.
package render

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"strconv"
	"strings"
)

// Activation says when the browser runtime activates an island.
type Activation string

// ABIVersion is the marker version emitted by the render helpers.
const ABIVersion = "0"

const (
	OnLoad        Activation = "load"        // as soon as the runtime starts (default)
	OnIdle        Activation = "idle"        // when the browser is idle
	OnVisible     Activation = "visible"     // when scrolled into view
	OnInteraction Activation = "interaction" // on first supported interaction
)

// Text writes s with HTML escaping for text and quoted attribute contexts.
func Text(w io.Writer, s string) error { return escape(w, s, &textEscapes) }

type escapes [256]string

var (
	// The same as html.EscapeString.
	textEscapes = escapes{'&': "&amp;", '<': "&lt;", '>': "&gt;", '"': "&#34;", '\'': "&#39;"}
	// The HTML parser would turn CR into LF, and drop or replace NUL.
	islandEscapes = escapes{'&': "&amp;", '<': "&lt;", '>': "&gt;", '"': "&#34;", '\'': "&#39;", '\r': "&#13;", 0: "\uFFFD"}
)

// escape writes s with the bytes that e lists replaced.
func escape(w io.Writer, s string, e *escapes) error {
	start := 0
	for i := 0; i < len(s); i++ {
		if r := e[s[i]]; r != "" {
			if _, err := io.WriteString(w, s[start:i]); err != nil {
				return err
			}
			if _, err := io.WriteString(w, r); err != nil {
				return err
			}
			start = i + 1
		}
	}
	_, err := io.WriteString(w, s[start:])
	return err
}

func writeInt(w io.Writer, n int64) error {
	if b, ok := w.(*bytes.Buffer); ok {
		b.Write(strconv.AppendInt(b.AvailableBuffer(), n, 10))
		return nil
	}
	_, err := io.WriteString(w, strconv.FormatInt(n, 10))
	return err
}

// IslandOpen writes the opening tag of an island root element.
//
// tag is a real element (div, section, tbody, li, ...) so islands never change
// the HTML content model. state is the island's public wire data: pass a
// dedicated struct holding only fields the browser may see, never a database
// model. It is JSON-encoded and attribute-escaped.
func IslandOpen(w io.Writer, tag, name string, on Activation, state any) error {
	if !validName(tag) {
		return fmt.Errorf("render: invalid island tag %q", tag)
	}
	a, err := newIslandAttrs(name, on, state, "")
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, "<"+tag); err != nil {
		return err
	}
	if err := a.write(w); err != nil {
		return err
	}
	_, err = io.WriteString(w, ">")
	return err
}

// IslandAttrs writes the markers inside an opening tag with app-owned
// attributes. module is either empty or a URL from the app's asset manifest.
func IslandAttrs(w io.Writer, name string, on Activation, state any, module string) error {
	a, err := newIslandAttrs(name, on, state, module)
	if err != nil {
		return err
	}
	return a.write(w)
}

type islandAttrs struct {
	name, on, module string
	state            wireJSON // empty to write none
}

func newIslandAttrs(name string, on Activation, state any, module string) (islandAttrs, error) {
	if !validName(name) {
		return islandAttrs{}, fmt.Errorf("render: invalid island name %q", name)
	}
	b, encoded := state.(wireJSON)
	if !encoded {
		var err error
		if b, err = json.Marshal(state); err != nil {
			return islandAttrs{}, fmt.Errorf("render: island %s state: %w", name, err)
		}
	}
	return islandAttrs{name, string(cmp.Or(on, OnLoad)), module, b}, nil
}

func (a islandAttrs) write(w io.Writer) error {
	out := errWriter{w: w}
	out.text(` data-island="`)
	out.text(a.name)
	out.text(`" data-on="`)
	out.text(html.EscapeString(a.on))
	if len(a.state) > 0 {
		out.text(`" data-state='`)
		if out.err == nil {
			out.err = writeState(w, a.state)
		}
		out.text(`' data-weft="` + ABIVersion + `"`)
	} else {
		out.text(`" data-weft="` + ABIVersion + `"`)
	}
	if a.module != "" {
		out.text(` data-module="`)
		out.text(html.EscapeString(a.module))
		out.text(`"`)
	}
	return out.err
}

// errWriter writes until the first error.
type errWriter struct {
	w   io.Writer
	err error
}

func (e *errWriter) text(s string) {
	if e.err == nil {
		_, e.err = io.WriteString(e.w, s)
	}
}

// writeState writes encoded state for an attribute in single quotes. It has no
// <, > or &, and its many " need no escape there.
func writeState(w io.Writer, state []byte) error {
	for {
		i := bytes.IndexByte(state, '\'')
		if i < 0 {
			_, err := w.Write(state)
			return err
		}
		if _, err := w.Write(state[:i]); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "&#39;"); err != nil {
			return err
		}
		state = state[i+1:]
	}
}

// IslandClose writes the closing tag matching IslandOpen.
func IslandClose(w io.Writer, tag string) error {
	_, err := io.WriteString(w, "</"+tag+">")
	return err
}

func validName(s string) bool {
	if s == "" {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) < 0
}

// Package render holds the small set of helpers that compiled Weftwood
// components use to write HTML. Until the compiler exists, components are
// hand-written Go functions that call these helpers.
package render

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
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
func Text(w io.Writer, s string) error {
	_, err := io.WriteString(w, html.EscapeString(s))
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
	attrs, err := islandAttrs(name, on, state, "")
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, "<"+tag+attrs+">")
	return err
}

// IslandAttrs writes the markers inside an opening tag with app-owned
// attributes. module is either empty or a URL from the app's asset manifest.
func IslandAttrs(w io.Writer, name string, on Activation, state any, module string) error {
	attrs, err := islandAttrs(name, on, state, module)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, attrs)
	return err
}

func islandAttrs(name string, on Activation, state any, module string) (string, error) {
	if !validName(name) {
		return "", fmt.Errorf("render: invalid island name %q", name)
	}
	if on == "" {
		on = OnLoad
	}
	b, err := json.Marshal(state)
	if err != nil {
		return "", fmt.Errorf("render: island %s state: %w", name, err)
	}
	var moduleAttr string
	if module != "" {
		moduleAttr = ` data-module="` + html.EscapeString(module) + `"`
	}
	return fmt.Sprintf(` data-island="%s" data-on="%s" data-state="%s" data-weft="%s"%s`,
		name, html.EscapeString(string(on)), html.EscapeString(string(b)), ABIVersion, moduleAttr), nil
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

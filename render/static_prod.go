//go:build !weftdev

package render

import "io"

// WriteStatic writes a compiled static HTML chunk. Production builds inline
// this directly to io.WriteString and never consult development overrides.
func WriteStatic(w io.Writer, _ string, _ int, literal string) error {
	_, err := io.WriteString(w, literal)
	return err
}

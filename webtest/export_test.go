package webtest

import (
	"testing"
	"time"

	"github.com/dop251/goja"
)

// Eval runs code on the page and returns its result as a string.
func (p *Page) Eval(code string) string {
	p.b.t.Helper()
	var v goja.Value
	err := p.b.win.run(func() (err error) { v, err = p.b.win.vm.RunString(code); return err })
	if err != nil {
		p.b.t.Fatal(err)
	}
	return v.String()
}

// SkipFormReport lets a test press the button of a form that a browser does
// not send.
func (p *Page) SkipFormReport() { p.b.quietForms = true }

// SetPatience changes how long this package waits, until the test ends.
func SetPatience(t *testing.T, d time.Duration) {
	old := patience
	patience = d
	t.Cleanup(func() { patience = old })
}

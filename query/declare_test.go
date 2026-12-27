package query

import (
	"strings"
	"testing"
)

var (
	a, b = NewCommand("DELETE FROM a"), NewCommand("DELETE FROM b")
	_    = NewCommand("DELETE FROM c")
	_    = New[int]("SELECT 1")
	e    = New[string]("SELECT 'e'")
)

func TestDeclare(t *testing.T) {
	_, _, _ = a, b, e
	n := len(declared)
	here := 0
	for _, d := range declared {
		if strings.HasPrefix(d.at, "query/declare_test.go:") {
			here++
		}
	}
	if here != 5 {
		t.Errorf("%d declarations in this file, want 5", here)
	}
	// A declaration that runs again does not take more memory.
	for range 3 {
		New[int]("SELECT 2")
		NewCommand("DELETE FROM d")
	}
	if len(declared) != n+2 {
		t.Errorf("%d declarations, want %d", len(declared), n+2)
	}
}

//go:build !windows

package execgroup

// Own does nothing here. See the one for Windows.
func Own() error { return nil }

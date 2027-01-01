//go:build race

package webtest

import "time"

// The race detector makes the page's JavaScript more than ten times slower.
func init() { patience = time.Minute }

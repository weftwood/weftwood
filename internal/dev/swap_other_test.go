//go:build !unix

package dev

import "testing"

func checkProcessGroup(t *testing.T, pid int) {}

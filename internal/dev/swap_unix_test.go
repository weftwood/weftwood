//go:build unix

package dev

import (
	"errors"
	"syscall"
	"testing"
)

func checkProcessGroup(t *testing.T, pid int) {
	t.Helper()
	if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("child %d still has a process group: %v", pid, err)
	}
}

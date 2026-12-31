//go:build unix

package dev

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func checkReaped(t *testing.T, p *os.Process) {
	t.Helper()
	if err := p.Signal(os.Kill); !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("child %d was not reaped: %v", p.Pid, err)
	}
	if err := syscall.Kill(-p.Pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Errorf("child %d still has a process group: %v", p.Pid, err)
	}
}

func ownGroup(*exec.Cmd) {}

func askToStop(p *os.Process) error { return p.Signal(syscall.SIGTERM) }

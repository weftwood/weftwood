package dev

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// checkReaped relies on Wait closing the handle of the process, which it does
// after the process has ended. Signal then returns EINVAL, not ErrProcessDone.
func checkReaped(t *testing.T, p *os.Process) {
	t.Helper()
	if err := p.Signal(os.Kill); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("child %d was not reaped: %v", p.Pid, err)
	}
}

// ownGroup lets askToStop reach cmd and not the test.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// askToStop presses Ctrl-Break, as Windows has no SIGTERM. Go reports it as
// os.Interrupt, like Ctrl-C, which cannot be sent to a single group.
func askToStop(p *os.Process) error {
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(p.Pid))
}

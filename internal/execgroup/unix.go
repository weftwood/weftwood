//go:build unix

package execgroup

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func Set(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func Terminate(p *os.Process) error { return signal(p, syscall.SIGTERM) }
func Kill(p *os.Process) error      { return signal(p, syscall.SIGKILL) }

func signal(p *os.Process, sig syscall.Signal) error {
	err := syscall.Kill(-p.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return os.ErrProcessDone
	}
	return err
}

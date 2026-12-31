//go:build !unix && !windows

package execgroup

import (
	"os"
	"os/exec"
)

func Set(*exec.Cmd) {}

func Terminate(p *os.Process) error { return p.Kill() }
func Kill(p *os.Process) error      { return p.Kill() }

// Package execgroup starts tools and makes cancellation cover their subprocesses.
package execgroup

import (
	"context"
	"os/exec"
	"time"
)

func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	Set(cmd)
	cmd.Cancel = func() error { return Kill(cmd.Process) }
	cmd.WaitDelay = time.Second
	return cmd
}

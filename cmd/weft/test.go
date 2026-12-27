package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/weftwood/weftwood/internal/appbuild"
)

// runTest builds the app in the current directory and then runs go test, so
// that the tests see the scripts and styles of the current source.
func runTest(args []string, stdout, stderr io.Writer) int {
	if status := appbuild.Run(nil, stderr); status != 0 {
		return status
	}
	if len(args) == 0 {
		args = []string{"./..."}
	}
	cmd := exec.Command("go", append([]string{"test"}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, stdout, stderr
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return max(exit.ExitCode(), 1)
	}
	if err != nil {
		fmt.Fprintln(stderr, "weft test:", err)
		return 1
	}
	return 0
}

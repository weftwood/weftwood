//go:build windows

package execgroup

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The test runs itself as the owner, which starts a child and is then killed.
func TestOwn(t *testing.T) {
	const key = "WEFT_TEST_OWN"
	again := func(role string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestOwn$")
		cmd.Env = append(os.Environ(), key+"="+role)
		return cmd
	}
	switch os.Getenv(key) {
	case "owner":
		if err := Own(); err != nil {
			fmt.Println("Own:", err)
			return
		}
		child := again("child")
		Set(child)
		if err := child.Start(); err != nil {
			fmt.Println("start:", err)
			return
		}
		fmt.Println(child.Process.Pid)
		time.Sleep(time.Minute)
		return
	case "child":
		time.Sleep(time.Minute)
		return
	}

	owner := again("owner")
	stdout, err := owner.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer owner.Wait()
	defer owner.Process.Kill()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	pid, convErr := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || convErr != nil {
		t.Fatalf("the owner printed %q, %v", line, err)
	}
	// The open handle keeps the number of the child from being used again.
	child, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(child)
	if state, err := windows.WaitForSingleObject(child, 200); state != uint32(windows.WAIT_TIMEOUT) {
		t.Fatalf("the child does not run: %d, %v", state, err)
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if state, err := windows.WaitForSingleObject(child, 5000); state != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(child, 1)
		t.Fatalf("the child still runs: %d, %v", state, err)
	}
}

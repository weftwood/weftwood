//go:build windows

package execgroup

import (
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A variable of the package, because its address is passed as a number and a
// variable on the stack can move.
var killOnClose = windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
	BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
}

// Own makes Windows end every program that this process starts from now on, and
// what those start, when this process ends for any reason. After an error,
// nothing has changed.
func Own() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&killOnClose)), uint32(unsafe.Sizeof(killOnClose)))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, windows.CurrentProcess())
	}
	if err != nil {
		windows.CloseHandle(job)
		return err
	}
	// The handle stays open on purpose. Windows closes it when this process ends,
	// and that ends the others.
	return nil
}

// Set gives cmd its own process group, so that Ctrl-C only reaches this process,
// which then stops cmd.
func Set(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

func Terminate(p *os.Process) error { return p.Kill() }
func Kill(p *os.Process) error      { return p.Kill() }

package nodewebsite

import (
	"os/exec"
	"runtime"
	"syscall"
)

func superviseMaster(command *exec.Cmd) func() {
	// Linux ties Pdeathsig to the creating thread. Keep it alive from
	// Start through Wait so retiring a Go thread cannot stop a live site.
	// TERM lets the foreground master stop its workers and release listeners.
	runtime.LockOSThread()
	command.SysProcAttr.Pdeathsig = syscall.SIGTERM
	return runtime.UnlockOSThread
}

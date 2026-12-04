package nodewebsite

import "os/exec"

func isolateProcess(_ *exec.Cmd) {
	// Windows has no POSIX process group; managed node websites run on Linux.
}

func killProcess(command *exec.Cmd) error { return command.Process.Kill() }

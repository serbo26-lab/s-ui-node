package nodewebsite

import "os/exec"

func isolateProcess(_ *exec.Cmd) {}

func killProcess(command *exec.Cmd) error { return command.Process.Kill() }

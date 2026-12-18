//go:build !linux

package nodewebsite

import "os/exec"

func superviseMaster(_ *exec.Cmd) func() { return func() {} }

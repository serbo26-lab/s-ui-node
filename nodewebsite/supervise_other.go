//go:build !linux

package nodewebsite

import "os/exec"

func superviseMaster(_ *exec.Cmd) func() {
	return func() {
		// Only the Linux parent-death signal requires a pinned OS thread.
	}
}

//go:build !windows

package convert

import (
	"os/exec"
	"syscall"
)

// ownGroup puts the converter in a process group of its own, so that stopping
// it stops the processes it started as well.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

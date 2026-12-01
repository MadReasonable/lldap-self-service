//go:build unix

package command

import (
	"os/exec"
	"syscall"
)

// killGroupOnCancel runs cmd in a process group of its own, and kills the
// group, not only cmd, at its timeout: a script killed alone would leave
// the programs it started running, holding its output open.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}

//go:build !unix

package command

import "os/exec"

// killGroupOnCancel leaves exec's own cancel, which kills only cmd, on
// systems without Unix process groups.
func killGroupOnCancel(*exec.Cmd) {}

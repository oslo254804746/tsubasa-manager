//go:build !windows

package process

import "os/exec"

func assignProcessToJob(_ *exec.Cmd) {}

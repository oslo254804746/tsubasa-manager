//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

func openBrowser(url string) {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Start()
}

func defaultOpenBrowser() bool { return false }

package main

import (
	"os/exec"
	"syscall"
)

// hideServerWindow keeps the server's console off the screen.
func hideServerWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

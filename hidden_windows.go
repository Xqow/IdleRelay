package main

import (
	"os/exec"
	"syscall"
)

// hidden keeps a black window from flashing up.
func hidden(c *exec.Cmd) *exec.Cmd {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return c
}

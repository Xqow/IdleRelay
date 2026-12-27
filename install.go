package main

// Installing: the program copies itself to where programs of one user belong and tells the system about it, so it is found and removed
// like any other. On its first start, without administrator rights, and nothing for other users of the computer.

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"
)

// self is where this program was started from. Asked once: an update moves the file while it runs.
var self, _ = os.Executable()

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closed := out.Close(); err == nil {
		err = closed
	}
	return err
}

// versionOf asks a program which version it is. Empty when it does not start.
func versionOf(program string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // a virus scanner looks at a new file first
	defer cancel()
	out, err := exec.CommandContext(ctx, program, "-version").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// forwardToInstalled: somebody opened the download again, and the installed program is as new or newer. That one is what they mean.
func forwardToInstalled(args []string) bool {
	program := installedProgram()
	if program == "" || isInstalled() || !released(version) {
		return false
	}
	installed := versionOf(program)
	if !released(installed) || newer(version, installed) {
		return false
	}
	letOthersComeForward()
	return launch(program, args) == nil
}

// installItself: a download that is opened installs itself and hands over to the installed program, without asking.
// When that does not work it runs from where it is, and the page offers the button.
func installItself(args []string) bool {
	if !released(version) || isInstalled() {
		return false
	}
	if other := installedProgram(); other != "" && newer(versionOf(other), version) {
		return false
	}
	program, err := install()
	if err != nil {
		log.Print(err)
		return false
	}
	letOthersComeForward()
	return launch(program, args) == nil
}

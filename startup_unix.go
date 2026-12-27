//go:build !windows

package main

// Starting together with the computer, in the way each system has for one user. No administrator rights, nothing for other users.

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func startupFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library/LaunchAgents/net.xfirebox.idle-relay.plist")
	case "linux":
		base, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		return filepath.Join(base, "autostart/idle-relay.desktop")
	}
	return ""
}

// startsWithComputer is nil when this system has no way we know.
func startsWithComputer() *bool {
	on := false
	file := startupFile()
	if file == "" {
		return nil
	}
	_, err := os.Stat(file)
	on = err == nil
	return &on
}

func startWithComputer(on bool) error {
	program := self
	failed := errors.New("This did not work on your system.")
	file := startupFile()
	if file == "" {
		return failed
	}
	if !on {
		return os.Remove(file)
	}
	entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=IdleRelay\nExec=%s -background\n", quoted(program))
	if runtime.GOOS == "darwin" {
		entry = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>net.xfirebox.idle-relay</string><key>ProgramArguments</key><array><string>` + html.EscapeString(program) + `</string><string>-background</string></array><key>RunAtLoad</key><true/></dict></plist>
`
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(entry), 0o644)
}

// quoted is a path as an entry of a Linux desktop wants it.
func quoted(path string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`, "%", "%%").Replace(path) + `"`
}

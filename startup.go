package main

// Starting together with the computer, in the way each system has for one user. No administrator rights, nothing for other users.

import (
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const runKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func startupFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library/LaunchAgents/net.xfirebox.afk-relay.plist")
	case "linux":
		base, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		return filepath.Join(base, "autostart/afk-relay.desktop")
	}
	return ""
}

// startsWithComputer is nil when this system has no way we know.
func startsWithComputer() *bool {
	on := false
	if runtime.GOOS == "windows" {
		on = hidden(exec.Command("reg", "query", runKey, "/v", "AfkRelay")).Run() == nil
		return &on
	}
	file := startupFile()
	if file == "" {
		return nil
	}
	_, err := os.Stat(file)
	on = err == nil
	return &on
}

func startWithComputer(on bool) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	failed := errors.New("This did not work on your system.")
	if runtime.GOOS == "windows" {
		command := exec.Command("reg", "delete", runKey, "/v", "AfkRelay", "/f")
		if on {
			command = exec.Command("reg", "add", runKey, "/v", "AfkRelay", "/t", "REG_SZ", "/d", `"`+program+`" -background`, "/f")
		}
		if hidden(command).Run() != nil {
			return failed
		}
		return nil
	}
	file := startupFile()
	if file == "" {
		return failed
	}
	if !on {
		return os.Remove(file)
	}
	entry := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=AfkRelay\nExec=\"%s\" -background\n", strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`, "%", "%%").Replace(program))
	if runtime.GOOS == "darwin" {
		entry = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict><key>Label</key><string>net.xfirebox.afk-relay</string><key>ProgramArguments</key><array><string>` + html.EscapeString(program) + `</string><string>-background</string></array><key>RunAtLoad</key><true/></dict></plist>
`
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(entry), 0o644)
}

package main

// Installed on Linux: in ~/.local/bin, with an entry in the menu of the desktop.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// places are the program, the entry in the menu and its icon.
func places() (program, entry, icon string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", ""
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(home, ".local/share")
	}
	return filepath.Join(home, ".local/bin/idle-relay"), filepath.Join(data, "applications/idle-relay.desktop"), filepath.Join(data, "icons/idle-relay.svg")
}

func installedProgram() string {
	program, _, _ := places()
	if _, err := os.Stat(program); err != nil {
		return ""
	}
	return program
}

func isInstalled() bool {
	program, _, _ := places()
	return sameFile(self, program)
}

func appPath() string { return self }

func install() (string, error) {
	failed := errors.New("This did not work on your system.")
	program, entry, icon := places()
	if program == "" {
		return "", failed
	}
	for _, file := range []string{program, entry, icon} {
		if os.MkdirAll(filepath.Dir(file), 0o755) != nil {
			return "", failed
		}
	}
	if !sameFile(self, program) {
		if copyFile(self, hidden(program, "new"), 0o755) != nil || swap(hidden(program, "new"), program) != nil {
			return "", failed
		}
	}
	picture, _ := assets.ReadFile("assets/icon.svg")
	text := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=IdleRelay\nComment=Your IdleClient accounts join from this internet connection\nExec=%s\nIcon=%s\nTerminal=false\nCategories=Network;\n", quoted(program), icon)
	if os.WriteFile(icon, picture, 0o644) != nil || os.WriteFile(entry, []byte(text), 0o644) != nil {
		return "", failed
	}
	return program, nil
}

func keepRegistered() {}

func removeInstalled() {
	if !isInstalled() {
		return
	}
	program, entry, icon := places()
	for _, file := range []string{entry, icon, program} {
		os.Remove(file)
	}
}

func confirmUninstall() bool { return true } // only -uninstall gets here, and that was typed

// launch puts another program in the place of this one: the same process, so whatever watches it goes on watching.
func launch(program string, args []string) error {
	return syscall.Exec(program, append([]string{program}, args...), os.Environ())
}

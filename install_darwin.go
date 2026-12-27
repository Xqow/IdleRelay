package main

// Installed on a Mac: the app is in Applications, where Launchpad and Spotlight find it.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func applications() []string {
	home, _ := os.UserHomeDir()
	return []string{"/Applications", filepath.Join(home, "Applications")}
}

// bundle is the .app around a program, or empty.
func bundle(program string) string {
	app := filepath.Dir(filepath.Dir(filepath.Dir(program)))
	if strings.HasSuffix(app, ".app") {
		return app
	}
	return ""
}

func programIn(app string) string { return filepath.Join(app, "Contents/MacOS/IdleRelay") }

func installedProgram() string {
	for _, folder := range applications() {
		program := programIn(filepath.Join(folder, "IdleRelay.app"))
		if _, err := os.Stat(program); err == nil {
			return program
		}
	}
	return ""
}

func isInstalled() bool {
	app := bundle(self)
	for _, folder := range applications() {
		if app != "" && strings.HasPrefix(app, folder+"/") {
			return true
		}
	}
	return false
}

func appPath() string {
	if app := bundle(self); app != "" {
		return app
	}
	return self
}

func install() (string, error) {
	failed := errors.New("This did not work. Drag IdleRelay into Applications yourself.")
	from := bundle(self)
	if from == "" {
		return "", failed
	}
	for _, folder := range applications() {
		os.MkdirAll(folder, 0o755)
		app := filepath.Join(folder, "IdleRelay.app")
		fresh := hidden(app, "new")
		os.RemoveAll(fresh)
		if exec.Command("/usr/bin/ditto", "--noqtn", from, fresh).Run() == nil && swap(fresh, app) == nil {
			return programIn(app), nil
		}
		os.RemoveAll(fresh)
	}
	return "", failed
}

func keepRegistered() {}

func removeInstalled() {
	if isInstalled() {
		os.RemoveAll(bundle(self))
	}
}

func confirmUninstall() bool { return true } // only the window and -uninstall get here

// launch opens the app around the program, as a new one, because this one is about to end.
func launch(program string, args []string) error {
	return exec.Command("/usr/bin/open", append([]string{"-n", bundle(program), "--args"}, args...)...).Run()
}

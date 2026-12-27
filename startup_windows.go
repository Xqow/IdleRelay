package main

// Starting together with Windows: one line in the registry of this user, which the Task Manager shows and can turn off too.

import (
	"errors"
	"os"

	"golang.org/x/sys/windows/registry"
)

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func startsWithComputer() *bool {
	on := false
	if key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE); err == nil {
		defer key.Close()
		_, _, err = key.GetStringValue("IdleRelay")
		on = err == nil
	}
	return &on
}

func startWithComputer(on bool) error {
	failed := errors.New("Windows did not allow this.")
	program, err := os.Executable()
	if err != nil {
		return failed
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return failed
	}
	defer key.Close()
	if on {
		err = key.SetStringValue("IdleRelay", `"`+program+`" -background`)
	} else {
		err = key.DeleteValue("IdleRelay")
	}
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return failed
	}
	return nil
}

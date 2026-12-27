package main

// Installed on Windows: in %LocalAppData%\Programs\IdleRelay, with an entry in the Start menu and one under Settings, Apps.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\IdleRelay`

func installFolder() string {
	base, err := os.UserCacheDir() // %LocalAppData%
	if err != nil {
		return ""
	}
	return filepath.Join(base, "Programs", "IdleRelay")
}

func shortcutFile() string {
	base, err := os.UserConfigDir() // %AppData%
	if err != nil {
		return ""
	}
	return filepath.Join(base, `Microsoft\Windows\Start Menu\Programs\IdleRelay.lnk`)
}

// installedProgram is empty when nothing is installed.
func installedProgram() string {
	program := filepath.Join(installFolder(), "IdleRelay.exe")
	if _, err := os.Stat(program); err != nil {
		return ""
	}
	return program
}

func isInstalled() bool { return sameFile(self, filepath.Join(installFolder(), "IdleRelay.exe")) }

// appPath is what an update replaces, and what the window shows as the place of the program.
func appPath() string { return self }

func install() (string, error) {
	failed := errors.New("Windows did not allow this.")
	folder := installFolder()
	if folder == "" || os.MkdirAll(folder, 0o755) != nil {
		return "", failed
	}
	program := filepath.Join(folder, "IdleRelay.exe")
	if !sameFile(self, program) {
		if copyFile(self, hidden(program, "new"), 0o755) != nil || swap(hidden(program, "new"), program) != nil {
			return "", failed
		}
	}
	if err := shortcut(shortcutFile(), program); err != nil {
		return "", errors.New("The entry in the Start menu could not be made.")
	}
	if register(program) != nil {
		return "", failed
	}
	return program, nil
}

// register writes what Settings, Apps shows. Again at every start of the installed program, for the version after an update.
func register(program string) error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	for name, value := range map[string]string{"DisplayName": "IdleRelay", "DisplayVersion": version, "Publisher": "IdleClient", "DisplayIcon": program,
		"InstallLocation": filepath.Dir(program), "UninstallString": `"` + program + `" -uninstall`, "URLInfoAbout": "https://github.com/Xqow/IdleRelay"} {
		if err := key.SetStringValue(name, value); err != nil {
			return err
		}
	}
	size := uint32(0)
	if info, err := os.Stat(program); err == nil {
		size = uint32(info.Size() / 1024)
	}
	key.SetDWordValue("EstimatedSize", size)
	key.SetDWordValue("NoModify", 1)
	return key.SetDWordValue("NoRepair", 1)
}

func keepRegistered() {
	if isInstalled() {
		register(self)
	}
}

// removeInstalled takes away everything install made. The program itself can only go once it has ended, so a hidden prompt waits for that.
func removeInstalled() {
	os.Remove(shortcutFile())
	registry.DeleteKey(registry.CURRENT_USER, uninstallKey)
	web, _ := webFolder()
	line := `cmd /c ping -n 4 127.0.0.1 >nul & rmdir /s /q "` + installFolder() + `" & rmdir /s /q "` + web + `"`
	command := exec.Command("cmd")
	command.SysProcAttr = &syscall.SysProcAttr{CmdLine: line, HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	command.Dir = os.TempDir() // a folder in use cannot be removed
	command.Start()
}

var (
	ole32          = windows.NewLazySystemDLL("ole32")
	createInstance = ole32.NewProc("CoCreateInstance")
)

// shortcut makes a .lnk file, with the object of Windows for that.
func shortcut(file, program string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	shellLink := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	linkInterface := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	fileInterface := windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	// The numbers are the places of the functions in IShellLinkW and IPersistFile.
	call := func(object unsafe.Pointer, which uintptr, a ...uintptr) error {
		table := *(*unsafe.Pointer)(object)
		r, _, _ := syscall.SyscallN(*(*uintptr)(unsafe.Add(table, which*unsafe.Sizeof(uintptr(0)))), append([]uintptr{uintptr(object)}, a...)...)
		if int32(r) < 0 {
			return syscall.Errno(r)
		}
		return nil
	}
	var link, saved unsafe.Pointer
	if r, _, _ := createInstance.Call(uintptr(unsafe.Pointer(&shellLink)), 0, 1, uintptr(unsafe.Pointer(&linkInterface)), uintptr(unsafe.Pointer(&link))); int32(r) < 0 {
		return syscall.Errno(r)
	}
	defer call(link, 2)
	target, folder, name := wide(program), wide(filepath.Dir(program)), wide(file)
	if err := call(link, 20, uintptr(unsafe.Pointer(target))); err != nil {
		return err
	}
	call(link, 9, uintptr(unsafe.Pointer(folder)))
	if err := call(link, 0, uintptr(unsafe.Pointer(&fileInterface)), uintptr(unsafe.Pointer(&saved))); err != nil {
		return err
	}
	defer call(saved, 2)
	return call(saved, 6, uintptr(unsafe.Pointer(name)), 1)
}

// confirmUninstall: Settings, Apps has no question of its own.
func confirmUninstall() bool {
	return ask("Remove IdleRelay from this computer?\n\nAccounts that use this connection leave the game.", 0x24) == 6
}

// launch starts a program as this one ends.
func launch(program string, args []string) error { return exec.Command(program, args...).Start() }

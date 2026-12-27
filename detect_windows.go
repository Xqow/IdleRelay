//go:build windows

package main

import (
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const localDetectSupported = true

// listJavaProcs enumerates running processes with CreateToolhelp32Snapshot (no handles opened
// on any process) and returns only java.exe / javaw.exe PIDs.
func listJavaProcs() []javaProc {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}
	var out []javaProc
	for {
		exe := windows.UTF16ToString(entry.ExeFile[:])
		if strings.EqualFold(exe, "javaw.exe") || strings.EqualFold(exe, "java.exe") {
			var start int64
			if h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID); err == nil {
				var created, exit, kernel, user windows.Filetime
				if windows.GetProcessTimes(h, &created, &exit, &kernel, &user) == nil {
					start = created.Nanoseconds()
				}
				windows.CloseHandle(h)
			}
			out = append(out, javaProc{pid: int32(entry.ProcessID), start: start})
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return out
}

// inspectProcess queries a single process's command line using OpenProcess with only
// PROCESS_QUERY_LIMITED_INFORMATION and NtQueryInformationProcess(ProcessCommandLineInformation).
// Does not use PROCESS_VM_READ, ReadProcessMemory, WMI, PowerShell, or admin rights.
func inspectProcess(pid int32) (procInfo, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return procInfo{}, false
	}
	defer windows.CloseHandle(handle)

	var created, exit, kernel, user windows.Filetime
	var startedAt time.Time
	if windows.GetProcessTimes(handle, &created, &exit, &kernel, &user) == nil {
		startedAt = time.Unix(0, created.Nanoseconds())
	}

	// Ask the kernel directly for the command-line UNICODE_STRING (Windows 8.1+).
	var needed uint32 = 4096
	var buf []byte
	for range 3 {
		if needed > 1<<20 {
			return procInfo{}, false
		}
		buf = make([]byte, needed)
		var ret uint32
		err = windows.NtQueryInformationProcess(
			handle,
			windows.ProcessCommandLineInformation,
			unsafe.Pointer(&buf[0]),
			uint32(len(buf)),
			&ret,
		)
		if err == nil {
			break
		}
		if ret > needed {
			needed = ret + 64
			continue
		}
		clear(buf)
		return procInfo{}, false
	}
	defer clear(buf)
	if err != nil || len(buf) < int(unsafe.Sizeof(windows.NTUnicodeString{})) {
		return procInfo{}, false
	}
	us := (*windows.NTUnicodeString)(unsafe.Pointer(&buf[0]))
	if us.Length == 0 || us.Buffer == nil {
		return procInfo{}, false
	}
	utf16Len := int(us.Length / 2)
	u16 := unsafe.Slice(us.Buffer, utf16Len)
	cmdLine := syscall.UTF16ToString(u16)
	args := splitWindowsCmdLine(cmdLine)
	return procInfo{args: args, startedAt: startedAt}, true
}

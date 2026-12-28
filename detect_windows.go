//go:build windows

package main

import (
	"encoding/binary"
	"net/netip"
	"slices"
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

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

// gameConns returns the established TCP connections of these processes, from the table that also
// netstat shows. Opens no process and needs no admin rights. nil when Windows does not answer.
func gameConns(pids []int32) map[int32][]gameConn {
	v4, ok4 := tcpTable(windows.AF_INET)
	v6, ok6 := tcpTable(windows.AF_INET6)
	if !ok4 || !ok6 {
		return nil
	}
	out := map[int32][]gameConn{}
	for _, pid := range pids {
		out[pid] = []gameConn{}
	}
	add := func(pid uint32, state uint32, local, remote []byte, addr []byte) {
		const established = 5
		if state != established || !slices.Contains(pids, int32(pid)) {
			return
		}
		if ip, ok := netip.AddrFromSlice(addr); ok {
			out[int32(pid)] = append(out[int32(pid)], gameConn{
				local:  binary.BigEndian.Uint16(local),
				remote: netip.AddrPortFrom(ip.Unmap(), binary.BigEndian.Uint16(remote)),
			})
		}
	}
	number := binary.LittleEndian.Uint32
	// MIB_TCPROW_OWNER_PID: state, local address, local port, remote address, remote port, pid.
	for r := range rows(v4, 24) {
		add(number(r[20:]), number(r), r[8:], r[16:], r[12:16])
	}
	// MIB_TCP6ROW_OWNER_PID: local address (16), scope, port, remote address (16), scope, port, state, pid.
	for r := range rows(v6, 56) {
		add(number(r[52:]), number(r[48:]), r[20:], r[44:], r[24:40])
	}
	return out
}

// rows goes through a table: a count, then rows of this size.
func rows(table []byte, size int) func(func([]byte) bool) {
	return func(yield func([]byte) bool) {
		if len(table) < 4 {
			return
		}
		n := int(binary.LittleEndian.Uint32(table))
		for table = table[4:]; n > 0 && len(table) >= size; n, table = n-1, table[size:] {
			if !yield(table[:size]) {
				return
			}
		}
	}
}

func tcpTable(family uint32) ([]byte, bool) {
	const connections = 4 // TCP_TABLE_OWNER_PID_CONNECTIONS
	size := uint32(16 * 1024)
	for range 5 {
		buf := make([]byte, size)
		code, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), connections, 0)
		switch windows.Errno(code) {
		case 0:
			return buf, true
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4096 // it may have grown again by the next call
		default:
			return nil, false
		}
	}
	return nil, false
}

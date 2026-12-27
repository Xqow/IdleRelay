//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const localDetectSupported = true

// listJavaProcs returns Java processes owned by the current user by reading only /proc/<pid>/comm.
// Never spawns subprocesses and never opens non-Java processes.
func listJavaProcs() []javaProc {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := uint32(os.Getuid())
	var out []javaProc
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if len(name) == 0 || name[0] < '0' || name[0] > '9' {
			continue
		}
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		comm, err := os.ReadFile(filepath.Join("/proc", name, "comm"))
		if err != nil {
			continue
		}
		if strings.TrimSpace(string(comm)) != "java" {
			continue
		}
		info, err := os.Stat(filepath.Join("/proc", name))
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != uid {
			continue
		}
		out = append(out, javaProc{pid: int32(pid), start: info.ModTime().UnixNano()})
	}
	return out
}

// inspectProcess reads /proc/<pid>/cmdline (NUL-separated argv) and /proc/<pid>/cwd for one PID.
// The raw command-line buffer is zeroed immediately after splitting so tokens do not linger.
func inspectProcess(pid int32) (procInfo, bool) {
	dir := filepath.Join("/proc", strconv.Itoa(int(pid)))
	raw, err := os.ReadFile(filepath.Join(dir, "cmdline"))
	if err != nil || len(raw) == 0 {
		return procInfo{}, false
	}
	parts := bytes.Split(raw, []byte{0})
	args := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			args = append(args, string(p))
		}
	}
	clear(raw)
	cwd, _ := os.Readlink(filepath.Join(dir, "cwd"))
	var startedAt time.Time
	if info, err := os.Stat(dir); err == nil {
		startedAt = info.ModTime()
	}
	return procInfo{args: args, cwd: cwd, startedAt: startedAt}, true
}

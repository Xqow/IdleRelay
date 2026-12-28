//go:build linux

package main

import (
	"bytes"
	"encoding/hex"
	"net/netip"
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

// gameConns returns the established TCP connections of these processes. A process that could not be read is missing.
// /proc/<pid>/net/tcp lists those of everybody, so the sockets among the open files of the process pick its own.
func gameConns(pids []int32) map[int32][]gameConn {
	out := map[int32][]gameConn{}
	for _, pid := range pids {
		dir := filepath.Join("/proc", strconv.Itoa(int(pid)))
		files, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		own := map[string]bool{}
		for _, f := range files {
			to, _ := os.Readlink(filepath.Join(dir, "fd", f.Name()))
			if inode, ok := strings.CutPrefix(to, "socket:["); ok {
				own[strings.TrimSuffix(inode, "]")] = true
			}
		}
		v4, err4 := os.ReadFile(filepath.Join(dir, "net/tcp"))
		v6, err6 := os.ReadFile(filepath.Join(dir, "net/tcp6"))
		if err4 != nil && err6 != nil {
			continue
		}
		conns := []gameConn{}
		for line := range strings.Lines(string(v4) + string(v6)) {
			// sl local_address rem_address st tx:rx tr:when retrnsmt uid timeout inode
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "01" || !own[f[9]] {
				continue
			}
			local, ok := procAddr(f[1])
			remote, ok2 := procAddr(f[2])
			if ok && ok2 {
				conns = append(conns, gameConn{local: local.Port(), remote: remote})
			}
		}
		out[pid] = conns
	}
	return out
}

// procAddr reads "0100007F:1F90": the address in 32-bit words of this machine's byte order (little-endian on all we build for), then the port.
func procAddr(s string) (netip.AddrPort, bool) {
	host, port, _ := strings.Cut(s, ":")
	raw, err := hex.DecodeString(host)
	n, err2 := strconv.ParseUint(port, 16, 16)
	if err != nil || err2 != nil || len(raw)%4 != 0 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	ip, ok := netip.AddrFromSlice(raw)
	return netip.AddrPortFrom(ip.Unmap(), uint16(n)), ok
}

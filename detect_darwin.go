//go:build darwin

package main

/*
#include <arpa/inet.h>
#include <libproc.h>
#include <stdlib.h>
#include <string.h>
#include <sys/sysctl.h>
#include <unistd.h>

typedef struct {
	int32_t pid;
	int64_t start_sec;
} java_proc_t;

// Lists own-user "java" processes using libproc (no root, no subprocesses).
static int list_java_procs(java_proc_t **out_list) {
	int bytes = proc_listpids(PROC_ALL_PIDS, 0, NULL, 0);
	if (bytes <= 0) return 0;
	int cap = bytes / (int)sizeof(pid_t) + 64;
	pid_t *pids = (pid_t *)malloc((size_t)cap * sizeof(pid_t));
	if (!pids) return 0;
	int got = proc_listpids(PROC_ALL_PIDS, 0, pids, cap * (int)sizeof(pid_t));
	if (got <= 0) {
		free(pids);
		return 0;
	}
	int count = got / (int)sizeof(pid_t);
	uid_t me = getuid();
	java_proc_t *res = (java_proc_t *)malloc((size_t)count * sizeof(java_proc_t));
	if (!res) {
		free(pids);
		return 0;
	}
	int n = 0;
	for (int i = 0; i < count; i++) {
		pid_t pid = pids[i];
		if (pid <= 0) continue;
		struct proc_bsdinfo bsd;
		if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bsd, sizeof(bsd)) != (int)sizeof(bsd)) continue;
		if (bsd.pbi_uid != me) continue;
		if (strcmp(bsd.pbi_comm, "java") != 0) continue;
		res[n].pid = (int32_t)pid;
		res[n].start_sec = (int64_t)bsd.pbi_start_tvsec;
		n++;
	}
	free(pids);
	*out_list = res;
	return n;
}

// Reads KERN_PROCARGS2 argv for an own-user PID into a NUL-separated buffer (only argv, no env).
// Returns byte length written to *out_buf, or -1 on error. Caller must wipe & free *out_buf.
static int read_proc_argv(int32_t pid, char **out_buf, int64_t *out_start, char *cwd_buf, int cwd_len) {
	struct proc_bsdinfo bsd;
	if (proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bsd, sizeof(bsd)) == (int)sizeof(bsd)) {
		*out_start = (int64_t)bsd.pbi_start_tvsec;
	} else {
		*out_start = 0;
	}
	if (cwd_buf && cwd_len > 0) {
		cwd_buf[0] = '\0';
		struct proc_vnodepathinfo vpi;
		if (proc_pidinfo(pid, PROC_PIDVNODEPATHINFO, 0, &vpi, sizeof(vpi)) == (int)sizeof(vpi)) {
			strncpy(cwd_buf, vpi.pvi_cdir.vip_path, (size_t)cwd_len - 1);
			cwd_buf[cwd_len - 1] = '\0';
		}
	}

	int mib[3] = {CTL_KERN, KERN_PROCARGS2, (int)pid};
	size_t size = 0;
	if (sysctl(mib, 3, NULL, &size, NULL, 0) != 0 || size < sizeof(int) || size > (1 << 20)) {
		return -1;
	}
	char *raw = (char *)malloc(size);
	if (!raw) return -1;
	if (sysctl(mib, 3, raw, &size, NULL, 0) != 0 || size < sizeof(int)) {
		memset(raw, 0, size);
		free(raw);
		return -1;
	}

	int argc = 0;
	memcpy(&argc, raw, sizeof(int));
	if (argc <= 0 || argc > 4096) {
		memset(raw, 0, size);
		free(raw);
		return -1;
	}
	size_t pos = sizeof(int);
	// Skip exec_path (NUL-terminated) and any padding NULs.
	while (pos < size && raw[pos] != '\0') pos++;
	while (pos < size && raw[pos] == '\0') pos++;

	// Locate end of argv[0..argc-1] so we copy only argv (never environment variables).
	size_t start = pos;
	int found = 0;
	while (pos < size && found < argc) {
		if (raw[pos] == '\0') found++;
		pos++;
	}
	size_t argv_len = pos - start;
	char *copy = (char *)malloc(argv_len > 0 ? argv_len : 1);
	if (!copy) {
		memset(raw, 0, size);
		free(raw);
		return -1;
	}
	if (argv_len > 0) memcpy(copy, raw + start, argv_len);
	memset(raw, 0, size);
	free(raw);
	*out_buf = copy;
	return (int)argv_len;
}

typedef struct {
	uint8_t addr[16];
	int32_t v6;
	uint16_t local_port;
	uint16_t remote_port;
} tcp_conn_t;

// Lists the established TCP connections of an own-user process. Returns the count, or -1 on error. Caller must free *out_list.
static int list_tcp_conns(int32_t pid, tcp_conn_t **out_list) {
	int bytes = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, NULL, 0);
	if (bytes <= 0) return -1;
	bytes += 64 * (int)sizeof(struct proc_fdinfo);
	struct proc_fdinfo *fds = (struct proc_fdinfo *)malloc((size_t)bytes);
	if (!fds) return -1;
	bytes = proc_pidinfo(pid, PROC_PIDLISTFDS, 0, fds, bytes);
	if (bytes <= 0) {
		free(fds);
		return -1;
	}
	int count = bytes / (int)sizeof(struct proc_fdinfo), n = 0;
	tcp_conn_t *res = (tcp_conn_t *)calloc((size_t)count + 1, sizeof(tcp_conn_t));
	if (!res) {
		free(fds);
		return -1;
	}
	for (int i = 0; i < count; i++) {
		if (fds[i].proc_fdtype != PROX_FDTYPE_SOCKET) continue;
		struct socket_fdinfo so;
		if (proc_pidfdinfo(pid, fds[i].proc_fd, PROC_PIDFDSOCKETINFO, &so, sizeof(so)) != (int)sizeof(so)) continue;
		if (so.psi.soi_kind != SOCKINFO_TCP || so.psi.soi_proto.pri_tcp.tcpsi_state != TSI_S_ESTABLISHED) continue;
		struct in_sockinfo *in = &so.psi.soi_proto.pri_tcp.tcpsi_ini;
		res[n].v6 = !(in->insi_vflag & INI_IPV4);
		if (res[n].v6) memcpy(res[n].addr, &in->insi_faddr.ina_6, 16);
		else memcpy(res[n].addr, &in->insi_faddr.ina_46.i46a_addr4, 4);
		res[n].local_port = ntohs((uint16_t)in->insi_lport);
		res[n].remote_port = ntohs((uint16_t)in->insi_fport);
		n++;
	}
	free(fds);
	*out_list = res;
	return n;
}
*/
import "C"

import (
	"bytes"
	"net/netip"
	"time"
	"unsafe"
)

const localDetectSupported = true

func listJavaProcs() []javaProc {
	var list *C.java_proc_t
	n := int(C.list_java_procs(&list))
	if list != nil {
		defer C.free(unsafe.Pointer(list))
	}
	if n <= 0 {
		return nil
	}
	items := unsafe.Slice(list, n)
	out := make([]javaProc, n)
	for i, it := range items {
		out[i] = javaProc{pid: int32(it.pid), start: int64(it.start_sec)}
	}
	return out
}

func inspectProcess(pid int32) (procInfo, bool) {
	var buf *C.char
	var startSec C.int64_t
	cwdBuf := make([]byte, 1024)
	n := int(C.read_proc_argv(C.int32_t(pid), &buf, &startSec, (*C.char)(unsafe.Pointer(&cwdBuf[0])), C.int(len(cwdBuf))))
	if buf != nil {
		defer func() {
			if n > 0 {
				C.memset(unsafe.Pointer(buf), 0, C.size_t(n))
			}
			C.free(unsafe.Pointer(buf))
		}()
	}
	if n <= 0 || buf == nil {
		return procInfo{}, false
	}
	raw := C.GoBytes(unsafe.Pointer(buf), C.int(n))
	parts := bytes.Split(raw, []byte{0})
	args := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			args = append(args, string(p))
		}
	}
	clear(raw)
	cwd := ""
	if idx := bytes.IndexByte(cwdBuf, 0); idx > 0 {
		cwd = string(cwdBuf[:idx])
	}
	var startedAt time.Time
	if startSec > 0 {
		startedAt = time.Unix(int64(startSec), 0)
	}
	return procInfo{args: args, cwd: cwd, startedAt: startedAt}, true
}

// gameConns returns the established TCP connections of these processes. A process that could not be read is missing.
func gameConns(pids []int32) map[int32][]gameConn {
	out := map[int32][]gameConn{}
	for _, pid := range pids {
		var list *C.tcp_conn_t
		n := int(C.list_tcp_conns(C.int32_t(pid), &list))
		if n < 0 {
			continue
		}
		conns := make([]gameConn, 0, n)
		for _, c := range unsafe.Slice(list, n) {
			raw := *(*[16]byte)(unsafe.Pointer(&c.addr))
			ip := netip.AddrFrom16(raw).Unmap()
			if c.v6 == 0 {
				ip = netip.AddrFrom4([4]byte(raw[:4]))
			}
			conns = append(conns, gameConn{local: uint16(c.local_port), remote: netip.AddrPortFrom(ip, uint16(c.remote_port))})
		}
		C.free(unsafe.Pointer(list))
		out[pid] = conns
	}
	return out
}

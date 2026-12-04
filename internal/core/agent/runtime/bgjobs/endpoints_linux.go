//go:build linux

// endpoints_linux.go 在 Linux 以纯 Go 零 cgo、零外部进程方式直读 /proc 采集父子进程树与 TCP LISTEN 端点。
package bgjobs

import (
	"context"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func snapshotOSListeners(ctx context.Context) (map[int]int, []tcpListener, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	inodeToAddr := map[string]struct {
		host string
		port int
	}{}
	parseProcNetTCP("/proc/net/tcp", false, inodeToAddr)
	parseProcNetTCP("/proc/net/tcp6", true, inodeToAddr)

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, nil, err
	}
	parents := map[int]int{}
	var listeners []tcpListener
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		pid, perr := strconv.Atoi(ent.Name())
		if perr != nil || pid <= 0 {
			continue
		}
		if ppid, ok := readProcPPID(pid); ok {
			parents[pid] = ppid
		}
		if len(inodeToAddr) == 0 {
			continue
		}
		fdDir := filepath.Join("/proc", ent.Name(), "fd")
		fds, ferr := os.ReadDir(fdDir)
		if ferr != nil {
			continue
		}
		for _, fd := range fds {
			target, lerr := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if lerr != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			inode := target[len("socket:[") : len(target)-1]
			if addr, ok := inodeToAddr[inode]; ok {
				listeners = append(listeners, tcpListener{PID: pid, Host: addr.host, Port: addr.port})
			}
		}
	}
	return parents, listeners, nil
}

func readProcPPID(pid int) (int, bool) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0, false
	}
	s := string(raw)
	rp := strings.LastIndexByte(s, ')')
	if rp < 0 || rp+2 >= len(s) {
		return 0, false
	}
	fields := strings.Fields(s[rp+2:])
	if len(fields) < 2 {
		return 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	return ppid, err == nil
}

func parseProcNetTCP(path string, ipv6 bool, out map[string]struct {
	host string
	port int
}) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(raw), "\n")
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) < 10 || f[3] != "0A" { // 0A = TCP_LISTEN
			continue
		}
		host, port := parseProcHexAddr(f[1], ipv6)
		if port > 0 && f[9] != "" {
			out[f[9]] = struct {
				host string
				port int
			}{host: host, port: port}
		}
	}
}

func parseProcHexAddr(raw string, ipv6 bool) (string, int) {
	parts := strings.SplitN(raw, ":", 2)
	if len(parts) != 2 {
		return "", 0
	}
	portVal, err := strconv.ParseUint(parts[1], 16, 16)
	if err != nil || portVal == 0 {
		return "", 0
	}
	b, err := hex.DecodeString(parts[0])
	if err != nil {
		return "", 0
	}
	if !ipv6 && len(b) == 4 {
		ip := net.IPv4(b[3], b[2], b[1], b[0])
		return ip.String(), int(portVal)
	}
	if ipv6 && len(b) == 16 {
		var ip [16]byte
		for word := 0; word < 4; word++ {
			base := word * 4
			ip[base] = b[base+3]
			ip[base+1] = b[base+2]
			ip[base+2] = b[base+1]
			ip[base+3] = b[base]
		}
		return net.IP(ip[:]).String(), int(portVal)
	}
	return "127.0.0.1", int(portVal)
}

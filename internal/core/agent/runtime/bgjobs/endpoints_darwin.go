//go:build darwin

// endpoints_darwin.go 在 macOS 以零 cgo 方式通过 ps 与 lsof 按需采集进程父子树与 TCP 监听表。
package bgjobs

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func snapshotOSListeners(ctx context.Context) (map[int]int, []tcpListener, error) {
	qctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()

	parents := map[int]int{}
	psOut, err := exec.CommandContext(qctx, "/bin/ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil, nil, err
	}
	for _, line := range strings.Split(string(psOut), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			parents[pid] = ppid
		}
	}

	lsofOut, err := exec.CommandContext(qctx, "/usr/sbin/lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpn").Output()
	if err != nil && len(lsofOut) == 0 {
		// lsof 在无任何监听端口时会返 exit 1 且输出为空，不视为致命错误。
		var ee *exec.ExitError
		if _, ok := err.(*exec.ExitError); ok {
			_ = ee
			return parents, nil, nil
		}
		return parents, nil, err
	}

	var listeners []tcpListener
	curPID := 0
	for _, line := range strings.Split(string(lsofOut), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			if p, perr := strconv.Atoi(strings.TrimSpace(line[1:])); perr == nil {
				curPID = p
			}
		case 'n':
			if curPID <= 0 {
				continue
			}
			host, port := parseLsofAddr(strings.TrimSpace(line[1:]))
			if port > 0 {
				listeners = append(listeners, tcpListener{PID: curPID, Host: host, Port: port})
			}
		}
	}
	return parents, listeners, nil
}

func parseLsofAddr(raw string) (string, int) {
	// 形如 *:3000、127.0.0.1:8080、[::1]:5173 (LISTEN)
	if sp := strings.IndexByte(raw, ' '); sp > 0 {
		raw = raw[:sp]
	}
	colon := strings.LastIndexByte(raw, ':')
	if colon < 0 || colon+1 >= len(raw) {
		return "", 0
	}
	port, err := strconv.Atoi(raw[colon+1:])
	if err != nil || port <= 0 || port > 65535 {
		return "", 0
	}
	host := strings.Trim(raw[:colon], "[]")
	return host, port
}

//go:build windows

// proc_windows.go 在 Windows 平台设置子进程管道等待上限，避免子进程退出后管道句柄残留阻塞。
package sandbox

import (
	"os/exec"
	"time"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.WaitDelay = 2 * time.Second
}

//go:build !windows

// proc_unix.go 为 Unix 平台 stdio MCP 子进程配置独立进程组并在关闭时回收整棵子进程树。
package transport

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func configureStdioProc(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
}

func terminateStdioProc(cmd *exec.Cmd, force bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	err := syscall.Kill(-cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

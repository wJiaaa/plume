//go:build !windows

// proc_unix.go 为 Unix 钩子子进程设置独立进程组与强杀清理，防止超时或退出时残留孤儿子进程。
package hooks

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func configureHookProcess(cmd *exec.Cmd, waitDelay time.Duration) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if waitDelay <= 0 {
		waitDelay = defaultHookWaitDelay
	}
	cmd.WaitDelay = waitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}

type hookProcHandle struct{}

func startHookProcess(cmd *exec.Cmd) (*hookProcHandle, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &hookProcHandle{}, nil
}

// Close 释放 Unix 钩子进程组句柄（Unix 平台无需额外内核资源回收）。
func (h *hookProcHandle) Close() {}

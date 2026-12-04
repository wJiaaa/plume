//go:build !windows

// proc_unix.go 为 Unix 钩子子进程设置独立进程组与强杀清理，防止超时或退出时残留孤儿子进程。
package hooks

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func configureHookProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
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

func (h *hookProcHandle) Close() {}

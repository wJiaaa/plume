//go:build !windows

package pluginruntime

import (
	"os/exec"
	"syscall"
)

func configureDesktopTestCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killDesktopTestChild(cmd *exec.Cmd, pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		if cmd.Process != nil {
			return cmd.Process.Kill()
		}
		return err
	}
	return nil
}

func isDesktopTestPIDAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

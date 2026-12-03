//go:build !windows

package pluginhost

import (
	"os/exec"
	"syscall"
)

func configureTestChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killTestChildProcess(cmd *exec.Cmd, pid int) error {
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		if cmd.Process != nil {
			return cmd.Process.Kill()
		}
		return err
	}
	return nil
}

func isTestPIDAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

//go:build windows

package pluginruntime

import "os/exec"

func configureDesktopTestCmd(_ *exec.Cmd) {}

func killDesktopTestChild(cmd *exec.Cmd, _ int) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func isDesktopTestPIDAlive(_ int) bool {
	return false
}

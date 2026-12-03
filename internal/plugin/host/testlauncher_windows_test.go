//go:build windows

package pluginhost

import "os/exec"

func configureTestChildCmd(_ *exec.Cmd) {}

func killTestChildProcess(cmd *exec.Cmd, _ int) error {
	if cmd.Process == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func isTestPIDAlive(_ int) bool {
	// Windows 下通过 osProcessChild.exited 跟踪 Wait 完成态，此处不依赖 Unix kill(0)。
	return false
}

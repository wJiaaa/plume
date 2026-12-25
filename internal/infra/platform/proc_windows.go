//go:build windows

// proc_windows.go 为 Windows 子进程隐藏控制台窗口并在取消时通过 taskkill /T /F 清理整个子进程树。
package platform

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

// ConfigureProcessGroup 在 Windows 下隐藏受控子进程控制台并绑定进程树级 Cancel/WaitDelay 回收。
func ConfigureProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	if cmd.WaitDelay == 0 {
		cmd.WaitDelay = 2 * time.Second
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
		}
		_ = killCmd.Run() // 进程已退出时 taskkill 返回非零属正常竞态
		return cmd.Process.Kill()
	}
}

// ConfigureDetachedNoConsole 在 Windows 下仅为脱离宿主生命周期的外部命令附加 CREATE_NO_WINDOW，
// 避免 .cmd/.bat 或控制台包装器闪出终端窗口，同时不设置 HideWindow 以免误隐藏 GUI 应用主窗。
func ConfigureDetachedNoConsole(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// 因为部分外部编辑器通过 .cmd/.bat 或控制台 shim 拉起 GUI 主进程，所以只禁控制台创建而不传 SW_HIDE。
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

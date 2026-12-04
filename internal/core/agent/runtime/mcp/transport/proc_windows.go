//go:build windows

// proc_windows.go 在 Windows 平台纯 Go 零 cgo 隐藏控制台并通过 taskkill /T /F 回收整棵子进程树。
package transport

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const createNoWindowFlag = 0x08000000

func configureStdioProc(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindowFlag
	cmd.WaitDelay = 2 * time.Second
}

func terminateStdioProc(cmd *exec.Cmd, _ bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
	killCmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
	_ = killCmd.Run() // 进程若已退出则忽略 taskkill 非零退出码。
	return cmd.Process.Kill()
}

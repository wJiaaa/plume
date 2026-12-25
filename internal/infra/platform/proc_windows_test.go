//go:build windows

// proc_windows_test.go 验证 Windows 子进程控制台隐藏与脱离启动仅设 CREATE_NO_WINDOW 不设 HideWindow。
package platform

import (
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestConfigureProcessGroupSetsHiddenConsoleAndCancel(t *testing.T) {
	ConfigureProcessGroup(nil)

	cmd := exec.Command("cmd.exe", "/c", "exit", "0")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	ConfigureProcessGroup(cmd)

	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("ConfigureProcessGroup 应设置 HideWindow=true")
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("ConfigureProcessGroup 应附加 CREATE_NO_WINDOW，got=0x%x", cmd.SysProcAttr.CreationFlags)
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatalf("ConfigureProcessGroup 不应覆盖已有 CreationFlags，got=0x%x", cmd.SysProcAttr.CreationFlags)
	}
	if cmd.WaitDelay != 2*time.Second {
		t.Fatalf("WaitDelay 应默认为 2s，got=%v", cmd.WaitDelay)
	}
	if cmd.Cancel == nil {
		t.Fatal("ConfigureProcessGroup 应配置进程树级 Cancel 回调")
	}
}

func TestConfigureDetachedNoConsoleAvoidsHideWindow(t *testing.T) {
	ConfigureDetachedNoConsole(nil)

	cmd := exec.Command("code.cmd", "-g", "a.go:1")
	ConfigureDetachedNoConsole(cmd)

	if cmd.SysProcAttr == nil {
		t.Fatal("ConfigureDetachedNoConsole 应初始化 SysProcAttr")
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("ConfigureDetachedNoConsole 应附加 CREATE_NO_WINDOW，got=0x%x", cmd.SysProcAttr.CreationFlags)
	}
	if cmd.SysProcAttr.HideWindow {
		t.Fatal("ConfigureDetachedNoConsole 不得设置 HideWindow=true，以免误隐藏 GUI 编辑器窗口")
	}
	if cmd.Cancel != nil {
		t.Fatal("脱离启动命令不应绑定宿主 Cancel 回调")
	}
}

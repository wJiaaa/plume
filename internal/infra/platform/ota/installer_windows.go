// installer_windows.go 提供 Windows 平台原子安装器实现，支持 .old 重命名替换、启动期清理与无黑框热重启。
package ota

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
)

const windowsCreateNoWindow = 0x08000000

type windowsInstaller struct{}

// NewPlatformInstaller 返回当前操作系统的默认原子安装器实例（Windows .old 替换安装器）。
func NewPlatformInstaller() Installer {
	return windowsInstaller{}
}

// Install 执行 Windows 应用目录的 .old 重命名备份、新版本文件原子落位、失败回滚与无黑框热重启。
func (windowsInstaller) Install(ctx context.Context, req InstallRequest) error {
	hooks := resolveHooks(req, nil, launchWindowsProcess)
	return installWindowsDirectory(ctx, req, hooks)
}

// CleanupPendingOldFiles 在应用启动期静默清理上一次更新遗留的 .old 与 .prev 备份文件。
func (windowsInstaller) CleanupPendingOldFiles(targetPath string) error {
	return CleanupPendingOldFilesInDir(targetPath)
}

func launchWindowsProcess(exePath string, args []string) error {
	cmd := exec.Command(exePath, args...)
	// 仅禁止附加控制台黑框，绝不设 HideWindow(SW_HIDE)，避免 Win32 首次 ShowWindow 忽略 SW_SHOW 导致热重启主窗隐身。
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windowsCreateNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", exePath, err)
	}
	return cmd.Process.Release()
}

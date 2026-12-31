// installer_linux.go 提供 Linux 平台原子安装器实现，支持 APPIMAGE 环境变量或可执行文件 0755 原子替换与热重启。
package ota

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

type linuxInstaller struct{}

// NewPlatformInstaller 返回当前操作系统的默认原子安装器实例（Linux AppImage / 二进制原子替换安装器）。
func NewPlatformInstaller() Installer {
	return linuxInstaller{}
}

// Install 解析 APPIMAGE 环境变量或 TargetPath，执行同目录 0755 原子替换、失败回滚与热重启。
func (linuxInstaller) Install(ctx context.Context, req InstallRequest) error {
	if strings.TrimSpace(req.AppImagePath) == "" {
		if envPath := strings.TrimSpace(os.Getenv("APPIMAGE")); envPath != "" {
			req.AppImagePath = envPath
		}
	}
	hooks := resolveHooks(req, nil, launchLinuxProcess)
	return installLinuxTarget(ctx, req, hooks)
}

// CleanupPendingOldFiles 清理更新器自己遗留的备份；多文件安装目录按备份清单删除，不碰用户文件。
func (linuxInstaller) CleanupPendingOldFiles(targetPath string) error {
	return cleanupLinuxInstall(targetPath)
}

func launchLinuxProcess(execPath string, args []string) error {
	cmd := exec.Command(execPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", execPath, err)
	}
	return cmd.Process.Release()
}

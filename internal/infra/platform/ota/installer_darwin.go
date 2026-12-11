// installer_darwin.go 提供 macOS 平台原子安装器实现，负责 codesign 强验签、.app 原子替换与 open -n 热重启。
package ota

import (
	"context"
	"fmt"
	"os/exec"
)

type darwinInstaller struct{}

// NewPlatformInstaller 返回当前操作系统的默认原子安装器实例（macOS .app Bundle 安装器）。
func NewPlatformInstaller() Installer {
	return darwinInstaller{}
}

// Install 执行 macOS .app 解包、Bundle 与 codesign 校验、.prev 同卷备份、原子替换、异常回滚与热重启。
func (darwinInstaller) Install(ctx context.Context, req InstallRequest) error {
	hooks := resolveHooks(req, verifyDarwinCodeSign, launchDarwinApp)
	return installDarwinBundle(ctx, req, hooks)
}

// CleanupPendingOldFiles 静默清理旧版替换残留的 .prev 备份目录。
func (darwinInstaller) CleanupPendingOldFiles(targetPath string) error {
	return CleanupPendingOldFilesInDir(targetPath)
}

func verifyDarwinCodeSign(appPath string) error {
	cmd := exec.Command("codesign", "--verify", "--deep", "--strict", appPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("codesign verify failed for %s: %w (%s)", appPath, err, string(out))
	}
	return nil
}

func launchDarwinApp(appPath string, args []string) error {
	cmdArgs := []string{"-n", appPath}
	if len(args) > 0 {
		cmdArgs = append(cmdArgs, "--args")
		cmdArgs = append(cmdArgs, args...)
	}
	cmd := exec.Command("open", cmdArgs...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open -n %s: %w", appPath, err)
	}
	return cmd.Process.Release()
}

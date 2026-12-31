// installer_darwin.go 提供 macOS 平台原子安装器实现，负责 codesign 强验签、退出后延迟原子替换 .app 与无 -n 热重启。
package ota

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// darwinOpenBinary 指向 macOS LaunchServices 打开命令，单测可临时覆写以校验参数而不拉起真实应用。
var darwinOpenBinary = "/usr/bin/open"

// darwinSwapPollInterval 要和脚本里的 sleep 一致。
const darwinSwapPollInterval = 50 * time.Millisecond

// darwinSwapWaitLimit 是等旧进程退出的上限。没有上限时，旧进程卡住或用户取消退出后，脚本会一直在后台等，
// 说不定哪天突然把程序换掉。单测会临时改短。
var darwinSwapWaitLimit = 120 * time.Second

// darwinDeferredSwapScript 在旧进程完全退出后再执行同卷原子替换，并以不带 -n 的 open 拉起新版本，
// 避免运行期移走 .app 或带 -n 强启第二个实例导致程序坞（Dock）产生重复图标。
const darwinDeferredSwapScript = `pid=$1
target=$2
new_app=$3
prev_app=$4
relaunch=$5
open_bin=$6
max_ticks=$7
failed_marker=$8
shift 8
trap '' HUP
give_up() {
	rm -rf -- "$new_app"
	if [ -n "$failed_marker" ]; then
		: >"$failed_marker"
	fi
	exit 1
}
ticks=0
while kill -0 "$pid" 2>/dev/null; do
	if [ "$ticks" -ge "$max_ticks" ]; then
		give_up
	fi
	ticks=$((ticks + 1))
	sleep 0.05
done
had_old=0
if [ -e "$target" ]; then
	rm -rf -- "$prev_app"
	if ! mv -- "$target" "$prev_app"; then
		give_up
	fi
	had_old=1
fi
if mv -- "$new_app" "$target"; then
	touch -- "$target" 2>/dev/null || true
	if [ "$had_old" = "1" ]; then
		rm -rf -- "$prev_app"
	fi
else
	if [ "$had_old" = "1" ]; then
		mv -- "$prev_app" "$target" || true
	fi
	give_up
fi
if [ "$relaunch" = "1" ]; then
	if [ "$#" -gt 0 ]; then
		exec "$open_bin" "$target" --args "$@"
	fi
	exec "$open_bin" "$target"
fi
`

type darwinInstaller struct{}

// NewPlatformInstaller 返回当前操作系统的默认原子安装器实例（macOS .app Bundle 安装器）。
func NewPlatformInstaller() Installer {
	return darwinInstaller{}
}

// Install 执行 macOS .app 解包、Bundle 与 codesign 校验、同卷暂存及原子替换；
// 启用热重启且未注入自定义 ProcessLauncher 时，将替换与重启延后至旧进程退出后执行。
func (darwinInstaller) Install(ctx context.Context, req InstallRequest) error {
	hooks := resolveHooks(req, verifyDarwinCodeSign, launchDarwinApp)
	hooks.deferReplace = spawnDarwinDeferredSwap
	// 因为 macOS 运行期原位替换 .app 并以 open -n 启动会让 Dock 产生第二个临时图标，
	// 所以默认热重启路径等待当前进程退出后再原子替换，并经不带 -n 的 open 复接原图标。
	if req.Relaunch && req.WaitPID <= 0 && req.ProcessLauncher == nil {
		req.WaitPID = os.Getpid()
	}
	return installDarwinBundle(ctx, req, hooks)
}

// CleanupPendingOldFiles 静默清理旧版替换残留的 .prev 备份目录与异常中断的暂存 .app。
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

func darwinOpenArgs(appPath string, args []string) []string {
	cmdArgs := []string{appPath}
	if len(args) > 0 {
		cmdArgs = append(cmdArgs, "--args")
		cmdArgs = append(cmdArgs, args...)
	}
	return cmdArgs
}

func launchDarwinApp(appPath string, args []string) error {
	cmd := exec.Command(darwinOpenBinary, darwinOpenArgs(appPath, args)...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", appPath, err)
	}
	return cmd.Process.Release()
}

func buildDarwinDeferredSwapArgs(req darwinDeferredSwapRequest) []string {
	relaunchFlag := "0"
	if req.Relaunch {
		relaunchFlag = "1"
	}
	args := make([]string, 0, 11+len(req.RelaunchArgs))
	args = append(
		args,
		"-c",
		darwinDeferredSwapScript,
		"plume-ota-darwin-swap",
		strconv.Itoa(req.WaitPID),
		req.TargetApp,
		req.StagedNewApp,
		req.TargetApp+".prev",
		relaunchFlag,
		darwinOpenBinary,
		strconv.Itoa(int(darwinSwapWaitLimit/darwinSwapPollInterval)),
		req.FailureMarker,
	)
	return append(args, req.RelaunchArgs...)
}

func spawnDarwinDeferredSwap(req darwinDeferredSwapRequest) error {
	if req.WaitPID <= 0 {
		return fmt.Errorf("invalid wait pid %d", req.WaitPID)
	}
	cmd := exec.Command("/bin/sh", buildDarwinDeferredSwapArgs(req)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start deferred swap helper: %w", err)
	}
	return cmd.Process.Release()
}

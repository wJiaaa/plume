//go:build !windows

// proc_unix.go 为 Unix 受控子进程设置独立进程组与强杀清理，并承接 macOS Seatbelt 与 Linux bubblewrap 沙箱包装。
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}

// configureLoginProbeProcessGroup 通过 Setsid 脱离控制终端同时自建独立进程组，
// 防止带控制终端拉起时交互式登录 Shell（如 zsh -l -i）触发 SIGTTIN/SIGTTOU 挂起至超时。
func configureLoginProbeProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}

func buildPlatformCommand(ctx context.Context, policy Policy, spec ShellSpec, shellArgs []string) (cmd *exec.Cmd, extraEnv map[string]string, cleanup func(), err error) {
	if policy.Mode == ModeFullAccess {
		return exec.CommandContext(ctx, spec.Path, shellArgs...), nil, nil, nil
	}
	if runtime.GOOS == "linux" {
		return buildBubblewrapCommand(ctx, policy, spec, shellArgs)
	}
	bin, ok := ProbeSeatbelt()
	if !ok {
		return nil, nil, nil, fmt.Errorf("%w%s", ErrUnavailable, locales.SandboxUnavailablePlatform(runtime.GOOS))
	}
	args := append(SeatbeltArgs(policy), spec.Path)
	args = append(args, shellArgs...)
	if policy.Mode == ModeWorkspaceWrite {
		extraEnv = buildCacheEnv()
	}
	return exec.CommandContext(ctx, bin, args...), extraEnv, nil, nil
}

func buildBubblewrapCommand(ctx context.Context, policy Policy, spec ShellSpec, shellArgs []string) (*exec.Cmd, map[string]string, func(), error) {
	bin, err := workspace.ProbeBubblewrap()
	if err != nil {
		hint := locales.SandboxInstallBubblewrap()
		if errors.Is(err, workspace.ErrBubblewrapBlocked) {
			hint = locales.SandboxBubblewrapBlocked()
		}
		return nil, nil, nil, fmt.Errorf("%w%s", ErrUnavailable, hint)
	}
	isolation, cleanup := bwrapSpecFor(policy)
	args := append(BwrapArgs(isolation), "--", spec.Path)
	args = append(args, shellArgs...)
	var extraEnv map[string]string
	if policy.Mode == ModeWorkspaceWrite {
		extraEnv = buildCacheEnv()
	}
	return exec.CommandContext(ctx, bin, args...), extraEnv, cleanup, nil
}

type procHandle struct{}

func startWithProcessTree(cmd *exec.Cmd) (*procHandle, error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &procHandle{}, nil
}

// Kill 向 Unix 进程组发送 SIGTERM（force=true 时发送 SIGKILL）以一并终止派生子进程。
func (h *procHandle) Kill(cmd *exec.Cmd, force bool) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	err := syscall.Kill(-cmd.Process.Pid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Close 释放进程组句柄资源（Unix 平台无需额外内核句柄清理）。
func (h *procHandle) Close() {}

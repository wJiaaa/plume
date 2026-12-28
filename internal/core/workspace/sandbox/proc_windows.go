//go:build windows

// proc_windows.go 在 Windows 平台以纯 Go 零 cgo 实现普通用户令牌启动、隐藏控制台、Job Object（KILL_ON_JOB_CLOSE + DIE_ON_UNHANDLED_EXCEPTION）及 taskkill /T /F 进程树清理。
package sandbox

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func buildPlatformCommand(ctx context.Context, _ Policy, spec ShellSpec, shellArgs []string) (cmd *exec.Cmd, extraEnv map[string]string, cleanup func(), err error) {
	// Windows 不使用受限令牌（WRITE_RESTRICTED 会破坏系统 DLL 初始化、Schannel HTTPS 与 MSYS2 管道），
	// 直接以当前用户令牌拉起并依赖上层 approval 审批护栏与 Job Object 进程树回收。
	return exec.CommandContext(ctx, spec.Path, shellArgs...), nil, nil, nil
}

func configureProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		// 兜底经 taskkill /T /F 强杀整个子进程树；进程可能已先退出，忽略 taskkill 退出错误。
		killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
		}
		_ = killCmd.Run()
		return cmd.Process.Kill()
	}
}

func configureLoginProbeProcessGroup(cmd *exec.Cmd) {
	configureProcessGroup(cmd)
}

type procHandle struct {
	mu     sync.Mutex
	job    windows.Handle
	closed bool
}

// Close 并发安全且幂等地关闭 Windows Job Object 内核句柄。
func (h *procHandle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.closed && h.job != 0 {
		h.closed = true
		// 内核句柄释放失败不影响主流程，避免幂等清理重复报错。
		_ = windows.CloseHandle(h.job)
	}
	h.mu.Unlock()
}

// Kill 并发安全地终止 Windows Job Object 及其内全部子进程，无 Job 时回退杀主进程。
func (h *procHandle) Kill(cmd *exec.Cmd, force bool) error {
	if h != nil {
		h.mu.Lock()
		if !h.closed && h.job != 0 {
			// 作业对象可能已随子进程退出而空置，终止与关句柄错误忽略后由下方兜底清理。
			_ = windows.TerminateJobObject(h.job, 1)
			h.closed = true
			_ = windows.CloseHandle(h.job)
		}
		h.mu.Unlock()
	}
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if force {
		killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
		}
		// 若进程已先随 TerminateJobObject 退出，taskkill 会返回非零，忽略并交由 cmd.Process.Kill 兜底。
		_ = killCmd.Run()
	}
	return cmd.Process.Kill()
}

// startWithProcessTree 启动进程后立即将其纳入带 KILL_ON_JOB_CLOSE 与 DIE_ON_UNHANDLED_EXCEPTION 的 Job Object，
// 保证超时、取消、崩溃或宿主退出时整个子孙进程树立即回收无孤儿进程残留（经互斥锁保护杜绝并发 Use-After-Close 句柄竞态）。
func startWithProcessTree(cmd *exec.Cmd) (*procHandle, error) {
	job, jobErr := createKillOnCloseJob()
	h := &procHandle{
		job:    job,
		closed: jobErr != nil || job == 0,
	}
	if !h.closed {
		origCancel := cmd.Cancel
		cmd.Cancel = func() error {
			// 在同一互斥锁内先终止作业树再标记并关闭句柄，彻底消除与 AssignProcessToJobObject / Close 的并发 UAF。
			h.mu.Lock()
			if !h.closed && h.job != 0 {
				_ = windows.TerminateJobObject(h.job, 1)
				h.closed = true
				_ = windows.CloseHandle(h.job)
			}
			h.mu.Unlock()
			if origCancel != nil {
				return origCancel()
			}
			return nil
		}
	}
	if err := cmd.Start(); err != nil {
		h.Close()
		return nil, err
	}
	if cmd.Process != nil && !h.closed {
		if ph, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
			h.mu.Lock()
			if !h.closed && h.job != 0 {
				// 极短命进程可能在 OpenProcess 后已退出，忽略绑定失败，后续仍可正常 Wait 回收。
				_ = windows.AssignProcessToJobObject(h.job, ph)
			}
			h.mu.Unlock()
			_ = windows.CloseHandle(ph)
		}
	}
	return h, nil
}

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			// 叠加 DIE_ON_UNHANDLED_EXCEPTION 避免崩溃子进程触发 Windows 错误报告弹窗拖死工具调用。
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_DIE_ON_UNHANDLED_EXCEPTION,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return 0, fmt.Errorf("set job limit: %w", err)
	}
	return job, nil
}

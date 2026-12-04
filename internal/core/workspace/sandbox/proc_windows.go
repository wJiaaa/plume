//go:build windows

// proc_windows.go 在 Windows 平台以纯 Go 零 cgo 实现隐藏控制台、Job Object（KILL_ON_JOB_CLOSE）及 taskkill /T /F 进程树清理。
package sandbox

import (
	"fmt"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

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
		// 兜底经 taskkill /T /F 强杀整个子进程树；若进程已退出忽略错误。
		killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
		}
		_ = killCmd.Run()
		return cmd.Process.Kill()
	}
}

// runWithProcessTree 启动进程后立即将其纳入带 JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE 的 Job Object，
// 保证超时、取消或宿主退出时整个子孙进程树立即回收无孤儿进程残留（经互斥锁保护杜绝并发 Use-After-Close 句柄竞态）。
func runWithProcessTree(cmd *exec.Cmd) error {
	job, jobErr := createKillOnCloseJob()
	var jobMu sync.Mutex
	jobClosed := jobErr != nil || job == 0
	closeJob := func() {
		jobMu.Lock()
		if !jobClosed {
			jobClosed = true
			_ = windows.CloseHandle(job)
		}
		jobMu.Unlock()
	}
	if !jobClosed {
		defer closeJob()
		origCancel := cmd.Cancel
		cmd.Cancel = func() error {
			// 在同一互斥锁内先终止作业树再标记并关闭句柄，彻底消除与 AssignProcessToJobObject / defer closeJob 的并发 UAF。
			jobMu.Lock()
			if !jobClosed {
				_ = windows.TerminateJobObject(job, 1)
				jobClosed = true
				_ = windows.CloseHandle(job)
			}
			jobMu.Unlock()
			if origCancel != nil {
				return origCancel()
			}
			return nil
		}
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		if ph, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid)); err == nil {
			jobMu.Lock()
			if !jobClosed {
				_ = windows.AssignProcessToJobObject(job, ph)
			}
			jobMu.Unlock()
			_ = windows.CloseHandle(ph)
		}
	}
	return cmd.Wait()
}

func createKillOnCloseJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("create job object: %w", err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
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

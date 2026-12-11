//go:build windows

// proc_windows.go 在 Windows 平台为钩子子进程配置隐藏控制台、Job Object（KILL_ON_JOB_CLOSE）与 taskkill /T /F 强杀清理。
package hooks

import (
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func configureHookProcess(cmd *exec.Cmd, waitDelay time.Duration) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	if waitDelay <= 0 {
		waitDelay = defaultHookWaitDelay
	}
	cmd.WaitDelay = waitDelay
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killCmd := exec.Command("taskkill", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: windows.CREATE_NO_WINDOW,
		}
		_ = killCmd.Run()
		return cmd.Process.Kill()
	}
}

type hookProcHandle struct {
	mu     sync.Mutex
	job    windows.Handle
	closed bool
}

// Close 并发安全且幂等地关闭 Windows 钩子进程的 Job Object 句柄。
func (h *hookProcHandle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.closed && h.job != 0 {
		h.closed = true
		_ = windows.CloseHandle(h.job)
	}
	h.mu.Unlock()
}

func startHookProcess(cmd *exec.Cmd) (*hookProcHandle, error) {
	job, jobErr := createKillOnCloseJob()
	h := &hookProcHandle{
		job:    job,
		closed: jobErr != nil || job == 0,
	}
	if !h.closed {
		origCancel := cmd.Cancel
		cmd.Cancel = func() error {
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
		return 0, err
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
		return 0, err
	}
	return job, nil
}

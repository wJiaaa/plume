//go:build windows

// proc_windows.go 以纯 Go 零 cgo syscall.NewLazyDLL("kernel32.dll") 实现 Windows Job Object 进程树绑定、
// TerminateJobObject 强杀与 taskkill /PID /T /F 兜底回收。
package procstdio

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	winStdinCloseGrace = 300 * time.Millisecond

	winCreateNoWindow                    uint32  = 0x08000000
	winJobObjectExtendedLimitInformation uintptr = 9
	winJobObjectLimitKillOnJobClose      uint32  = 0x00002000
	winProcessSetQuota                   uint32  = 0x0100
	winProcessTerminate                  uint32  = 0x0001
)

var (
	kernel32DLL                  = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW         = kernel32DLL.NewProc("CreateJobObjectW")
	procSetInformationJobObject  = kernel32DLL.NewProc("SetInformationJobObject")
	procAssignProcessToJobObject = kernel32DLL.NewProc("AssignProcessToJobObject")
	procTerminateJobObject       = kernel32DLL.NewProc("TerminateJobObject")
)

type winIOCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type winJobObjectBasicLimitInfo struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type winJobObjectExtendedLimitInfo struct {
	BasicLimitInformation winJobObjectBasicLimitInfo
	IoInfo                winIOCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type osProcHandle struct {
	mu     sync.Mutex
	job    syscall.Handle
	closed bool
}

func init() {
	setWindowsRawCmdLine = func(cmd *exec.Cmd, cmdLine string) {
		if cmd.SysProcAttr == nil {
			cmd.SysProcAttr = &syscall.SysProcAttr{}
		}
		cmd.SysProcAttr.CmdLine = cmdLine
	}
}

func configureProcAttr(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags = winCreateNoWindow
}

// attachProcTree 在进程启动后创建匿名 Job Object（配置 KILL_ON_JOB_CLOSE）并绑定子进程。
func attachProcTree(cmd *exec.Cmd) *osProcHandle {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return &osProcHandle{closed: true}
	}
	job, err := createKillOnCloseJob()
	if err != nil {
		// 嵌套受限环境若禁止新建 Job Object，仍允许后续通过 taskkill /T /F 兜底回收。
		return &osProcHandle{closed: true}
	}
	h := &osProcHandle{job: job}
	ph, openErr := syscall.OpenProcess(winProcessSetQuota|winProcessTerminate, false, uint32(cmd.Process.Pid))
	if openErr != nil {
		return h
	}
	h.mu.Lock()
	if !h.closed && h.job != 0 {
		// 若进程已瞬间退出或位于不允嵌套作业中，交由 taskkill /T /F 兜底处理。
		_, _, _ = procAssignProcessToJobObject.Call(uintptr(h.job), uintptr(ph))
	}
	h.mu.Unlock()
	// 关闭临时进程句柄（仅用于绑定作业）。
	_ = syscall.CloseHandle(ph)
	return h
}

func createKillOnCloseJob() (syscall.Handle, error) {
	r1, _, callErr := procCreateJobObjectW.Call(0, 0)
	if r1 == 0 {
		return 0, callErr
	}
	job := syscall.Handle(r1)
	info := winJobObjectExtendedLimitInfo{
		BasicLimitInformation: winJobObjectBasicLimitInfo{
			LimitFlags: winJobObjectLimitKillOnJobClose,
		},
	}
	ok, _, setErr := procSetInformationJobObject.Call(
		uintptr(job),
		winJobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		unsafe.Sizeof(info),
	)
	runtime.KeepAlive(&info)
	if ok == 0 {
		// 配置失败时释放刚创建的匿名作业句柄。
		_ = syscall.CloseHandle(job)
		return 0, setErr
	}
	return job, nil
}

func (h *osProcHandle) terminateAndClose() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.closed && h.job != 0 {
		// 先终止整个 Job Object 内的子孙进程树，再标记并关闭句柄，杜绝并发句柄复用。
		_, _, _ = procTerminateJobObject.Call(uintptr(h.job), 1)
		h.closed = true
		job := h.job
		h.job = 0
		// 终止后释放作业句柄；已失效时忽略错误。
		_ = syscall.CloseHandle(job)
	}
	h.mu.Unlock()
}

func (h *osProcHandle) Close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if !h.closed && h.job != 0 {
		h.closed = true
		job := h.job
		h.job = 0
		// 正常退出清理阶段释放 Job Object 句柄。
		_ = syscall.CloseHandle(job)
	}
	h.mu.Unlock()
}

func terminateProcessTree(
	cmd *exec.Cmd,
	pid int,
	closeStdin func(),
	closeOutput func(),
	handle *osProcHandle,
	waitDone <-chan struct{},
	ioDone <-chan struct{},
	forceCh <-chan struct{},
	force bool,
) {
	if closeStdin != nil {
		closeStdin()
	}
	if !force {
		if waitWinChannelsWithGrace(waitDone, ioDone, forceCh, winStdinCloseGrace) {
			if handle != nil {
				handle.Close()
			}
			return
		}
	}
	if handle != nil {
		handle.terminateAndClose()
	}
	if pid > 0 {
		killCmd := exec.Command(windowsSystem32Binary(os.Getenv("SystemRoot"), "taskkill.exe"), "/PID", strconv.Itoa(pid), "/T", "/F")
		killCmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: winCreateNoWindow,
		}
		// taskkill 作为 Job Object 之外的整树兜底强杀；目标已退场时非零退出码可安全忽略。
		_ = killCmd.Run()
	}
	if cmd != nil && cmd.Process != nil {
		// 最后兜底直接终止主子进程句柄；已退场时忽略错误。
		_ = cmd.Process.Kill()
	}
	waitAfterForceKill(waitDone, ioDone, closeOutput)
}

func waitWinChannelsWithGrace(waitDone, ioDone, forceCh <-chan struct{}, grace time.Duration) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	if !waitWinOne(waitDone, forceCh, timer.C) {
		return false
	}
	return waitWinOne(ioDone, forceCh, timer.C)
}

func waitWinOne(target, forceCh <-chan struct{}, timeout <-chan time.Time) bool {
	select {
	case <-target:
		return true
	default:
	}
	select {
	case <-target:
		return true
	case <-forceCh:
		return false
	case <-timeout:
		return false
	}
}

func extractExitStatus(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), ""
	}
	return -1, ""
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	// 检测结束后关闭临时句柄。
	defer func() { _ = syscall.CloseHandle(h) }()
	ev, waitErr := syscall.WaitForSingleObject(h, 0)
	return waitErr == nil && ev == syscall.WAIT_TIMEOUT
}

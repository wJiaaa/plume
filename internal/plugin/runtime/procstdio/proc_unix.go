//go:build !windows

// proc_unix.go 实现 Unix 平台独立进程组配置、SIGSTOP 冻结防派生与整树强杀收割及退出状态提取。
package procstdio

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

const (
	unixStdinCloseGrace = 300 * time.Millisecond
	unixTermGrace       = 500 * time.Millisecond
	unixGroupPollStep   = 20 * time.Millisecond
)

type osProcHandle struct{}

func configureProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachProcTree(_ *exec.Cmd) *osProcHandle {
	return &osProcHandle{}
}

func (h *osProcHandle) Close() {}

// terminateProcessTree 按「关闭 stdin → 可选宽限 → SIGSTOP 冻结进程组 → SIGTERM → SIGCONT → 宽限 → SIGKILL」
// 回收整个子孙进程树，并等待 OS Wait() 与管道排空完成作为真实退出证明。
func terminateProcessTree(
	cmd *exec.Cmd,
	pid int,
	closeStdin func(),
	_ *osProcHandle,
	waitDone <-chan struct{},
	ioDone <-chan struct{},
	forceCh <-chan struct{},
	force bool,
) {
	if closeStdin != nil {
		closeStdin()
	}
	if isClosed(waitDone) && isClosed(ioDone) && !processGroupAlive(pid) {
		return
	}

	if !force {
		if waitChannelsWithGrace(waitDone, ioDone, forceCh, unixStdinCloseGrace) && !processGroupAlive(pid) {
			return
		}
	}

	if force || isClosed(forceCh) {
		forceKillUnixGroup(cmd, pid)
		<-waitDone
		<-ioDone
		return
	}

	// 先向整个进程组发送 SIGSTOP 冻结，阻止父子进程在收割期间继续派生新后代，再投递 SIGTERM 并恢复处理。
	signalProcessGroup(pid, syscall.SIGSTOP)
	signalProcessGroup(pid, syscall.SIGTERM)
	signalProcessGroup(pid, syscall.SIGCONT)

	if waitGroupExitWithGrace(pid, waitDone, ioDone, forceCh, unixTermGrace) {
		return
	}

	forceKillUnixGroup(cmd, pid)
	<-waitDone
	<-ioDone
}

func forceKillUnixGroup(cmd *exec.Cmd, pid int) {
	if pid > 0 {
		signalProcessGroup(pid, syscall.SIGSTOP)
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) && cmd != nil && cmd.Process != nil {
			// 兜底直接向主子进程发 SIGKILL；进程已退场时返回错误可安全忽略。
			_ = cmd.Process.Kill()
		}
		return
	}
	if cmd != nil && cmd.Process != nil {
		// 仅在无有效 pgid 时退回单进程强杀。
		_ = cmd.Process.Kill()
	}
}

func signalProcessGroup(pgid int, sig syscall.Signal) {
	if pgid <= 0 {
		return
	}
	// 忽略 ESRCH（目标进程组已清空），其余错误由后续 SIGKILL 兜底处理。
	_ = syscall.Kill(-pgid, sig)
}

func processGroupAlive(pgid int) bool {
	if pgid <= 0 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func waitChannelsWithGrace(waitDone, ioDone, forceCh <-chan struct{}, grace time.Duration) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	if !waitOne(waitDone, forceCh, timer.C) {
		return false
	}
	return waitOne(ioDone, forceCh, timer.C)
}

func waitGroupExitWithGrace(pgid int, waitDone, ioDone, forceCh <-chan struct{}, grace time.Duration) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	if !waitOne(waitDone, forceCh, timer.C) {
		return false
	}
	if !waitOne(ioDone, forceCh, timer.C) {
		return false
	}
	if !processGroupAlive(pgid) {
		return true
	}
	ticker := time.NewTicker(unixGroupPollStep)
	defer ticker.Stop()
	for {
		select {
		case <-forceCh:
			return false
		case <-timer.C:
			return !processGroupAlive(pgid)
		case <-ticker.C:
			if !processGroupAlive(pgid) {
				return true
			}
		}
	}
}

func waitOne(target, forceCh <-chan struct{}, timeout <-chan time.Time) bool {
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

func isClosed(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func extractExitStatus(err error) (int, string) {
	if err == nil {
		return 0, ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return -1, unixSignalName(ws.Signal())
		}
		return exitErr.ExitCode(), ""
	}
	return -1, ""
}

func unixSignalName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	case syscall.SIGABRT:
		return "SIGABRT"
	case syscall.SIGPIPE:
		return "SIGPIPE"
	case syscall.SIGSEGV:
		return "SIGSEGV"
	default:
		return fmt.Sprintf("SIG%d", int(sig))
	}
}

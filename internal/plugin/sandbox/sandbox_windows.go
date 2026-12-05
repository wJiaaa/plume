//go:build windows

// sandbox_windows.go 实现 Windows 零 cgo Job Object（内存/进程数/随父回收强限）外部插件隔离启动器。
package sandbox

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

type windowsJobLauncher struct {
	extraEnv []string
}

func newPlatformLauncher(opts Options) pluginhost.SandboxLauncher {
	// 预先探活 Job Object API，确保当前 Windows 宿主支持创建并配置扩展限额 Job。
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return unavailableLauncher{reason: fmt.Sprintf("Windows JobObject unavailable: %v", err)}
	}
	_ = windows.CloseHandle(job)
	return &windowsJobLauncher{extraEnv: append([]string(nil), opts.ExtraEnv...)}
}

func (l *windowsJobLauncher) Available() bool { return l != nil }

func (l *windowsJobLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	if !l.Available() {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "Windows sandbox launcher unavailable")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stagedReal, tempReal, err := validateImageAndPolicy(img, policy)
	if err != nil {
		return nil, err
	}

	job, err := createWindowsSandboxJob(policy)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("create Windows sandbox job: %v", err))
	}

	cmd := exec.Command(stagedReal)
	cmd.Dir = tempReal
	cmd.Env = buildMinimalEnv(img, tempReal, l.extraEnv)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}

	assign := func(pid int) error {
		proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
		if err != nil {
			return fmt.Errorf("open child process: %w", err)
		}
		defer func() { _ = windows.CloseHandle(proc) }()
		if err := windows.AssignProcessToJobObject(job, proc); err != nil {
			return fmt.Errorf("assign child to job object: %w", err)
		}
		return nil
	}

	killJob := func(_ int) error {
		if err := windows.TerminateJobObject(job, 1); err != nil {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return err
		}
		return nil
	}
	closeJob := func() {
		_ = windows.CloseHandle(job)
	}

	child, err := startWithPipes(cmd, killJob, assign, closeJob)
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("launch Windows sandboxed plugin: %v", err))
	}
	return child, nil
}

func createWindowsSandboxJob(policy pluginhost.LaunchPolicy) (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if !policy.AllowSubprocs {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
		info.BasicLimitInformation.ActiveProcessLimit = 1
	}
	if policy.MaxMemoryBytes > 0 {
		info.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PROCESS_MEMORY
		info.ProcessMemoryLimit = uintptr(policy.MaxMemoryBytes)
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

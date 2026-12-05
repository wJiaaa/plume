//go:build windows

// sandbox_windows.go 封装 Windows 零 cgo Job Object 互斥句柄管理；
// 由于仅 Job Object 尚不能提供完整的文件系统（AppContainer ACL）与网络隔离，
// 遵循 process_staging.go 严格的 fail-closed 契约，生产默认返回 unavailableLauncher（零 PID），
// 绝不在缺失 FS/网络隔离边界时放行不受控用户态子进程。
package sandbox

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	pluginhost "plume/internal/plugin/host"
)

func newPlatformLauncher(_ Options) pluginhost.SandboxLauncher {
	return unavailableLauncher{
		reason: "Windows AppContainer filesystem/network isolation backend is not enabled in this build (fail-closed)",
	}
}

// safeJobHandle 以互斥锁保证 Windows Job Object 的 Terminate 与 Close 严格互斥且仅关闭一次，
// 彻底杜绝 Double-CloseHandle 与句柄复用 UAF。
type safeJobHandle struct {
	mu     sync.Mutex
	handle windows.Handle
	closed bool
}

func newWindowsSandboxJob(policy pluginhost.LaunchPolicy) (*safeJobHandle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	return &safeJobHandle{handle: job}, nil
}

func (j *safeJobHandle) Terminate(exitCode uint32) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}
	return windows.TerminateJobObject(j.handle, exitCode)
}

func (j *safeJobHandle) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.handle == 0 {
		return nil
	}
	j.closed = true
	h := j.handle
	j.handle = 0
	return windows.CloseHandle(h)
}

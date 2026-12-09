//go:build windows

// sandbox_windows.go 实现 Windows 零 cgo AppContainer + Restricted Capability + ACL + Job Object 硬沙箱启动器，
// 同时支持 RuntimeNativeBin 与托管 RuntimeNode，挂起态原子挂入 Job Object 后再恢复执行，绝不降级裸进程。
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

type windowsAppContainerLauncher struct {
	extraEnv []string
	apiErr   error
}

func newPlatformLauncher(opts Options) pluginhost.SandboxLauncher {
	return &windowsAppContainerLauncher{
		extraEnv: append([]string(nil), opts.ExtraEnv...),
		apiErr:   probeAppContainerAPIs(),
	}
}

func (l *windowsAppContainerLauncher) Available() bool { return l != nil && l.apiErr == nil }

func isoErr(op string, err error) error {
	return pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("%s: %v", op, err))
}

func (l *windowsAppContainerLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	if l == nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "Windows AppContainer isolation backend is unavailable")
	}
	if l.apiErr != nil {
		return nil, isoErr("Windows AppContainer isolation backend unavailable", l.apiErr)
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stagedReal, tempReal, err := validateImageAndPolicy(img, policy)
	if err != nil {
		return nil, err
	}
	nodeReal, dataReal, err := resolveNodeAndDataPaths(img, policy)
	if err != nil {
		return nil, err
	}
	rt := resolveEffectiveRuntime(img, policy)
	exePath, _, cmdLine, err := buildWindowsLaunchCommand(rt, stagedReal, nodeReal, policy)
	if err != nil {
		return nil, err
	}
	pluginID := strings.TrimSpace(policy.PluginID)
	if pluginID == "" {
		pluginID = strings.TrimSpace(img.PluginID)
	}
	if pluginID == "" {
		return nil, pluginapi.NewError(pluginapi.CodeUntrusted, "pluginID is required for Windows AppContainer isolation")
	}
	_, sid, err := deriveAppContainerProfile(pluginID)
	if err != nil {
		return nil, isoErr("derive AppContainer profile", err)
	}
	defer freeAppContainerSID(sid)
	if err := grantAppContainerDirs(sid, rt, stagedReal, nodeReal, tempReal, dataReal); err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
	}
	secCaps, cleanupSecCaps, err := buildSecurityCapabilities(sid, policy.AllowNetwork)
	if err != nil {
		return nil, isoErr("build AppContainer security capabilities", err)
	}
	defer cleanupSecCaps()
	job, err := newWindowsSandboxJob(policy)
	if err != nil {
		return nil, isoErr("create Windows Job Object", err)
	}
	env := buildWindowsMinimalEnv(img, tempReal, rt, policy, l.extraEnv)
	child, err := launchAppContainerProcess(ctx, exePath, cmdLine, tempReal, env, secCaps, job)
	if err != nil {
		_ = job.Close()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, isoErr("launch Windows AppContainer sandbox", err)
	}
	return child, nil
}

type aclGrant struct {
	label, dir string
	write      bool
}

func grantAppContainerDirs(sid *windows.SID, rt pluginapi.RuntimeKind, stagedReal, nodeReal, tempReal, dataReal string) error {
	stagedDir := filepath.Dir(stagedReal)
	grants := []aclGrant{{"staged dir", stagedDir, false}, {"temp dir", tempReal, true}}
	if rt == pluginapi.RuntimeNode {
		if nodeDir := filepath.Dir(nodeReal); !strings.EqualFold(nodeDir, stagedDir) {
			grants = append(grants, aclGrant{"managed node dir", nodeDir, false})
		}
	}
	if dataReal != "" && !strings.EqualFold(dataReal, tempReal) {
		grants = append(grants, aclGrant{"plugin data dir", dataReal, true})
	}
	for _, g := range grants {
		if err := grantAppContainerACL(g.dir, sid, g.write); err != nil {
			return fmt.Errorf("grant %s ACL: %w", g.label, err)
		}
	}
	return nil
}

func resolveEffectiveRuntime(img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) pluginapi.RuntimeKind {
	if policy.Runtime != "" {
		return policy.Runtime
	}
	if img.Runtime != "" {
		return img.Runtime
	}
	return pluginapi.RuntimeNativeBin
}

// buildWindowsLaunchCommand 构造受控可执行目标与转义命令行：
// native-bin 直接执行 staged 二进制；node 强制附带 --jitless、内存上限与禁原生扩展参数。
func buildWindowsLaunchCommand(rt pluginapi.RuntimeKind, stagedReal, nodeReal string, policy pluginhost.LaunchPolicy) (string, []string, string, error) {
	switch rt {
	case pluginapi.RuntimeNativeBin:
		if strings.TrimSpace(stagedReal) == "" {
			return "", nil, "", pluginapi.NewError(pluginapi.CodeUntrusted, "staged binary path is empty")
		}
		args := []string{stagedReal}
		return stagedReal, args, windows.ComposeCommandLine(args), nil
	case pluginapi.RuntimeNode:
		if strings.TrimSpace(nodeReal) == "" {
			return "", nil, "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "managed node runtime path is empty")
		}
		if strings.TrimSpace(stagedReal) == "" {
			return "", nil, "", pluginapi.NewError(pluginapi.CodeUntrusted, "staged node script path is empty")
		}
		args := []string{
			nodeReal, "--jitless", fmt.Sprintf("--max-old-space-size=%d", resolveWindowsMemoryMB(policy)),
			"--no-addons", "--disallow-code-generation-from-strings", stagedReal,
		}
		return nodeReal, args, windows.ComposeCommandLine(args), nil
	default:
		return "", nil, "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("unsupported plugin runtime %q", rt))
	}
}

func buildWindowsMinimalEnv(img pluginhost.VerifiedImage, tempReal string, rt pluginapi.RuntimeKind, policy pluginhost.LaunchPolicy, extra []string) []string {
	env := append(appendPolicyLocaleEnv(buildMinimalEnv(img, tempReal, extra), policy), "APPDATA="+tempReal, "LOCALAPPDATA="+tempReal)
	for _, key := range []string{"SystemRoot", "SystemDrive"} {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" && !hasControlChar(val) {
			env = append(env, key+"="+val)
		}
	}
	if rt == pluginapi.RuntimeNativeBin {
		env = append(env, fmt.Sprintf("GOMEMLIMIT=%dB", resolveWindowsMemoryBytes(policy)))
	}
	return env
}

// buildWindowsEnvBlock 按 CREATE_UNICODE_ENVIRONMENT 要求对环境变量去重、
// 按键名大小写不敏感排序并编码为双 NUL 终止 UTF-16 环境块。
func buildWindowsEnvBlock(env []string) ([]uint16, error) {
	byKey := make(map[string]string, len(env))
	for _, kv := range env {
		if strings.IndexByte(kv, 0) >= 0 {
			continue
		}
		if k, _, ok := strings.Cut(kv, "="); ok && strings.TrimSpace(k) != "" {
			byKey[strings.ToUpper(k)] = kv
		}
	}
	if len(byKey) == 0 {
		return []uint16{0, 0}, nil
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	block := make([]uint16, 0, len(keys)*32+1)
	for _, k := range keys {
		u, err := windows.UTF16FromString(byKey[k])
		if err != nil {
			return nil, fmt.Errorf("encode env entry: %w", err)
		}
		block = append(block, u...)
	}
	return append(block, 0), nil
}

func closeOSFiles(files ...*os.File) {
	for _, f := range files {
		if f != nil {
			_ = f.Close()
		}
	}
}

func createStdioPipes() (pipes [6]*os.File, err error) {
	for i := 0; i < 6; i += 2 {
		r, w, perr := os.Pipe()
		if perr != nil {
			closeOSFiles(pipes[:i]...)
			return pipes, perr
		}
		pipes[i], pipes[i+1] = r, w
	}
	return pipes, nil
}

func launchAppContainerProcess(
	ctx context.Context,
	exePath, cmdLine, workDir string,
	env []string,
	secCaps *securityCapabilities,
	job *safeJobHandle,
) (*windowsAppContainerChild, error) {
	p, err := createStdioPipes()
	if err != nil {
		return nil, fmt.Errorf("create stdio pipes: %w", err)
	}
	stdinR, stdinW := p[0], p[1]
	stdoutR, stdoutW := p[2], p[3]
	stderrR, stderrW := p[4], p[5]
	childClosed, succeeded := false, false
	closeChildEnds := func() {
		if !childClosed {
			childClosed = true
			closeOSFiles(stdinR, stdoutW, stderrW)
		}
	}
	defer func() {
		closeChildEnds()
		if !succeeded {
			closeOSFiles(stdinW, stdoutR, stderrR)
		}
	}()

	childHandles := []windows.Handle{windows.Handle(stdinR.Fd()), windows.Handle(stdoutW.Fd()), windows.Handle(stderrW.Fd())}
	for _, h := range childHandles {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return nil, fmt.Errorf("mark stdio handle inheritable: %w", err)
		}
	}
	if err := secCaps.attachInheritHandles(childHandles); err != nil {
		return nil, fmt.Errorf("attach stdio handle list: %w", err)
	}
	appPtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return nil, fmt.Errorf("encode executable path: %w", err)
	}
	cmdUTF16, err := windows.UTF16FromString(cmdLine)
	if err != nil {
		return nil, fmt.Errorf("encode command line: %w", err)
	}
	dirPtr, err := windows.UTF16PtrFromString(workDir)
	if err != nil {
		return nil, fmt.Errorf("encode working directory: %w", err)
	}
	envBlock, err := buildWindowsEnvBlock(env)
	if err != nil {
		return nil, err
	}

	si := windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{})), Flags: windows.STARTF_USESTDHANDLES,
			StdInput: childHandles[0], StdOutput: childHandles[1], StdErr: childHandles[2],
		},
		ProcThreadAttributeList: secCaps.attrList.List(),
	}
	var pi windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.CREATE_UNICODE_ENVIRONMENT
	createErr := windows.CreateProcess(appPtr, &cmdUTF16[0], nil, nil, true, flags, &envBlock[0], dirPtr, &si.StartupInfo, &pi)
	runtime.KeepAlive(si)
	runtime.KeepAlive(appPtr)
	runtime.KeepAlive(cmdUTF16)
	runtime.KeepAlive(dirPtr)
	runtime.KeepAlive(envBlock)
	closeChildEnds()
	if createErr != nil {
		return nil, fmt.Errorf("CreateProcessW: %w", createErr)
	}

	abortSpawn := func(cause error) error {
		_ = job.Terminate(1)
		_ = windows.TerminateProcess(pi.Process, 1)
		_ = windows.CloseHandle(pi.Thread)
		_ = windows.CloseHandle(pi.Process)
		return cause
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, abortSpawn(ctx.Err())
	}
	// 先将挂起态进程绑定到 Job Object 再 ResumeThread，彻底消除挂入前的逃逸竞态窗口。
	if err := job.AssignProcess(pi.Process); err != nil {
		return nil, abortSpawn(fmt.Errorf("AssignProcessToJobObject: %w", err))
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		return nil, abortSpawn(fmt.Errorf("ResumeThread: %w", err))
	}
	_ = windows.CloseHandle(pi.Thread)
	succeeded = true
	return &windowsAppContainerChild{
		pid: int(pi.ProcessId), stdin: stdinW, stdout: stdoutR, stderr: stderrR,
		procHandle: pi.Process, job: job,
	}, nil
}

type windowsAppContainerChild struct {
	pid                   int
	stdin, stdout, stderr *os.File
	procMu                sync.Mutex
	procHandle            windows.Handle
	procClosed            bool
	job                   *safeJobHandle
	waitOnce              sync.Once
	waitErr               error
}

func (c *windowsAppContainerChild) PID() int              { return c.pid }
func (c *windowsAppContainerChild) Stdin() io.WriteCloser { return c.stdin }
func (c *windowsAppContainerChild) Stdout() io.ReadCloser { return c.stdout }
func (c *windowsAppContainerChild) Stderr() io.ReadCloser { return c.stderr }

func (c *windowsAppContainerChild) Kill() error {
	var jobErr, procErr error
	if c.job != nil {
		jobErr = c.job.Terminate(1)
	}
	c.procMu.Lock()
	if !c.procClosed && c.procHandle != 0 {
		procErr = windows.TerminateProcess(c.procHandle, 1)
		if procErr != nil {
			if ev, werr := windows.WaitForSingleObject(c.procHandle, 0); (werr == nil && ev == windows.WAIT_OBJECT_0) || (c.job != nil && jobErr == nil) {
				// 进程已退出或 Job Object 已成功下发终止，忽略退场瞬间的 ERROR_ACCESS_DENIED。
				procErr = nil
			}
		}
	}
	c.procMu.Unlock()
	if jobErr != nil && procErr != nil {
		return fmt.Errorf("terminate job (%v) and process (%v)", jobErr, procErr)
	}
	if procErr != nil {
		return procErr
	}
	return jobErr
}

func (c *windowsAppContainerChild) Wait() error {
	c.waitOnce.Do(func() {
		c.procMu.Lock()
		h, closed := c.procHandle, c.procClosed
		c.procMu.Unlock()
		var waitErr error
		if !closed && h != 0 {
			ev, err := windows.WaitForSingleObject(h, windows.INFINITE)
			switch {
			case err != nil:
				waitErr = fmt.Errorf("WaitForSingleObject: %w", err)
			case ev != windows.WAIT_OBJECT_0:
				waitErr = fmt.Errorf("WaitForSingleObject returned unexpected event %d", ev)
			default:
				var exitCode uint32
				if err := windows.GetExitCodeProcess(h, &exitCode); err != nil {
					waitErr = fmt.Errorf("GetExitCodeProcess: %w", err)
				} else if exitCode != 0 {
					waitErr = fmt.Errorf("process exited with status %d", exitCode)
				}
			}
			c.procMu.Lock()
			if !c.procClosed && c.procHandle == h {
				c.procClosed, c.procHandle = true, 0
				_ = windows.CloseHandle(h)
			}
			c.procMu.Unlock()
		}
		if c.job != nil {
			_ = c.job.Close()
		}
		c.waitErr = waitErr
	})
	return c.waitErr
}

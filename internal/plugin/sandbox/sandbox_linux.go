//go:build linux

// sandbox_linux.go 实现 Linux bubblewrap (bwrap) 命名空间、只读根挂载与零 cgo seccomp-bpf 外部插件隔离启动器；
// 当宿主未安装 bwrap 或当前架构无法构造 seccomp 过滤器时严格 fail-closed 返回 isolation_unavailable。
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const (
	defaultLinuxMaxOpenFiles      = 256
	minLinuxMaxOpenFiles          = 32
	defaultLinuxMaxMemBytes       = 512 * 1024 * 1024
	minLinuxDataLimitBytes        = 64 * 1024 * 1024
	defaultLinuxNodeMaxOldSpaceMB = 256
	minLinuxNodeMaxOldSpaceMB     = 64
	maxLinuxNodeMaxOldSpaceMB     = 512
)

type linuxBwrapLauncher struct {
	bwrapPath string
	extraEnv  []string
}

func newPlatformLauncher(opts Options) pluginhost.SandboxLauncher {
	bw := strings.TrimSpace(opts.BwrapPath)
	if bw == "" {
		found, err := exec.LookPath("bwrap")
		if err != nil {
			return unavailableLauncher{reason: "Linux bubblewrap (bwrap) not found in PATH"}
		}
		bw = found
	}
	info, err := os.Stat(bw)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return unavailableLauncher{reason: fmt.Sprintf("Linux bubblewrap unavailable at %s", bw)}
	}
	return &linuxBwrapLauncher{
		bwrapPath: bw,
		extraEnv:  append([]string(nil), opts.ExtraEnv...),
	}
}

func (l *linuxBwrapLauncher) Available() bool {
	if l == nil || l.bwrapPath == "" {
		return false
	}
	info, err := os.Stat(l.bwrapPath)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func (l *linuxBwrapLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	if !l.Available() {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "Linux bubblewrap (bwrap) is unavailable")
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
	rt := policy.Runtime
	if rt == "" {
		rt = img.Runtime
	}

	seccompBPF, err := BuildSeccompBPF(runtime.GOARCH, policy.AllowNetwork, policy.AllowSubprocs)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("build Linux seccomp filter: %v", err))
	}
	seccompR, err := openSeccompPipe(seccompBPF)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
	}
	// 子进程经 ExtraFiles 继承独立 fd 3；父端读句柄在启动返回（无论成败）后立即关闭防泄漏。
	defer func() { _ = seccompR.Close() }()

	args := buildLinuxBwrapArgs(stagedReal, tempReal, nodeReal, dataReal, rt, policy)
	cmd := buildLinuxSandboxedCmd(l.bwrapPath, args, policy)
	cmd.Dir = tempReal
	cmd.Env = appendPolicyLocaleEnv(appendLinuxResourceEnv(buildMinimalEnv(img, tempReal, l.extraEnv), policy), policy)
	cmd.ExtraFiles = []*os.File{seccompR}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	killPG := func(pid int) error {
		if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			if cmd.Process != nil {
				return cmd.Process.Kill()
			}
			return err
		}
		return nil
	}
	child, err := startWithPipes(cmd, killPG, func(_ int) error {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}, nil)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("launch Linux bwrap sandbox: %v", err))
	}
	return child, nil
}

// openSeccompPipe 将静态 seccomp-bpf 字节码写入匿名管道并预先关闭写端，
// 确保 bwrap 读取 fd 3 时能一次读完并立即收到 EOF，避免父子进程阻塞。
func openSeccompPipe(bpf []byte) (*os.File, error) {
	if len(bpf) == 0 || len(bpf)%bpfInsnBytes != 0 {
		return nil, fmt.Errorf("invalid seccomp BPF bytecode length: %d", len(bpf))
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create seccomp pipe: %w", err)
	}
	if _, err := w.Write(bpf); err != nil {
		_ = w.Close()
		_ = r.Close()
		return nil, fmt.Errorf("write seccomp BPF to pipe: %w", err)
	}
	if err := w.Close(); err != nil {
		_ = r.Close()
		return nil, fmt.Errorf("close seccomp pipe writer: %w", err)
	}
	return r, nil
}

func buildLinuxBwrapArgs(stagedReal, tempReal, nodeReal, dataReal string, rt pluginapi.RuntimeKind, policy pluginhost.LaunchPolicy) []string {
	args := []string{
		"--unshare-all",
		"--die-with-parent",
		"--new-session",
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
		"--seccomp", "3",
	}
	if policy.AllowNetwork {
		args = append(args, "--share-net")
	}
	// 仅只读绑定动态库最小路径，绝不整目录挂载 /usr 暴露 /usr/bin/* 外部解释器。
	for _, roDir := range []string{"/lib", "/lib64", "/usr/lib", "/usr/lib64", "/etc/ld.so.cache"} {
		if _, err := os.Stat(roDir); err == nil {
			args = append(args, "--ro-bind", roDir, roDir)
		}
	}
	if policy.AllowNetwork {
		for _, netFile := range []string{"/etc/resolv.conf", "/etc/hosts", "/etc/ssl/certs"} {
			if _, err := os.Stat(netFile); err == nil {
				args = append(args, "--ro-bind", netFile, netFile)
			}
		}
	}
	args = append(args, "--bind", tempReal, tempReal)
	if dataReal != "" {
		args = append(args, "--bind", dataReal, dataReal)
	}

	if rt == pluginapi.RuntimeNode {
		stagedDir := filepath.Dir(stagedReal)
		args = append(args, "--ro-bind", nodeReal, nodeReal)
		if stagedDir != "/" && stagedDir != "" {
			args = append(args, "--ro-bind", stagedDir, stagedDir)
		} else {
			args = append(args, "--ro-bind", stagedReal, stagedReal)
		}
		memMB := resolveLinuxNodeMaxOldSpaceMB(policy.MaxMemoryBytes)
		args = append(args,
			"--chdir", tempReal,
			"--",
			nodeReal,
			"--jitless",
			fmt.Sprintf("--max-old-space-size=%d", memMB),
			"--no-addons",
			"--disallow-code-generation-from-strings",
			stagedReal,
		)
		return args
	}

	args = append(args,
		"--ro-bind", stagedReal, "/plugin-bin",
		"--chdir", tempReal,
		"--",
		"/plugin-bin",
	)
	return args
}

func resolveLinuxNodeMaxOldSpaceMB(maxMemoryBytes int64) int {
	if maxMemoryBytes <= 0 {
		return defaultLinuxNodeMaxOldSpaceMB
	}
	mb := int(maxMemoryBytes / (1024 * 1024))
	if mb < minLinuxNodeMaxOldSpaceMB {
		return minLinuxNodeMaxOldSpaceMB
	}
	if mb > maxLinuxNodeMaxOldSpaceMB {
		return maxLinuxNodeMaxOldSpaceMB
	}
	return mb
}

// buildLinuxSandboxedCmd 在进入 bwrap 前通过 /bin/sh 原地 exec 施加 RLIMIT_NOFILE 与 RLIMIT_DATA 硬上限，
// 全参数经 "$@" 透传（零 shell 拼接）并完整保留 ExtraFiles 继承的 fd 3 seccomp 管道。
func buildLinuxSandboxedCmd(bwrapPath string, bwrapArgs []string, policy pluginhost.LaunchPolicy) *exec.Cmd {
	nofile := resolveLinuxMaxOpenFiles(policy.MaxOpenFiles)
	dataKiB := resolveLinuxDataLimitKiB(policy.MaxMemoryBytes)
	var limits []string
	if nofile > 0 {
		limits = append(limits, fmt.Sprintf("ulimit -n %d", nofile))
	}
	if dataKiB > 0 {
		limits = append(limits, fmt.Sprintf("ulimit -d %d", dataKiB))
	}
	if len(limits) > 0 {
		if info, err := os.Stat("/bin/sh"); err == nil && !info.IsDir() {
			script := strings.Join(limits, " && ") + ` && exec "$@"`
			shArgs := make([]string, 0, 4+len(bwrapArgs))
			shArgs = append(shArgs, "-c", script, "--", bwrapPath)
			shArgs = append(shArgs, bwrapArgs...)
			return exec.Command("/bin/sh", shArgs...)
		}
	}
	return exec.Command(bwrapPath, bwrapArgs...)
}

func resolveLinuxMaxOpenFiles(requested int) uint64 {
	target := uint64(defaultLinuxMaxOpenFiles)
	if requested > 0 {
		target = uint64(requested)
		if target < minLinuxMaxOpenFiles {
			target = minLinuxMaxOpenFiles
		}
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Max > 0 && target > rl.Max {
		target = rl.Max
	}
	return target
}

func resolveLinuxDataLimitKiB(maxMemoryBytes int64) uint64 {
	mem := maxMemoryBytes
	if mem <= 0 {
		mem = defaultLinuxMaxMemBytes
	}
	if mem < minLinuxDataLimitBytes {
		mem = minLinuxDataLimitBytes
	}
	kib := (uint64(mem) + 1023) / 1024
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &rl); err == nil && rl.Max > 0 {
		maxKiB := rl.Max / 1024
		if maxKiB == 0 {
			return 0
		}
		if kib > maxKiB {
			kib = maxKiB
		}
	}
	return kib
}

// appendLinuxResourceEnv 对 native-bin 与 node 统一注入 GOMEMLIMIT=<bytes>B（与 Darwin/Windows 对齐）。
func appendLinuxResourceEnv(env []string, policy pluginhost.LaunchPolicy) []string {
	memLimit := policy.MaxMemoryBytes
	if memLimit <= 0 {
		memLimit = defaultLinuxMaxMemBytes
	}
	return append(env, fmt.Sprintf("GOMEMLIMIT=%dB", memLimit))
}

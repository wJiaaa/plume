//go:build linux

// sandbox_linux.go 实现 Linux bubblewrap (bwrap) 命名空间与只读根挂载外部插件隔离启动器；
// 当宿主未安装 bwrap 时严格 fail-closed 返回 isolation_unavailable。
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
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

	// Linux 当前未挂载 seccomp BPF 限制 fork/exec 与 cgroup 内存/FD 配额；
	// 在策略要求禁止子进程或配额强限且缺少完整 seccomp 支撑时，严格 fail-closed 拒绝启动。
	if !policy.AllowSubprocs {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "Linux sandbox requires seccomp enforcement for AllowSubprocs=false")
	}
	args := buildLinuxBwrapArgs(stagedReal, tempReal, policy)
	cmd := exec.Command(l.bwrapPath, args...)
	cmd.Dir = tempReal
	cmd.Env = buildMinimalEnv(img, tempReal, l.extraEnv)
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

func buildLinuxBwrapArgs(stagedReal, tempReal string, policy pluginhost.LaunchPolicy) []string {
	args := []string{
		"--unshare-all",
		"--die-with-parent",
		"--new-session",
		"--proc", "/proc",
		"--dev", "/dev",
		"--tmpfs", "/tmp",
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
	args = append(args,
		"--ro-bind", stagedReal, "/plugin-bin",
		"--bind", tempReal, tempReal,
		"--chdir", tempReal,
		"--",
		"/plugin-bin",
	)
	return args
}

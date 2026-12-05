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
	child, err := startWithPipes(cmd, killPG, nil, nil)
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
	for _, roDir := range []string{"/usr", "/lib", "/lib64", "/etc/ld.so.cache"} {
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

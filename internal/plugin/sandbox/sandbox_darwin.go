//go:build darwin

// sandbox_darwin.go 实现 macOS Seatbelt (sandbox-exec) 最小权限外部插件隔离启动器。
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

const (
	defaultDarwinSeatbeltPath = "/usr/bin/sandbox-exec"
	defaultDarwinMaxOpenFiles = 256
	minDarwinMaxOpenFiles     = 32
	defaultDarwinMaxMemBytes  = 512 * 1024 * 1024
)

type darwinSeatbeltLauncher struct {
	seatbeltPath string
	extraEnv     []string
}

func newPlatformLauncher(opts Options) pluginhost.SandboxLauncher {
	sb := strings.TrimSpace(opts.SeatbeltPath)
	if sb == "" {
		sb = defaultDarwinSeatbeltPath
	}
	info, err := os.Stat(sb)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return unavailableLauncher{reason: fmt.Sprintf("macOS sandbox-exec unavailable at %s", sb)}
	}
	return &darwinSeatbeltLauncher{
		seatbeltPath: sb,
		extraEnv:     append([]string(nil), opts.ExtraEnv...),
	}
}

func (l *darwinSeatbeltLauncher) Available() bool {
	if l == nil || l.seatbeltPath == "" {
		return false
	}
	info, err := os.Stat(l.seatbeltPath)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func (l *darwinSeatbeltLauncher) Launch(ctx context.Context, img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	if !l.Available() {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "macOS sandbox-exec is unavailable")
	}
	if ctx != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	stagedReal, tempReal, err := validateImageAndPolicy(img, policy)
	if err != nil {
		return nil, err
	}
	profile, err := buildDarwinSBPLProfile(stagedReal, tempReal, policy)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, err.Error())
	}

	cmd := buildDarwinSandboxedCmd(l.seatbeltPath, profile, stagedReal, policy)
	cmd.Dir = tempReal
	cmd.Env = appendDarwinResourceEnv(buildMinimalEnv(img, tempReal, l.extraEnv), policy)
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
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("launch macOS Seatbelt sandbox: %v", err))
	}
	return child, nil
}

// buildDarwinSBPLProfile 构造严格默认拒绝的 Seatbelt SBPL 策略：
// 仅开放单 staged 不可变二进制只读执行与专属 TempDir 读写；
// 显式阻断敏感 XPC/Mach 服务、禁止读取 /private/etc/passwd、禁止对 /Users 与外部临时目录做 file-read* 或 file-read-metadata 枚举、
// 默认拒绝网络与派生子进程。
func buildDarwinSBPLProfile(stagedReal, tempReal string, policy pluginhost.LaunchPolicy) (string, error) {
	escStaged, err := escapeSBPLString(stagedReal)
	if err != nil {
		return "", err
	}
	escTemp, err := escapeSBPLString(tempReal)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(deny default)\n")
	b.WriteString("(import \"system.sb\")\n")
	b.WriteString("(deny mach-lookup (xpc-service-name-prefix \"\"))\n")
	b.WriteString("(deny mach-lookup\n")
	b.WriteString("  (global-name-prefix \"com.apple.cfprefsd\")\n")
	b.WriteString("  (local-name-prefix \"com.apple.cfprefsd\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.system.opendirectoryd\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.opendirectoryd\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.system.DirectoryService\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.DirectoryService\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.trustd\")\n")
	b.WriteString("  (global-name-prefix \"com.apple.runningboard\"))\n")
	b.WriteString("(deny ipc-posix-shm-read* (ipc-posix-name-prefix \"apple.cfprefs.\"))\n")
	b.WriteString("(deny file-read* (literal \"/private/etc/passwd\") (literal \"/etc/passwd\"))\n")
	b.WriteString("(deny file-read*\n")
	b.WriteString("  (subpath \"/Users\")\n")
	b.WriteString("  (subpath \"/private/var/folders\")\n")
	b.WriteString("  (subpath \"/private/tmp\")\n")
	b.WriteString("  (subpath \"/tmp\")\n")
	b.WriteString("  (subpath \"/private/var/tmp\")\n")
	b.WriteString("  (subpath \"/var/tmp\")\n")
	b.WriteString("  (subpath \"/Volumes\"))\n")
	b.WriteString("(deny file-read-metadata\n")
	b.WriteString("  (subpath \"/Users\")\n")
	b.WriteString("  (subpath \"/private/var/folders\")\n")
	b.WriteString("  (subpath \"/private/tmp\")\n")
	b.WriteString("  (subpath \"/tmp\")\n")
	b.WriteString("  (subpath \"/private/var/tmp\")\n")
	b.WriteString("  (subpath \"/var/tmp\")\n")
	b.WriteString("  (subpath \"/Volumes\"))\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(deny network*)\n")
	b.WriteString("(deny process-fork)\n")
	b.WriteString("(allow signal (target self))\n")
	b.WriteString("(allow process-info-pidinfo (target self))\n")
	b.WriteString("(allow file-read-metadata (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\") (subpath \"")
	b.WriteString(escTemp)
	b.WriteString("\"))\n")
	b.WriteString("(allow file-read* (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\"))\n")
	b.WriteString("(allow file-map-executable (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\"))\n")
	b.WriteString("(allow file-write-data (literal \"/dev/null\"))\n")
	b.WriteString("(allow file-read* (subpath \"")
	b.WriteString(escTemp)
	b.WriteString("\"))\n")
	b.WriteString("(allow file-write* (subpath \"")
	b.WriteString(escTemp)
	b.WriteString("\"))\n")
	b.WriteString("(allow process-exec (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\"))\n")
	if policy.AllowSubprocs {
		b.WriteString("(allow process-fork)\n")
		b.WriteString("(allow process-exec)\n")
	}
	if policy.AllowNetwork {
		b.WriteString("(allow network*)\n")
		b.WriteString("(allow file-read* (literal \"/private/etc/resolv.conf\") (literal \"/private/etc/hosts\"))\n")
	}
	return b.String(), nil
}

// buildDarwinSandboxedCmd 在进入 sandbox-exec 前通过 /bin/sh 原地 exec 施加 RLIMIT_NOFILE 硬上限（全参数经 "$@" 透传，零 shell 拼接）。
func buildDarwinSandboxedCmd(seatbeltPath, profile, stagedReal string, policy pluginhost.LaunchPolicy) *exec.Cmd {
	limit := resolveDarwinMaxOpenFiles(policy.MaxOpenFiles)
	if limit > 0 {
		if info, err := os.Stat("/bin/sh"); err == nil && !info.IsDir() {
			script := fmt.Sprintf("ulimit -n %d && exec \"$@\"", limit)
			return exec.Command("/bin/sh", "-c", script, "--", seatbeltPath, "-p", profile, stagedReal)
		}
	}
	return exec.Command(seatbeltPath, "-p", profile, stagedReal)
}

func resolveDarwinMaxOpenFiles(requested int) uint64 {
	target := uint64(defaultDarwinMaxOpenFiles)
	if requested > 0 {
		target = uint64(requested)
		if target < minDarwinMaxOpenFiles {
			target = minDarwinMaxOpenFiles
		}
	}
	var rl syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rl); err == nil && rl.Max > 0 && target > rl.Max {
		target = rl.Max
	}
	return target
}

func appendDarwinResourceEnv(env []string, policy pluginhost.LaunchPolicy) []string {
	memLimit := policy.MaxMemoryBytes
	if memLimit <= 0 {
		memLimit = defaultDarwinMaxMemBytes
	}
	return append(env, fmt.Sprintf("GOMEMLIMIT=%dB", memLimit))
}

func escapeSBPLString(raw string) (string, error) {
	if raw == "" || hasControlChar(raw) {
		return "", fmt.Errorf("invalid SBPL path")
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '\\' || ch == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(ch)
	}
	return b.String(), nil
}

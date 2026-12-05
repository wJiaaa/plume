//go:build darwin

// sandbox_darwin.go 实现 macOS Seatbelt (sandbox-exec) 最小权限外部插件隔离启动器。
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

const defaultDarwinSeatbeltPath = "/usr/bin/sandbox-exec"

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

	cmd := exec.Command(l.seatbeltPath, "-p", profile, stagedReal)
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
		return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("launch macOS Seatbelt sandbox: %v", err))
	}
	return child, nil
}

// buildDarwinSBPLProfile 构造严格默认拒绝的 Seatbelt SBPL 策略：
// 仅开放 staged 不可变二进制只读执行、系统共享库最小只读集与专属 TempDir 读写；
// 默认拒绝读取宿主 $HOME、拒绝网络、拒绝派生子进程。
func buildDarwinSBPLProfile(stagedReal, tempReal string, policy pluginhost.LaunchPolicy) (string, error) {
	escStaged, err := escapeSBPLString(stagedReal)
	if err != nil {
		return "", err
	}
	escStagedDir, err := escapeSBPLString(filepath.Dir(stagedReal))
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
	b.WriteString("(deny file-read* (subpath \"/Users\") (subpath \"/private/var/folders\"))\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(deny network*)\n")
	b.WriteString("(deny process-fork)\n")
	b.WriteString("(allow signal (target self))\n")
	b.WriteString("(allow process-info-pidinfo (target self))\n")
	b.WriteString("(allow file-read-metadata)\n")
	b.WriteString("(allow file-read*\n")
	b.WriteString("  (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\")\n")
	b.WriteString("  (subpath \"")
	b.WriteString(escStagedDir)
	b.WriteString("\"))\n")
	b.WriteString("(allow file-map-executable\n")
	b.WriteString("  (literal \"")
	b.WriteString(escStaged)
	b.WriteString("\")\n")
	b.WriteString("  (subpath \"")
	b.WriteString(escStagedDir)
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

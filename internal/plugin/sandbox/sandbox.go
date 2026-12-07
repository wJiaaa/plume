// Package sandbox 提供跨平台外部原生插件的 OS 隔离启动器后端：
// macOS 使用 Seatbelt (sandbox-exec) 最小权限 SBPL 策略；
// Linux 使用 bubblewrap (bwrap) 命名空间与只读挂载；
// Windows 使用零 cgo AppContainer + Restricted Capability + ACL + Job Object。
// 当宿主环境缺失可用 OS 隔离后端时，严格 fail-closed 返回 isolation_unavailable（零 PID），绝不降级裸 exec.Command。
package sandbox

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	pluginhost "plume/internal/plugin/host"
)

// Options 配置跨平台 OS 沙箱启动器的路径探测与受控环境策略。
type Options struct {
	// ForceUnavailable 为 true 时强制报告不可用并拒绝启动，用于降级演练与回归测试。
	ForceUnavailable bool
	// SeatbeltPath 覆盖 macOS sandbox-exec 路径（为空时默认 /usr/bin/sandbox-exec）。
	SeatbeltPath string
	// BwrapPath 覆盖 Linux bwrap 路径（为空时自动经 PATH 查找 bwrap）。
	BwrapPath string
	// ExtraEnv 附加受控白名单环境变量（自动过滤 DYLD_*/LD_* 等危险加载器变量）。
	ExtraEnv []string
}

// DefaultLauncher 返回面向当前操作系统的默认生产沙箱启动器。
func DefaultLauncher() pluginhost.SandboxLauncher {
	return NewLauncher(Options{})
}

// NewLauncher 根据给定选项构造跨平台 OS 隔离启动器；若平台不支持或后端不可用，返回严格拒绝型启动器。
func NewLauncher(opts Options) pluginhost.SandboxLauncher {
	if opts.ForceUnavailable {
		return unavailableLauncher{reason: "OS isolation backend disabled by policy"}
	}
	return newPlatformLauncher(opts)
}

type unavailableLauncher struct {
	reason string
}

func (u unavailableLauncher) Available() bool { return false }

func (u unavailableLauncher) Launch(_ context.Context, _ pluginhost.VerifiedImage, _ pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	msg := strings.TrimSpace(u.reason)
	if msg == "" {
		msg = "OS isolation backend is unavailable"
	}
	return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, msg)
}

func validateImageAndPolicy(img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (stagedReal, tempReal string, err error) {
	if strings.TrimSpace(img.StagedPath) == "" || !filepath.IsAbs(img.StagedPath) {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, "staged binary path must be absolute")
	}
	if hasControlChar(img.StagedPath) {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, "staged binary path contains control characters")
	}
	info, err := os.Lstat(img.StagedPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, "staged binary must be a regular non-symlink file")
	}
	stagedReal, err = filepath.EvalSymlinks(img.StagedPath)
	if err != nil || hasControlChar(stagedReal) {
		return "", "", pluginapi.NewError(pluginapi.CodeUntrusted, "failed to resolve staged binary path")
	}

	if strings.TrimSpace(policy.TempDir) == "" || !filepath.IsAbs(policy.TempDir) || hasControlChar(policy.TempDir) {
		return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "sandbox temp dir is invalid")
	}
	if err := os.MkdirAll(policy.TempDir, 0o700); err != nil {
		return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("create sandbox temp dir: %v", err))
	}
	tempInfo, err := os.Lstat(policy.TempDir)
	if err != nil || !tempInfo.IsDir() || tempInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "sandbox temp dir must be a real non-symlink directory")
	}
	tempReal, err = filepath.EvalSymlinks(policy.TempDir)
	if err != nil || hasControlChar(tempReal) {
		return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "failed to resolve sandbox temp dir")
	}
	return stagedReal, tempReal, nil
}

// resolveNodeAndDataPaths 校验并解析托管 Node 解释器与插件专属数据目录的规范真实路径（供三端沙箱复用）。
func resolveNodeAndDataPaths(img pluginhost.VerifiedImage, policy pluginhost.LaunchPolicy) (nodeReal, dataReal string, err error) {
	rt := policy.Runtime
	if rt == "" {
		rt = img.Runtime
	}
	if rt == pluginapi.RuntimeNode {
		nodePath := strings.TrimSpace(policy.NodeBinaryPath)
		if nodePath == "" || !filepath.IsAbs(nodePath) || hasControlChar(nodePath) {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "managed node runtime path is missing or invalid")
		}
		info, lerr := os.Lstat(nodePath)
		if lerr != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "managed node runtime must be a regular non-symlink binary")
		}
		nodeReal, err = filepath.EvalSymlinks(nodePath)
		if err != nil || hasControlChar(nodeReal) {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "failed to resolve managed node runtime path")
		}
	}
	if rawData := strings.TrimSpace(policy.PluginDataDir); rawData != "" {
		if !filepath.IsAbs(rawData) || hasControlChar(rawData) {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "plugin data dir must be an absolute path")
		}
		if mkErr := os.MkdirAll(rawData, 0o700); mkErr != nil {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, fmt.Sprintf("create plugin data dir: %v", mkErr))
		}
		dInfo, dErr := os.Lstat(rawData)
		if dErr != nil || !dInfo.IsDir() || dInfo.Mode()&os.ModeSymlink != 0 {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "plugin data dir must be a real non-symlink directory")
		}
		dataReal, err = filepath.EvalSymlinks(rawData)
		if err != nil || hasControlChar(dataReal) {
			return "", "", pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "failed to resolve plugin data dir")
		}
	}
	return nodeReal, dataReal, nil
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func buildMinimalEnv(img pluginhost.VerifiedImage, tempDir string, extra []string) []string {
	env := []string{
		"HOME=" + tempDir,
		"TMPDIR=" + tempDir,
		"TEMP=" + tempDir,
		"TMP=" + tempDir,
		"USERPROFILE=" + tempDir,
		"GOMAXPROCS=2",
		"PLUME_PLUGIN_ID=" + img.PluginID,
		"PLUME_PLUGIN_GENERATION=" + img.Generation,
	}
	for _, kv := range extra {
		if hasControlChar(kv) {
			continue
		}
		k, _, ok := strings.Cut(kv, "=")
		if !ok || strings.TrimSpace(k) == "" {
			continue
		}
		upper := strings.ToUpper(strings.TrimSpace(k))
		if isForbiddenExtraEnvKey(upper) {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func appendPolicyLocaleEnv(env []string, policy pluginhost.LaunchPolicy) []string {
	return append(env, pluginapi.EnvPluginLocale+"="+pluginapi.NormalizeLocale(policy.Locale))
}

func isForbiddenExtraEnvKey(upper string) bool {
	if strings.HasPrefix(upper, "DYLD_") || strings.HasPrefix(upper, "LD_") || strings.HasPrefix(upper, "PLUME_") {
		return true
	}
	switch upper {
	case "HOME", "TMPDIR", "TEMP", "TMP", "USERPROFILE", "GOMAXPROCS",
		"PATH", "GODEBUG", "GOTRACEBACK", "GOCOVERDIR", "GOMEMLIMIT", "GOGC",
		"IFS", "BASH_ENV", "ENV", "OPENSSL_CONF", "SSL_CERT_FILE", "SSL_CERT_DIR",
		"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	default:
		return false
	}
}

type pipeChild struct {
	cmd    *exec.Cmd
	pid    int
	stdin  io.WriteCloser
	stdout io.ReadCloser
	stderr io.ReadCloser

	killFn  func() error
	closeFn func()

	waitOnce sync.Once
	waitErr  error
}

func (c *pipeChild) PID() int              { return c.pid }
func (c *pipeChild) Stdin() io.WriteCloser { return c.stdin }
func (c *pipeChild) Stdout() io.ReadCloser { return c.stdout }
func (c *pipeChild) Stderr() io.ReadCloser { return c.stderr }

func (c *pipeChild) Kill() error {
	if c.killFn != nil {
		return c.killFn()
	}
	if c.cmd != nil && c.cmd.Process != nil {
		return c.cmd.Process.Kill()
	}
	return nil
}

func (c *pipeChild) Wait() error {
	c.waitOnce.Do(func() {
		if c.cmd != nil {
			c.waitErr = c.cmd.Wait()
		}
		if c.closeFn != nil {
			c.closeFn()
		}
	})
	return c.waitErr
}

func startWithPipes(cmd *exec.Cmd, killFn func(pid int) error, afterStart func(pid int) error, closeFn func()) (*pipeChild, error) {
	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	cmd.Stdin = stdinR
	cmd.Stdout = stdoutW
	cmd.Stderr = stderrW

	if err := cmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, err
	}
	_ = stdinR.Close()
	_ = stdoutW.Close()
	_ = stderrW.Close()

	pid := cmd.Process.Pid
	if afterStart != nil {
		if err := afterStart(pid); err != nil {
			if killFn != nil {
				_ = killFn(pid)
			}
			// 无论 killFn 返回何值（如空 Job 返回 nil），始终兜底直杀原始进程防止裸跑与 cmd.Wait 死锁。
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
			_ = stdinW.Close()
			_ = stdoutR.Close()
			_ = stderrR.Close()
			if closeFn != nil {
				closeFn()
			}
			return nil, err
		}
	}

	return &pipeChild{
		cmd:    cmd,
		pid:    pid,
		stdin:  stdinW,
		stdout: stdoutR,
		stderr: stderrR,
		killFn: func() error {
			if killFn != nil {
				return killFn(pid)
			}
			return cmd.Process.Kill()
		},
		closeFn: closeFn,
	}, nil
}

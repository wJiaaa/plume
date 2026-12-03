// Package sandbox 为 agent 执行 shell 命令提供文件系统沙箱约束：
// 纯规则部分按模式生成规范化的可写根目录和 macOS Seatbelt（SBPL）profile；
// 执行层在 macOS 上通过 `sandbox-exec` 包装命令并探测可用性（fail-closed，不可用时不静默裸跑）。
package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// Mode 控制受限命令能写多少文件系统。
type Mode string

const (
	ModeReadOnly       Mode = "read-only"
	ModeWorkspaceWrite Mode = "workspace-write"
	ModeFullAccess     Mode = "danger-full-access"
)

// Policy 描述一次命令执行要套用的沙箱策略。
type Policy struct {
	Mode          Mode
	WorkspaceRoot string
}

type unavailableError struct{}

func (unavailableError) Error() string { return locales.SandboxUnavailable() }

// ErrUnavailable 表示当前平台或环境无法兑现所请求的沙箱约束（fail-closed）。
var ErrUnavailable error = unavailableError{}

// handsOff 拒绝可能替子进程在沙箱外执行写入的系统守护进程（对齐旧版 policy.ts）。
const handsOff = `(deny mach-lookup` +
	` (global-name "com.apple.coreservices.launchservicesd")` +
	` (global-name "com.apple.coreservices.quarantine-resolver")` +
	` (global-name-prefix "com.apple.lsd.")` +
	` (global-name "com.apple.cfprefsd.daemon")` +
	` (global-name "com.apple.cfprefsd.agent"))`

// WritableRoots 返回 workspace-write 模式允许写入且规范化去重后的根目录列表。
func WritableRoots(policy Policy) []string {
	if policy.Mode != ModeWorkspaceWrite {
		return nil
	}
	candidates := []string{policy.WorkspaceRoot, "/tmp", os.TempDir()}
	seen := map[string]bool{}
	var canonical []string
	for _, raw := range candidates {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		c := workspace.Canonical(raw)
		if !seen[c] {
			seen[c] = true
			canonical = append(canonical, c)
		}
	}
	// 被其他根包含的子目录去掉，避免重复规则。
	var roots []string
	for _, root := range canonical {
		nested := false
		for _, other := range canonical {
			if other != root && workspace.WithinOrIs(other, root) {
				nested = true
				break
			}
		}
		if !nested {
			roots = append(roots, root)
		}
	}
	return roots
}

func sbplString(path string) string {
	escaped := strings.ReplaceAll(path, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

// SeatbeltProfile 生成对应的 macOS SBPL profile 字符串。
func SeatbeltProfile(policy Policy) string {
	forms := []string{"(version 1)", "(allow default)"}
	if policy.Mode != ModeFullAccess {
		forms = append(forms,
			"(deny file-write*)",
			fmt.Sprintf("(allow file-write* (literal %s))", sbplString("/dev/null")),
		)
		if roots := WritableRoots(policy); len(roots) > 0 {
			parts := make([]string, len(roots))
			for i, root := range roots {
				parts[i] = fmt.Sprintf("(subpath %s)", sbplString(root))
			}
			forms = append(forms, fmt.Sprintf("(allow file-write* %s)", strings.Join(parts, " ")))
		}
		forms = append(forms, handsOff)
	}
	return strings.Join(forms, " ")
}

// SeatbeltArgs 返回传给 `sandbox-exec` 的参数前缀（["-p", profile]）。
func SeatbeltArgs(policy Policy) []string {
	return []string{"-p", SeatbeltProfile(policy)}
}

var (
	probeOnce      sync.Once
	seatbeltUsable bool
	seatbeltPath   string
)

// ProbeSeatbelt 探测本机 `sandbox-exec` 是否真正可用（结果按进程缓存）。
func ProbeSeatbelt() (execPath string, ok bool) {
	probeOnce.Do(func() {
		if runtime.GOOS != "darwin" {
			return
		}
		bin := "/usr/bin/sandbox-exec"
		if _, err := os.Stat(bin); err != nil {
			if found, err := exec.LookPath("sandbox-exec"); err == nil {
				bin = found
			} else {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		args := append(SeatbeltArgs(Policy{Mode: ModeReadOnly}), "/usr/bin/true")
		if err := exec.CommandContext(ctx, bin, args...).Run(); err == nil {
			seatbeltUsable = true
			seatbeltPath = bin
		}
	})
	return seatbeltPath, seatbeltUsable
}

// Command 按沙箱策略构造待执行的 *exec.Cmd。
// ModeFullAccess 直接执行用户 shell；受限模式在 macOS 上经 sandbox-exec 包装，不可用时返回 ErrUnavailable（fail-closed）。
func Command(ctx context.Context, policy Policy, command, cwd string) (*exec.Cmd, error) {
	shellBin := defaultShell()
	shellArgs := []string{"-lc", command}
	if runtime.GOOS == "windows" {
		shellArgs = []string{"/C", command}
	}

	var cmd *exec.Cmd
	if policy.Mode == ModeFullAccess {
		cmd = exec.CommandContext(ctx, shellBin, shellArgs...)
	} else {
		bin, ok := ProbeSeatbelt()
		if !ok {
			return nil, fmt.Errorf("%w%s", ErrUnavailable, locales.SandboxUnavailablePlatform(runtime.GOOS))
		}
		args := append(SeatbeltArgs(policy), shellBin)
		args = append(args, shellArgs...)
		cmd = exec.CommandContext(ctx, bin, args...)
	}

	if cwd != "" {
		cmd.Dir = filepath.Clean(cwd)
	}
	configureProcessGroup(cmd)
	return cmd, nil
}

func defaultShell() string {
	if runtime.GOOS == "windows" {
		if comspec := os.Getenv("COMSPEC"); comspec != "" {
			return comspec
		}
		return "cmd.exe"
	}
	if sh := os.Getenv("SHELL"); sh != "" {
		return sh
	}
	return "/bin/zsh"
}

// LooksDenied 粗判命令报错输出是否像是被沙箱拦截，方便工具提示模型可申请提权。
func LooksDenied(output string) bool {
	lower := strings.ToLower(output)
	for _, needle := range []string{
		"operation not permitted",
		"read-only file system",
		"sandbox",
		"permission denied",
		"lsopenurlswithrole",
		"could not connect to cfprefsd",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

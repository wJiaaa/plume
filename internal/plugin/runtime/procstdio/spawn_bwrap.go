// spawn_bwrap.go 实现受控外部 CLI 的 Linux bubblewrap (bwrap) 工作区写保护沙箱装配，对齐 macOS Seatbelt 策略。
package procstdio

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
)

var (
	bwrapProbeOnce  sync.Once
	bwrapProbePath  string
	bwrapProbeOK    bool
	probeLinuxBwrap = defaultProbeLinuxBwrap
)

// defaultProbeLinuxBwrap 在 Linux 上探活 bwrap 是否可用（含无特权 userns 实测），结果按进程缓存。
func defaultProbeLinuxBwrap() (string, bool) {
	bwrapProbeOnce.Do(func() {
		if runtime.GOOS != "linux" {
			return
		}
		bw, err := exec.LookPath("bwrap")
		if err != nil {
			return
		}
		truePath := "/bin/true"
		if _, err := os.Stat(truePath); err != nil {
			truePath = "/usr/bin/true"
			if _, err := os.Stat(truePath); err != nil {
				return
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		args := []string{
			"--unshare-all", "--share-net", "--die-with-parent", "--new-session",
			"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--", truePath,
		}
		if err := exec.CommandContext(ctx, bw, args...).Run(); err == nil {
			bwrapProbePath = bw
			bwrapProbeOK = true
		}
	})
	return bwrapProbePath, bwrapProbeOK
}

// buildLinuxBwrapExecCmd 在 Linux 上对 workspace-write / read-only 模式套用 bwrap 写保护，
// 保留联网与 $HOME 只读凭据；受限模式下若 bwrap 不可用或探测失败必须 fail-closed 报错，严禁静默降级无沙箱直启。
func buildLinuxBwrapExecCmd(binaryPath string, args []string, mode, resolvedCwd, dataDir string, scratchDirs []string) (*exec.Cmd, error) {
	bwPath, ok := probeLinuxBwrap()
	if !ok || strings.TrimSpace(bwPath) == "" {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("linux sandbox mode %q requires bubblewrap (bwrap), which is unavailable", mode))
	}
	homeDir, _ := spawnUserHomeDir()
	bwrapArgs := buildLinuxBwrapArgs(binaryPath, args, mode, resolvedCwd, dataDir, homeDir, os.TempDir(), scratchDirs)
	return exec.Command(bwPath, bwrapArgs...), nil
}

// buildLinuxBwrapArgs 构造对齐 macOS Seatbelt 语义的纯函数 bwrap 参数列表，便于跨平台单测验证。
func buildLinuxBwrapArgs(binaryPath string, args []string, mode, resolvedCwd, dataDir, homeDir, osTempDir string, scratchDirs []string) []string {
	bwrapArgs := []string{
		"--unshare-all",
		"--share-net",
		"--die-with-parent",
		"--new-session",
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
	}

	cleanCwd := cleanPOSIXAbsPath(resolvedCwd)
	if mode == SandboxModeWorkspaceWrite {
		seenRW := make(map[string]struct{}, 4+len(scratchDirs))
		var writableRoots []string
		addWritable := func(flag, raw string) {
			p := cleanPOSIXAbsPath(raw)
			if p == "" || p == "/" {
				return
			}
			if _, dup := seenRW[p]; dup {
				return
			}
			seenRW[p] = struct{}{}
			writableRoots = append(writableRoots, p)
			bwrapArgs = append(bwrapArgs, flag, p, p)
		}

		// 与 Seatbelt WritableRoots 对齐：开放 /tmp、宿主临时目录、工作区及校验通过的 allowWriteDirs/tempDir。
		addWritable("--bind", "/tmp")
		if tmp := cleanPOSIXAbsPath(osTempDir); tmp != "" && !posixWithinOrEqual("/tmp", tmp) {
			addWritable("--bind-try", tmp)
		}
		if cleanCwd != "" {
			addWritable("--bind", cleanCwd)
		}
		for _, sd := range scratchDirs {
			addWritable("--bind-try", sd)
		}

		// 后置只读回锁（对齐 Seatbelt 后置 deny 规则）：即使工作区落在 $HOME 或 /tmp 下，仍锁死 DataDir 与主目录敏感凭据。
		cleanData := cleanPOSIXAbsPath(dataDir)
		if cleanData != "" && cleanData != "/" {
			bwrapArgs = append(bwrapArgs, "--ro-bind-try", cleanData, cleanData)
		}
		if cleanHome := cleanPOSIXAbsPath(homeDir); cleanHome != "" && cleanHome != "/" {
			for _, guard := range collectPOSIXProtectedHomePaths(cleanHome) {
				if overlapsAnyRoot(writableRoots, guard) {
					bwrapArgs = append(bwrapArgs, "--ro-bind-try", guard, guard)
				}
			}
		}
		// DataDir 内的当前默认工作树子目录与明确 ScratchDirs 在回锁后重新开放写权限（对齐 Seatbelt 逻辑）。
		if cleanData != "" && cleanData != "/" {
			if isPOSIXDefaultWorktreeSubpath(cleanData, cleanCwd) {
				bwrapArgs = append(bwrapArgs, "--bind-try", cleanCwd, cleanCwd)
			}
			for _, sd := range scratchDirs {
				cleanSD := cleanPOSIXAbsPath(sd)
				if cleanSD != "" && cleanSD != cleanData && posixWithinOrEqual(cleanData, cleanSD) {
					bwrapArgs = append(bwrapArgs, "--bind-try", cleanSD, cleanSD)
				}
			}
		}
	}

	if cleanCwd != "" {
		bwrapArgs = append(bwrapArgs, "--chdir", cleanCwd)
	}
	bwrapArgs = append(bwrapArgs, "--", binaryPath)
	return append(bwrapArgs, args...)
}

func collectPOSIXProtectedHomePaths(cleanHome string) []string {
	out := make([]string, 0, len(protectedHomeSubdirs)+len(protectedHomeRCFiles))
	for _, sub := range protectedHomeSubdirs {
		out = append(out, path.Join(cleanHome, filepath.ToSlash(sub)))
	}
	for _, file := range protectedHomeRCFiles {
		out = append(out, path.Join(cleanHome, filepath.ToSlash(file)))
	}
	return out
}

func overlapsAnyRoot(roots []string, target string) bool {
	for _, r := range roots {
		if posixWithinOrEqual(r, target) || posixWithinOrEqual(target, r) {
			return true
		}
	}
	return false
}

func cleanPOSIXAbsPath(raw string) string {
	s := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if s == "" || !strings.HasPrefix(s, "/") {
		return ""
	}
	return path.Clean(s)
}

func posixWithinOrEqual(base, target string) bool {
	if base == "" || target == "" {
		return false
	}
	if base == target {
		return true
	}
	if base == "/" {
		return strings.HasPrefix(target, "/")
	}
	return strings.HasPrefix(target, base+"/")
}

func isPOSIXDefaultWorktreeSubpath(cleanData, cleanTarget string) bool {
	if cleanData == "" || cleanTarget == "" {
		return false
	}
	prefix := cleanData + "/worktrees/"
	if !strings.HasPrefix(cleanTarget, prefix) {
		return false
	}
	rest := cleanTarget[len(prefix):]
	entry, _, _ := strings.Cut(rest, "/")
	return !workspace.IsWorktreeRootMetadataEntry(entry)
}

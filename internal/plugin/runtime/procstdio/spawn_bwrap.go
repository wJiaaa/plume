// spawn_bwrap.go 用 bubblewrap 包装受控外部 CLI；挂载规则由 workspace/sandbox 统一定义。
package procstdio

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/sandbox"
)

var probeLinuxBwrap = func() (string, bool) {
	bin, err := workspace.ProbeBubblewrap()
	return bin, err == nil
}

// buildLinuxBwrapExecCmd 在 Linux 上对 workspace-write / read-only 模式套用 bwrap 写保护，
// 保留联网与 $HOME 只读凭据；受限模式下若 bwrap 不可用或探测失败必须 fail-closed 报错，严禁静默降级无沙箱直启。
func buildLinuxBwrapExecCmd(binaryPath string, args []string, mode, resolvedCwd, dataDir string, scratchDirs []string) (*exec.Cmd, error) {
	bwPath, ok := probeLinuxBwrap()
	if !ok || bwPath == "" {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, fmt.Sprintf("linux sandbox mode %q requires bubblewrap (bwrap), which is unavailable", mode))
	}
	homeDir, _ := spawnUserHomeDir()
	bwrapArgs := buildLinuxBwrapArgs(binaryPath, args, mode, resolvedCwd, dataDir, homeDir, os.TempDir(), scratchDirs)
	return exec.Command(bwPath, bwrapArgs...), nil
}

// buildLinuxBwrapArgs 构造完整的 bwrap 参数列表（含工作目录与目标程序），便于跨平台核对。
func buildLinuxBwrapArgs(binaryPath string, args []string, mode, resolvedCwd, dataDir, homeDir, osTempDir string, scratchDirs []string) []string {
	bwrapArgs := sandbox.BwrapArgs(sandbox.BwrapSpec{
		WorkspaceWrite: mode == SandboxModeWorkspaceWrite,
		WorkspaceRoot:  resolvedCwd,
		TempDir:        osTempDir,
		DataDir:        dataDir,
		ScratchDirs:    scratchDirs,
		ReadOnlyPaths:  protectedHomePaths(homeDir),
	})
	if resolvedCwd != "" {
		bwrapArgs = append(bwrapArgs, "--chdir", resolvedCwd)
	}
	bwrapArgs = append(bwrapArgs, "--", binaryPath)
	return append(bwrapArgs, args...)
}

func protectedHomePaths(homeDir string) []string {
	if homeDir == "" || homeDir == "/" {
		return nil
	}
	out := make([]string, 0, len(protectedHomeSubdirs)+len(protectedHomeRCFiles))
	for _, sub := range append(append([]string(nil), protectedHomeSubdirs...), protectedHomeRCFiles...) {
		out = append(out, path.Join(filepath.ToSlash(homeDir), filepath.ToSlash(sub)))
	}
	return out
}

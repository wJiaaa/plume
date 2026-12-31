// readonly_guard.go 收紧免审批只读命令的环境变量，避免工作区里的同名程序被当成系统命令执行。
package sandbox

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"plume/internal/core/workspace"
)

// apply 返回收紧后的环境变量：PATH 去掉相对目录和工作区内的目录，移除 CDPATH，再叠加 Env。
func (g *ReadOnlyGuard) apply(env []string, workspaceRoot string) []string {
	caseInsensitive := runtime.GOOS == "windows"
	merged := envSliceToMapCaseAware(env, caseInsensitive)
	pathKey := findEnvKeyCaseAware(merged, "PATH", caseInsensitive)
	merged[pathKey] = outsideWorkspacePath(merged[pathKey], workspaceRoot)
	// CDPATH 会让 cd sub 跳到别处，检查过的目录就对不上了。
	delete(merged, findEnvKeyCaseAware(merged, "CDPATH", caseInsensitive))
	for k, v := range g.Env {
		setEnvKeyCaseAware(merged, k, v, caseInsensitive)
	}
	return envMapToSlice(merged)
}

func outsideWorkspacePath(pathList, workspaceRoot string) string {
	root := ""
	if strings.TrimSpace(workspaceRoot) != "" {
		root = workspace.Canonical(workspaceRoot)
	}
	// 工作区就是主目录或磁盘根时，用户自己装的工具也在里面，只剔除相对目录。
	if home, err := os.UserHomeDir(); err == nil && root != "" && workspace.WithinOrIs(root, workspace.Canonical(home)) {
		root = ""
	}
	var kept []string
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) || (root != "" && workspace.WithinOrIs(root, workspace.Canonical(dir))) {
			continue
		}
		kept = append(kept, dir)
	}
	return strings.Join(kept, string(os.PathListSeparator))
}

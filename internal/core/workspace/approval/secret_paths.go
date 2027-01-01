// secret_paths.go 找出命令里写明要读的密钥路径，供用户批准之后让沙箱只放行这几处。
package approval

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/core/workspace"
)

// NamedSecretPaths 返回命令里写明的密钥路径（已规范化，通配按现有文件展开）。
// 这里只负责认路径，能不能放行由 agent.ApprovedSecretPaths 按有没有人当场同意来定；脚本里另外去读的不在其中。
func NamedSecretPaths(command string, scope workspace.Scope) []string {
	homeDir, _ := os.UserHomeDir()
	expandedList, _ := collectAllExpandedCommands(command)
	var out []string
	for _, sub := range expandedList {
		for _, tk := range extractPathTokensWithCWD(sub, scope.CWD, homeDir) {
			base := tk.BaseDir
			if base == "" {
				base = scope.CWD
			}
			path := workspace.ExpandAndAbs(base, expandShellHomePrefix(tk.Token, homeDir))
			candidates := []string{path}
			if strings.ContainsAny(tk.Token, "*?[") {
				// 写法不合法的通配在 Shell 里也展开不出文件，忽略即可。
				candidates, _ = filepath.Glob(path)
			}
			for _, candidate := range candidates {
				real := workspace.Canonical(candidate)
				if _, err := os.Lstat(real); err != nil {
					continue // 不存在的路径多半是带引号的文字被当成了路径，也没有可放行的内容。
				}
				if (workspace.IsSecretPath(candidate) || workspace.IsDataDirSecretPath(scope.DataDir, real)) && !slices.Contains(out, real) {
					out = append(out, real)
				}
			}
		}
	}
	return out
}

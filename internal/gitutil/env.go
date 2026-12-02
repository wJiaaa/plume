// env.go 过滤 Git 钩子或 worktree 注入的仓库绑定环境变量，防止子进程串库或污染宿主 .git/config。
package gitutil

import "strings"

// repoBoundEnvKeys 覆盖 git rev-parse --local-env-vars 全部仓库本地变量，
// 以及接收钩子/子模块常见的 GIT_QUARANTINE_PATH 与 GIT_SUPER_PREFIX。
var repoBoundEnvKeys = map[string]struct{}{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": {},
	"GIT_COMMON_DIR":                   {},
	"GIT_CONFIG":                       {},
	"GIT_CONFIG_COUNT":                 {},
	"GIT_CONFIG_PARAMETERS":            {},
	"GIT_DIR":                          {},
	"GIT_GRAFT_FILE":                   {},
	"GIT_IMPLICIT_WORK_TREE":           {},
	"GIT_INDEX_FILE":                   {},
	"GIT_NO_REPLACE_OBJECTS":           {},
	"GIT_OBJECT_DIRECTORY":             {},
	"GIT_PREFIX":                       {},
	"GIT_QUARANTINE_PATH":              {},
	"GIT_REPLACE_REF_BASE":             {},
	"GIT_SHALLOW_FILE":                 {},
	"GIT_SUPER_PREFIX":                 {},
	"GIT_WORK_TREE":                    {},
}

// CleanEnv 从 base 中移除所有指向特定仓库/暂存区的 GIT_* 环境变量，
// 保留 PATH、HOME、SSH_AUTH_SOCK、GIT_AUTHOR_* 等非仓库绑定变量。
func CleanEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok {
			out = append(out, entry)
			continue
		}
		if _, blocked := repoBoundEnvKeys[strings.ToUpper(key)]; blocked {
			continue
		}
		out = append(out, entry)
	}
	return out
}

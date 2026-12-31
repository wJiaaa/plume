// nested_git.go 查找工作区里已有的嵌套仓库，供 macOS 与 Linux 沙箱保护它们的 git 控制文件。
package sandbox

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"plume/internal/core/workspace"
)

// 每条命令执行前都要查一遍，所以限制目录数、仓库数和耗时，超大目录或网络盘不至于拖慢命令。
const (
	maxNestedScanDirs   = 1000
	maxNestedRepos      = 32
	nestedScanTimeLimit = 50 * time.Millisecond
)

// nestedGitDirs 由浅到深返回工作区根目录以下已有的 .git（目录、指针文件或软链），不含根目录自己的。
//
// 依赖、构建和点开头的目录里的仓库由工具管理，会被反复删掉重建，锁住会让正常构建失败，所以跳过。
func nestedGitDirs(root string) []string {
	// 工作区包含主目录时不查：读文稿、下载这些目录会让 macOS 弹出授权框。
	if home, err := os.UserHomeDir(); err != nil || workspace.WithinOrIs(root, workspace.Canonical(home)) {
		return nil
	}
	skip := workspace.NewIgnoredDirSet("vendor", "out")
	deadline := time.Now().Add(nestedScanTimeLimit)
	var found []string
	queue := []string{root}
	for i := 0; i < len(queue) && i < maxNestedScanDirs && time.Now().Before(deadline); i++ {
		// 读不了的目录里沙箱命令同样读写不了，跳过即可。
		entries, err := os.ReadDir(queue[i])
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if name == ".git" {
				if i > 0 {
					found = append(found, filepath.Join(queue[i], ".git"))
				}
				if len(found) >= maxNestedRepos {
					return found
				}
				continue
			}
			if entry.IsDir() && !skip[name] && !strings.HasPrefix(name, ".") {
				queue = append(queue, filepath.Join(queue[i], name))
			}
		}
	}
	return found
}

// seatbeltNestedGitForms 返回保护嵌套仓库的规则，要放在根仓库的规则之前，免得放宽根仓库。
//
//   - 任意层级的钩子都不能新建或改写。.sample 示例除外：git 不执行它们，git init 和 git clone 却一定会写。
//   - 已有的仓库连配置和指针文件一起锁；本条命令新建的不锁配置，否则 git init 和 git clone 会直接失败。
//   - 一律允许删除，用完的克隆才能在沙箱里删掉。
func seatbeltNestedGitForms(root string) []string {
	hooks := "^" + regexp.QuoteMeta(filepath.ToSlash(root)) + `/(.*/)?\.git/((modules|worktrees)/.+/)?hooks/`
	forms := []string{
		fmt.Sprintf("(deny file-write* (regex %s))", sbplRegex(hooks)),
		fmt.Sprintf("(allow file-write* (regex %s))", sbplRegex(hooks+`[^/]+\.sample$`)),
		fmt.Sprintf("(allow file-write-unlink (regex %s))", sbplRegex(hooks)),
	}
	var locked []string
	for _, gitDir := range nestedGitDirs(root) {
		locked = append(locked, fmt.Sprintf("(literal %s)", sbplString(gitDir)))
		locked = append(locked, seatbeltGitAdminDenyParts(filepath.Dir(gitDir))...)
	}
	if len(locked) > 0 {
		rules := strings.Join(locked, " ")
		forms = append(forms, fmt.Sprintf("(deny file-write* %s)", rules), fmt.Sprintf("(allow file-write-unlink %s)", rules))
	}
	return forms
}

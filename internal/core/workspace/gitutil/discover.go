// discover.go 负责不可读仓库诊断、嵌套子仓库探测与受追踪文件列表读取。
package gitutil

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func unreadableRepoReason(dir string, err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "not a git repository") {
		return ""
	}
	if strings.Contains(lower, "dubious ownership") || strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "bad config") || strings.Contains(lower, "not a git") ||
		len(findNearestGitConfigs(dir)) > 0 {
		return msg
	}
	return ""
}

func findNearestGitConfigs(dir string) []string {
	cur, err := filepath.Abs(dir)
	if err != nil {
		return nil
	}
	for range 12 {
		dotGit := filepath.Join(cur, ".git")
		info, err := os.Lstat(dotGit)
		if err == nil {
			if info.IsDir() {
				return []string{filepath.Join(dotGit, "config")}
			}
			if info.Mode().IsRegular() && info.Size() <= 4096 {
				if raw, rerr := os.ReadFile(dotGit); rerr == nil {
					line := strings.TrimSpace(string(raw))
					if strings.HasPrefix(strings.ToLower(line), "gitdir:") {
						gd := strings.TrimSpace(line[len("gitdir:"):])
						if !filepath.IsAbs(gd) {
							gd = filepath.Join(cur, gd)
						}
						return []string{filepath.Join(gd, "config")}
					}
				}
			}
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
	return nil
}

// DiscoverSubRepos 在非 Git 根目录下探测最多 2 层深度的嵌套子仓库（上限 12 个），忽略依赖与构建目录。
func DiscoverSubRepos(dir string) []string {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	skip := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "dist": true,
		"build": true, ".next": true, "target": true, ".venv": true,
	}
	var repos []string
	var walk func(cur string, depth int)
	walk = func(cur string, depth int) {
		if depth > 2 || len(repos) >= 12 {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(repos) >= 12 {
				return
			}
			name := e.Name()
			if !e.IsDir() || skip[name] || (strings.HasPrefix(name, ".") && name != ".git") {
				continue
			}
			sub := filepath.Join(cur, name)
			if _, err := os.Lstat(filepath.Join(sub, ".git")); err == nil {
				repos = append(repos, sub)
				continue
			}
			walk(sub, depth+1)
		}
	}
	walk(dir, 1)
	return repos
}

// ListTrackedFiles 使用安全只读 git 配置返回仓内全部受追踪文件（POSIX 斜杠相对路径，NUL 分隔零转义误差）。
func ListTrackedFiles(ctx context.Context, dir string) ([]string, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	out, err := runGitSafe(ctx, dir, "ls-files", "-z")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	parts := strings.Split(out, "\x00")
	files := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			files = append(files, p)
		}
	}
	return files, nil
}

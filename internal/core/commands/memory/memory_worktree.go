// memory_worktree.go 实现纯 Go 的 Git 工作树主仓路径归属解析与确定性项目存储键生成。
package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
)

const (
	worktreeMaxAncestors = 12
	maxDotGitFileBytes   = 4096
)

// ResolveCanonicalProject 将任意工作目录（含 Git worktree 或其子目录）归属到规范化的主仓项目路径：
//   - 若 cwd 处于 Git worktree（.git 为普通文件且 gitdir 指向 `<main>/.git/worktrees/<name>` 或存在 commondir），
//     自动解析并返回主检出仓库的规范根目录；
//   - 若为普通 Git 仓库或子模块，返回对应仓库根目录；
//   - 若不在 Git 仓库中，返回规范化后的 cwd 绝对路径。
func ResolveCanonicalProject(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	realStart := canonicalPath(abs)

	cur := realStart
	for range worktreeMaxAncestors {
		dotGit := filepath.Join(cur, ".git")
		info, lErr := os.Lstat(dotGit)
		if lErr == nil {
			// 先 Lstat 防符号链接伪造 .git 指针。
			if info.Mode()&os.ModeSymlink != 0 {
				return realStart
			}
			if info.IsDir() {
				return canonicalPath(cur)
			}
			if info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= maxDotGitFileBytes {
				if mainRoot, ok := resolveWorktreeMainRoot(cur, dotGit); ok {
					return canonicalPath(mainRoot)
				}
				return canonicalPath(cur)
			}
			return realStart
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return realStart
}

// ProjectStorageKey 为规范化后的主仓路径生成稳定、无路径穿越风险的目录键。
func ProjectStorageKey(canonicalProjectPath string) string {
	norm := strings.TrimSpace(canonicalProjectPath)
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(filepath.Clean(norm))))
	prefix := hex.EncodeToString(sum[:8])
	base := sanitizeKeySegment(filepath.Base(norm))
	if base == "" {
		return prefix
	}
	return base + "-" + prefix
}

func resolveWorktreeMainRoot(worktreeDir, dotGitFile string) (string, bool) {
	raw, err := os.ReadFile(dotGitFile)
	if err != nil {
		return "", false
	}
	gitDir := parseGitDirLine(string(raw))
	if gitDir == "" {
		return "", false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(worktreeDir, gitDir)
	}
	gitDir = filepath.Clean(gitDir)

	// 1. 优先读 gitdir 下的 commondir（Git 官方 worktree 协议）。
	commonFile := filepath.Join(gitDir, "commondir")
	if info, err := os.Lstat(commonFile); err == nil && info.Mode().IsRegular() && info.Size() <= maxDotGitFileBytes {
		if commonRaw, rErr := os.ReadFile(commonFile); rErr == nil {
			common := strings.TrimSpace(string(commonRaw))
			if common != "" {
				if !filepath.IsAbs(common) {
					common = filepath.Join(gitDir, common)
				}
				common = filepath.Clean(common)
				if strings.EqualFold(filepath.Base(common), ".git") {
					return filepath.Dir(common), true
				}
			}
		}
	}

	// 2. 兼容无 commondir 文件的精简 worktree 结构：`<main>/.git/worktrees/<name>`。
	// 严格区分 `modules/<name>`（submodule 不归属父仓库）。
	slash := filepath.ToSlash(gitDir)
	const marker = "/.git/worktrees/"
	if idx := strings.LastIndex(slash, marker); idx > 0 {
		return filepath.FromSlash(slash[:idx]), true
	}
	return "", false
}

func parseGitDirLine(text string) string {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if len(trimmed) >= len("gitdir:") && strings.EqualFold(trimmed[:len("gitdir:")], "gitdir:") {
			return strings.TrimSpace(trimmed[len("gitdir:"):])
		}
	}
	return ""
}

func canonicalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

func sanitizeKeySegment(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.':
			b.WriteByte('-')
		}
		if b.Len() >= 24 {
			break
		}
	}
	return strings.Trim(b.String(), "-_")
}

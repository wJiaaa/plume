// safety.go 实现受管工作树路径的强校验、软链祖先规范化与防误删边界检查（保护主仓、$HOME 与文件系统根）。
package worktree

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (e *Engine) effectiveHomeDir() string {
	if strings.TrimSpace(e.homeDir) != "" {
		return e.homeDir
	}
	home, _ := os.UserHomeDir()
	return home
}

func (e *Engine) validateWorktreeTarget(target, repoRoot string) error {
	if isProtectedTargetPath(target, repoRoot, e.effectiveHomeDir()) {
		return fmt.Errorf("worktree path %q overlaps repository, home, or filesystem root", target)
	}
	return nil
}

// isManagedWorktreeDir 强校验目录是否为受管 worktree：严格位于受管目录内、自身非软链、含普通 .git 文件且非主仓/$HOME/根。
func (e *Engine) isManagedWorktreeDir(target, repoRoot string) bool {
	clean := strings.TrimSpace(target)
	if clean == "" {
		return false
	}
	info, err := os.Lstat(clean)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return false
	}
	home := e.effectiveHomeDir()
	if isProtectedTargetPath(clean, repoRoot, home) {
		return false
	}
	canonTarget, err := filepath.EvalSymlinks(clean)
	if err != nil || canonTarget == "" {
		return false
	}
	canonTarget = filepath.Clean(canonTarget)
	if isProtectedTargetPath(canonTarget, repoRoot, home) {
		return false
	}
	gitEntry, err := os.Lstat(filepath.Join(canonTarget, ".git"))
	if err != nil || !gitEntry.Mode().IsRegular() {
		return false
	}
	for _, root := range e.managedWorktreeRoots(repoRoot, home) {
		if isStrictSubPath(root, canonTarget) {
			return true
		}
	}
	return false
}

func (e *Engine) managedWorktreeRoots(repoRoot, home string) []string {
	var raw []string
	if cfg, err := e.store.LoadConfig(); err == nil {
		raw = append(raw, e.ResolvedRootDir(cfg))
	}
	raw = append(raw, ResolveRootDir("", e.dataDir, home))
	var roots []string
	for _, r := range raw {
		canon := canonicalPathExistingAncestor(r)
		if canon == "" || isProtectedTargetPath(canon, repoRoot, home) {
			continue
		}
		roots = append(roots, canon)
	}
	return roots
}

// canonicalPathExistingAncestor 解析路径的规范绝对路径；若路径自身尚未创建，则沿最近已存在祖先做 EvalSymlinks 解析。
func canonicalPathExistingAncestor(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if abs, err := filepath.Abs(clean); err == nil {
		clean = filepath.Clean(abs)
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	cur := clean
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil && resolved != "" {
			res := filepath.Clean(resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				res = filepath.Join(res, tail[i])
			}
			return filepath.Clean(res)
		}
	}
	return clean
}

func isFilesystemRoot(p string) bool {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return true
	}
	return filepath.Dir(clean) == clean
}

func normalizePathForCompare(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(clean)
	}
	return clean
}

func isSameOrInside(parent, child string) bool {
	p := normalizePathForCompare(parent)
	c := normalizePathForCompare(child)
	if p == "" || c == "" {
		return false
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
}

func isStrictSubPath(parent, child string) bool {
	p := normalizePathForCompare(parent)
	c := normalizePathForCompare(child)
	if p == "" || c == "" || p == c {
		return false
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != "." && rel != "" && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isProtectedTargetPath(target, repoRoot, homeDir string) bool {
	canon := canonicalPathExistingAncestor(target)
	if canon == "" || isFilesystemRoot(canon) {
		return true
	}
	if strings.TrimSpace(homeDir) != "" {
		canonHome := canonicalPathExistingAncestor(homeDir)
		if canonHome != "" && isSameOrInside(canon, canonHome) {
			return true
		}
	}
	if strings.TrimSpace(repoRoot) != "" {
		canonRepo := canonicalPathExistingAncestor(repoRoot)
		if canonRepo != "" && (isSameOrInside(canon, canonRepo) || isSameOrInside(canonRepo, canon)) {
			return true
		}
	}
	return false
}

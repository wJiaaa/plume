// symlink_strict.go 提供严格符号链接逐段展开与纯词法严格子路径边界判定，
// 供起始面板、文件预览与受控子进程路径校验共用，遇软链循环或 Lstat 错误返回失败以便默认拒绝。
package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// RelPathWithinStrict 纯词法判断 target 是否严格位于 base 之下（不含等于 base 本身与 .. 越界）。
func RelPathWithinStrict(base, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(target))
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// ResolveSymlinkStrict 沿路径逐段展开已存在的符号链接（含祖先软链与悬空软链）以暴露真实落点；
// 遇软链循环（超过 40 跳）或 Lstat/Readlink 失败返回错误以便调用方默认拒绝。
func ResolveSymlinkStrict(p string) (string, error) {
	cur := filepath.Clean(p)
	if !filepath.IsAbs(cur) {
		abs, err := filepath.Abs(cur)
		if err != nil {
			return "", err
		}
		cur = filepath.Clean(abs)
	}
	const maxSymlinkHops = 40
	for hops := 0; hops <= maxSymlinkHops; hops++ {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Clean(resolved), nil
		}
		expanded, didExpand, err := expandFirstExistingSymlink(cur)
		if err != nil {
			return "", err
		}
		if !didExpand {
			return cur, nil
		}
		cur = expanded
	}
	return "", errors.New("symlink loop detected")
}

func expandFirstExistingSymlink(absClean string) (string, bool, error) {
	vol := filepath.VolumeName(absClean)
	sep := string(filepath.Separator)
	trimmed := strings.TrimPrefix(strings.TrimPrefix(absClean, vol), sep)
	if trimmed == "" {
		return absClean, false, nil
	}
	parts := strings.Split(trimmed, sep)
	cur := vol + sep
	for i, part := range parts {
		if part == "" {
			continue
		}
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return absClean, false, nil
			}
			return "", false, err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		linkTarget, err := os.Readlink(cur)
		if err != nil {
			return "", false, err
		}
		resolved := filepath.Clean(linkTarget)
		if !filepath.IsAbs(linkTarget) {
			resolved = filepath.Clean(filepath.Join(filepath.Dir(cur), linkTarget))
		}
		if i+1 < len(parts) {
			resolved = filepath.Clean(filepath.Join(append([]string{resolved}, parts[i+1:]...)...))
		}
		return resolved, true, nil
	}
	return absClean, false, nil
}

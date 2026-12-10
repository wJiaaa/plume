// validate_path.go 实现交互网页预览的本机单 .html 路径边界校验、macOS 符号链接规范化、
// 敏感目录拦截与每次读盘前的 os.Lstat + EvalSymlinks + f.Stat 同文件 TOCTOU 防护。
package preview

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
)

const maxLocalPreviewBytes = 16 * 1024 * 1024

// ValidateLocalHTMLPath 校验预览引用的本机单 .html/.htm 文件路径；默认限制在 cwd 边界内，绝不开放工作目录或敏感路径。
func ValidateLocalHTMLPath(rawPath, cwd, dataDir string) (string, error) {
	return ValidateLocalHTMLPathWithRoots(rawPath, cwd, dataDir, nil)
}

// ValidateLocalHTMLPathWithRoots 校验预览引用的本机单 .html/.htm 文件路径并限制在 cwd+extraRoots 工作区边界内。
func ValidateLocalHTMLPathWithRoots(rawPath, cwd, dataDir string, extraRoots []string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", ErrLocalHTMLRejected
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return "", ErrLocalHTMLRejected
	}
	if hasTraversalSegment(p) {
		return "", ErrLocalHTMLRejected
	}
	if strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", ErrLocalHTMLRejected
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~/"))
	} else if !filepath.IsAbs(p) {
		if strings.TrimSpace(cwd) == "" {
			return "", ErrLocalHTMLRejected
		}
		p = filepath.Join(cwd, p)
	}
	cleaned := filepath.Clean(p)
	ext := strings.ToLower(filepath.Ext(cleaned))
	if ext != ".html" && ext != ".htm" {
		return "", ErrLocalHTMLRejected
	}
	info, err := os.Stat(cleaned)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return "", ErrLocalHTMLRejected
	}
	realPath, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", ErrLocalHTMLRejected
	}
	realPath = filepath.Clean(realPath)
	rext := strings.ToLower(filepath.Ext(realPath))
	if rext != ".html" && rext != ".htm" {
		return "", ErrLocalHTMLRejected
	}
	if isForbiddenLocalPath(realPath, dataDir) {
		return "", ErrLocalHTMLRejected
	}
	roots := collectAllowedRoots(cwd, extraRoots)
	if len(roots) == 0 || !workspace.IsPathWithinAny(realPath, roots) {
		return "", ErrLocalHTMLRejected
	}
	return realPath, nil
}

// RevalidateLocalHTMLFile 在每次读盘前用 os.Lstat + EvalSymlinks + 敏感路径/边界复核 + f.Stat 同文件校验防软链 TOCTOU。
func RevalidateLocalHTMLFile(filePath, dataDir string, allowedRoots []string) ([]byte, error) {
	clean := filepath.Clean(strings.TrimSpace(filePath))
	if clean == "" {
		return nil, ErrLocalHTMLRejected
	}
	linfo, err := os.Lstat(clean)
	if err != nil {
		return nil, err
	}
	if linfo.Mode()&os.ModeSymlink != 0 || linfo.IsDir() || !linfo.Mode().IsRegular() {
		return nil, ErrLocalHTMLRejected
	}
	realPath, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return nil, ErrLocalHTMLRejected
	}
	realPath = filepath.Clean(realPath)
	if realPath != clean {
		return nil, ErrLocalHTMLRejected
	}
	ext := strings.ToLower(filepath.Ext(realPath))
	if ext != ".html" && ext != ".htm" {
		return nil, ErrLocalHTMLRejected
	}
	if isForbiddenLocalPath(realPath, dataDir) {
		return nil, ErrLocalHTMLRejected
	}
	if len(allowedRoots) > 0 && !workspace.IsPathWithinAny(realPath, allowedRoots) {
		return nil, ErrLocalHTMLRejected
	}
	f, err := os.Open(realPath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	finfo, err := f.Stat()
	if err != nil || finfo.Mode()&os.ModeSymlink != 0 || finfo.IsDir() || !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {
		return nil, ErrLocalHTMLRejected
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxLocalPreviewBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLocalPreviewBytes {
		return nil, ErrLocalHTMLRejected
	}
	return raw, nil
}

func hasTraversalSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func collectAllowedRoots(cwd string, extraRoots []string) []string {
	roots := make([]string, 0, 1+len(extraRoots))
	if c := workspace.CanonicalizePath(cwd); c != "" {
		roots = append(roots, c)
	}
	for _, r := range extraRoots {
		if cr := workspace.CanonicalizePath(r); cr != "" {
			roots = append(roots, cr)
		}
	}
	return roots
}

func isForbiddenLocalPath(realPath, dataDir string) bool {
	canonTarget := workspace.CanonicalizePath(realPath)
	slashed := strings.ToLower(filepath.ToSlash(canonTarget))
	for _, pfx := range []string{"/etc/", "/private/etc/", "/var/db/", "/private/var/db/", "/system/", "/library/keychains/", "/proc/", "/sys/", "/dev/"} {
		if strings.HasPrefix(slashed, pfx) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		h := strings.TrimRight(strings.ToLower(filepath.ToSlash(workspace.CanonicalizePath(home))), "/")
		for _, sub := range []string{
			"/.ssh/", "/.aws/", "/.gnupg/", "/.kube/", "/.config/gcloud/",
			"/.config/google-chrome/", "/.config/chromium/",
			"/library/keychains/", "/library/application support/google/chrome/",
			"/library/cookies/", "/library/safari/",
			"/appdata/local/google/chrome/",
		} {
			if strings.HasPrefix(slashed, h+sub) {
				return true
			}
		}
	}
	if strings.TrimSpace(dataDir) != "" && workspace.IsPathWithinAny(canonTarget, []string{dataDir}) {
		return true
	}
	return false
}

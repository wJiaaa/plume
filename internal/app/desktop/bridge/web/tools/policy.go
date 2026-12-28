// policy.go 实现原生浏览器目标分类与规范化（全链路统一使用 deskweb.NormalizeOrigin 剥离默认端口）、
// 截图保存路径工作区边界与敏感目录硬校验（IsSensitiveLocalPath）以及参数归一化辅助函数。
package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/workspace"
	"plume/internal/infra/storage/atomicfile"
)

// ErrScreenshotWorkspaceRequired 表示保存截图时缺少合法工作区根目录。
var ErrScreenshotWorkspaceRequired = errors.New("browser: screenshot savePath requires a workspace root directory")

type classifiedTarget struct {
	resolved   deskweb.ResolvedTarget
	origin     string
	host       string
	subject    string
	label      string
	isMetadata bool
}

// classifyTarget 校验并分类浏览器打开目标，全链路复用 deskweb.ResolveTarget 与 deskweb.NormalizeOrigin，
// 保证 :80/:443 端口与大小写归一化一致，并准确识别云元数据/SSRF 黑名单主机。
func classifyTarget(raw string, opts deskweb.PolicyOptions) (classifiedTarget, error) {
	resolved, err := deskweb.ResolveTarget(raw, opts)
	if err != nil {
		return classifiedTarget{}, err
	}
	if resolved.Kind == deskweb.TargetLocalHTML {
		return classifiedTarget{
			resolved: resolved,
			origin:   resolved.LocalPath,
			subject:  "browser:file:" + resolved.LocalPath,
			label:    resolved.DisplayLabel,
		}, nil
	}
	_, origin, host, ok := deskweb.NormalizeOrigin(resolved.URL)
	if !ok {
		return classifiedTarget{}, fmt.Errorf("browser: invalid http/https url %q", raw)
	}
	return classifiedTarget{
		resolved:   resolved,
		origin:     origin,
		host:       host,
		subject:    "browser:site:" + origin,
		label:      origin,
		isMetadata: browserdata.IsCloudMetadataHost(host),
	}, nil
}

// SaveBrowserScreenshotToFile 将截图 PNG 安全原子落盘到允许的工作区根目录内：
// 1. 无论相对路径还是绝对路径、是否含 ".."，一律解析祖先软链后强制校验位于 allowedRoots 边界内；
// 2. 强制经 deskweb.IsSensitiveLocalPath 拦截系统、凭据、浏览器配置（含 Windows 敏感目录）与 dataDir；
// 3. 拒绝覆盖已有符号链接或目录，使用 atomicfile.WritePrivate 原子写盘。
func SaveBrowserScreenshotToFile(
	cwd, homeDir, dataDir, rawPath string,
	pngBytes []byte,
	extraRoots ...string,
) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || len(pngBytes) == 0 {
		return "", nil
	}
	if strings.ContainsRune(trimmed, '\x00') || strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "", deskweb.ErrPathTraversal
	}
	if hasRawTraversalSegment(trimmed) {
		return "", deskweb.ErrPathTraversal
	}

	roots := collectScreenshotAllowedRoots(cwd, extraRoots)
	if len(roots) == 0 {
		return "", ErrScreenshotWorkspaceRequired
	}

	target := trimmed
	if !filepath.IsAbs(target) {
		base := strings.TrimSpace(cwd)
		if base == "" {
			base = roots[0]
		}
		target = filepath.Join(base, target)
	}
	cleaned := filepath.Clean(target)
	resolved, err := resolveWritablePathWithSymlinks(cleaned)
	if err != nil {
		return "", err
	}
	if !workspace.IsPathWithinAny(resolved, roots) {
		return "", deskweb.ErrPathTraversal
	}

	home := strings.TrimSpace(homeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if deskweb.IsSensitiveLocalPath(resolved, home, dataDir) {
		return "", deskweb.ErrSensitivePath
	}

	if err := os.MkdirAll(filepath.Dir(resolved), 0o700); err != nil {
		return "", err
	}
	if err := atomicfile.WritePrivate(resolved, pngBytes); err != nil {
		return "", err
	}
	return resolved, nil
}

func collectScreenshotAllowedRoots(cwd string, extraRoots []string) []string {
	var out []string
	add := func(r string) {
		if canon := workspace.CanonicalizePath(r); canon != "" && !slices.Contains(out, canon) {
			out = append(out, canon)
		}
	}
	add(cwd)
	for _, r := range extraRoots {
		add(r)
	}
	return out
}

func resolveWritablePathWithSymlinks(cleaned string) (string, error) {
	if linfo, err := os.Lstat(cleaned); err == nil {
		if linfo.Mode()&os.ModeSymlink != 0 || linfo.IsDir() {
			return "", deskweb.ErrPathTraversal
		}
	}
	// 向上查找最深已存在祖先目录并展开符号链接，阻断工作区内指向外部目录的符号链接逃逸。
	cur := cleaned
	var tail []string
	for {
		info, err := os.Lstat(cur)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				realBase, rErr := filepath.EvalSymlinks(cur)
				if rErr != nil {
					return "", deskweb.ErrPathTraversal
				}
				return joinTail(filepath.Clean(realBase), tail), nil
			}
			realBase, rErr := filepath.EvalSymlinks(cur)
			if rErr != nil {
				return "", deskweb.ErrPathTraversal
			}
			return joinTail(filepath.Clean(realBase), tail), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func joinTail(base string, reversedTail []string) string {
	out := base
	for i := len(reversedTail) - 1; i >= 0; i-- {
		out = filepath.Join(out, reversedTail[i])
	}
	return filepath.Clean(out)
}

func hasRawTraversalSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isBlankOrUncommittedURL(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	return lower == "about:blank" ||
		lower == "about:srcdoc" ||
		strings.HasPrefix(lower, "about:blank#") ||
		strings.HasPrefix(lower, "about:blank?")
}

func normalizeViewportInput(preset string, width, height int, zoom float64) deskweb.ViewportSpec {
	p := strings.ToLower(strings.TrimSpace(preset))
	if !slices.Contains([]string{"", "responsive", "desktop", "tablet", "mobile", "custom"}, p) {
		p = string(browserdata.ViewportResponsive)
	}
	return browserdata.NormalizeViewport(deskweb.ViewportSpec{
		Preset: deskweb.ViewportPreset(p),
		Width:  width,
		Height: height,
		Zoom:   zoom,
	})
}

func clampReadParams(offset, maxChars int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if maxChars <= 0 {
		maxChars = deskweb.DefaultReadChars
	}
	if maxChars > deskweb.MaxReadChars {
		maxChars = deskweb.MaxReadChars
	}
	return offset, maxChars
}

// ResolveOmniboxURL 按 2bA 单轨浏览器设置将命令或地址输入解析为合法本地 .html、网址或搜索 URL。
func ResolveOmniboxURL(settings browserdata.BrowserSettings, raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", deskweb.ErrEmptyTarget
	}
	if looksLikeLocalPath(trimmed) {
		return trimmed, nil
	}
	if strings.Contains(trimmed, "://") || hasExplicitScheme(trimmed) {
		if _, _, err := deskweb.ValidateOpenURLScheme(trimmed); err != nil {
			return "", err
		}
		return trimmed, nil
	}
	if !strings.ContainsAny(trimmed, " \t\r\n") {
		if res, ok := browserdata.ParseBareURLHost(trimmed); ok {
			return res.DefaultScheme + trimmed, nil
		}
	}
	return settings.SearchURL(trimmed), nil
}

func looksLikeLocalPath(s string) bool {
	low := strings.ToLower(s)
	if strings.HasPrefix(low, "file://") ||
		strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../") || strings.HasPrefix(s, "/") {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) &&
		s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	return !strings.Contains(s, "://") && (strings.HasSuffix(low, ".html") || strings.HasSuffix(low, ".htm"))
}

func hasExplicitScheme(s string) bool {
	idx := strings.IndexByte(s, ':')
	if idx <= 0 {
		return false
	}
	for i := 0; i < idx; i++ {
		ch := s[i]
		isLetter := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z')
		isRest := isLetter || (ch >= '0' && ch <= '9') || ch == '+' || ch == '-' || ch == '.'
		if (i == 0 && !isLetter) || (i > 0 && !isRest) {
			return false
		}
	}
	rest := s[idx+1:]
	return !(len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9')
}

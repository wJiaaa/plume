// policy.go 实现内置浏览器协议安全校验、本机单 .html 路径防穿越与敏感路径拦截、
// 站点/文件审批 Subject 归一化、地址栏输入解析以及外部链接分流策略。
package browser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// TargetKind 表示通过安全策略校验后的目标类型。
type TargetKind string

const (
	TargetHTTP      TargetKind = "http"
	TargetLocalHTML TargetKind = "local_html"
)

// ResolvedTarget 描述一条通过策略校验、可直接打开或授权的目标。
type ResolvedTarget struct {
	Kind            TargetKind
	URL             string   // http(s) 规范 URL，或 file:// 展示 URL
	LocalPath       string   // 仅 TargetLocalHTML 非空：解析符号链接后的规范绝对路径
	ApprovalSubject string   // browser:site:<origin> 或 browser:file:<canonicalPath>
	DisplayLabel    string   // 面向审批卡与 UI 的站点或文件名描述
	AllowedRoots    []string // 仅 TargetLocalHTML 非空：规范化后的允许根列表（CWD + ExtraRoots）
}

// SchemeBlockedError 表示目标 URL 协议不被内置浏览器放行，应交由系统浏览器或系统默认应用处理。
type SchemeBlockedError struct {
	Scheme string
	RawURL string
}

func (e *SchemeBlockedError) Error() string {
	return fmt.Sprintf("内置浏览器仅放行 http/https 与本机单 .html 文件，协议 %q 已拦截，请交由系统浏览器打开。", e.Scheme)
}

var (
	// ErrEmptyTarget 表示地址或路径为空。
	ErrEmptyTarget = errors.New("browser: empty url or path")
	// ErrInvalidLocalHTML 表示本机文件不存在、不是常规 .html/.htm 文件或路径非法。
	ErrInvalidLocalHTML = errors.New("browser: only existing single local .html/.htm files are allowed")
	// ErrSensitivePath 表示本机路径命中系统敏感目录、密钥目录或应用私有配置目录。
	ErrSensitivePath = errors.New("browser: local path targets a protected or sensitive location")
	// ErrPathTraversal 表示路径包含非法目录穿越。
	ErrPathTraversal = errors.New("browser: path traversal rejected")
)

// PolicyOptions 配置路径解析与敏感目录拦截上下文。
type PolicyOptions struct {
	CWD        string
	HomeDir    string
	DataDir    string
	ExtraRoots []string
}

// ResolveTarget 校验并归一化 Agent 或地址栏传入的 URL / 本地单 .html 路径。
// 规则：
//  1. 仅放行 http:// 与 https://；其余协议（如 mailto:/tel:/javascript:/data:/ftp:）返回 *SchemeBlockedError；
//  2. 本地单 .html 支持 file://、~/、绝对路径与相对 CWD 路径；强制 .html/.htm、拒绝目录穿越与敏感路径。
func ResolveTarget(raw string, opts PolicyOptions) (ResolvedTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ResolvedTarget{}, ErrEmptyTarget
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return ResolvedTarget{}, &SchemeBlockedError{Scheme: "unc", RawURL: trimmed}
	}
	if looksLikeLocalHTMLInput(trimmed) {
		return resolveLocalHTML(trimmed, opts)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ResolvedTarget{}, fmt.Errorf("browser: invalid url: %w", err)
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	switch scheme {
	case "http", "https":
		if strings.TrimSpace(parsed.Host) == "" {
			return ResolvedTarget{}, fmt.Errorf("browser: url %q missing host", trimmed)
		}
		origin := scheme + "://" + strings.ToLower(parsed.Host)
		return ResolvedTarget{
			Kind:            TargetHTTP,
			URL:             parsed.String(),
			ApprovalSubject: "browser:site:" + origin,
			DisplayLabel:    origin,
		}, nil
	case "file":
		return resolveLocalHTML(trimmed, opts)
	case "":
		return ResolvedTarget{}, fmt.Errorf("browser: url %q missing scheme (expected http://, https://, or local .html path)", trimmed)
	default:
		return ResolvedTarget{}, &SchemeBlockedError{Scheme: scheme, RawURL: trimmed}
	}
}

// ResolveOmniboxInput 把地址栏用户输入解析为可导航目标：
// 支持完整 URL、裸域名（如 example.com/docs）、localhost:3000、本地 .html 路径，其余一律转为搜索引擎查询。
func ResolveOmniboxInput(raw string, st Settings, opts PolicyOptions) (ResolvedTarget, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ResolvedTarget{}, ErrEmptyTarget
	}
	if looksLikeLocalHTMLInput(trimmed) || strings.HasPrefix(strings.ToLower(trimmed), "file://") {
		return resolveLocalHTML(trimmed, opts)
	}
	if strings.Contains(trimmed, "://") || hasExplicitScheme(trimmed) {
		return ResolveTarget(trimmed, opts)
	}
	if !strings.ContainsAny(trimmed, " \t\r\n") && looksLikeHostOrLoopback(trimmed) {
		scheme := "https://"
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") || strings.HasPrefix(lower, "[::1]") {
			scheme = "http://"
		}
		return ResolveTarget(scheme+trimmed, opts)
	}
	return ResolveTarget(st.SearchURL(trimmed), opts)
}

// ValidateLocalHTMLReopen 供 plume-local 协议每次读盘前复核规范路径的扩展名、敏感目录与工作区边界。
func ValidateLocalHTMLReopen(realPath string, opts PolicyOptions) error {
	clean := filepath.Clean(strings.TrimSpace(realPath))
	if clean == "" {
		return ErrInvalidLocalHTML
	}
	ext := strings.ToLower(filepath.Ext(clean))
	if ext != ".html" && ext != ".htm" {
		return ErrInvalidLocalHTML
	}
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if isSensitiveLocalPath(clean, home, opts.DataDir) {
		return ErrSensitivePath
	}
	if strings.TrimSpace(opts.CWD) != "" || len(opts.ExtraRoots) > 0 {
		roots := make([]string, 0, 1+len(opts.ExtraRoots))
		if strings.TrimSpace(opts.CWD) != "" {
			roots = append(roots, opts.CWD)
		}
		roots = append(roots, opts.ExtraRoots...)
		if !isPathWithinAny(clean, roots) {
			return ErrPathTraversal
		}
	}
	return nil
}

func looksLikeLocalHTMLInput(s string) bool {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		return true
	}
	if strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") || strings.HasPrefix(trimmed, "/") {
		return true
	}
	if len(trimmed) >= 3 && ((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) && trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/') {
		return true
	}
	if !strings.Contains(trimmed, "://") && (strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")) {
		return true
	}
	return false
}

func resolveLocalHTML(raw string, opts PolicyOptions) (ResolvedTarget, error) {
	rawPath := strings.TrimSpace(raw)
	if strings.HasPrefix(rawPath, `\\`) || strings.HasPrefix(rawPath, "//") {
		return ResolvedTarget{}, &SchemeBlockedError{Scheme: "unc", RawURL: rawPath}
	}
	if strings.HasPrefix(strings.ToLower(rawPath), "file://") {
		extracted, ok := extractFileURLPath(rawPath)
		if !ok {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		rawPath = extracted
	}
	if hasRawTraversalSegment(rawPath) {
		return ResolvedTarget{}, ErrPathTraversal
	}

	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if strings.HasPrefix(rawPath, "~/") || rawPath == "~" {
		if home == "" {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		rawPath = filepath.Join(home, strings.TrimPrefix(rawPath, "~/"))
	} else if !filepath.IsAbs(rawPath) {
		base := strings.TrimSpace(opts.CWD)
		if base == "" {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		rawPath = filepath.Join(base, rawPath)
	}

	cleaned := filepath.Clean(rawPath)
	ext := strings.ToLower(filepath.Ext(cleaned))
	if ext != ".html" && ext != ".htm" {
		return ResolvedTarget{}, ErrInvalidLocalHTML
	}
	info, err := os.Stat(cleaned)
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return ResolvedTarget{}, ErrInvalidLocalHTML
	}
	realPath, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return ResolvedTarget{}, ErrInvalidLocalHTML
	}
	realPath = filepath.Clean(realPath)
	if err := ValidateLocalHTMLReopen(realPath, opts); err != nil {
		return ResolvedTarget{}, err
	}

	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(realPath)}).String()
	return ResolvedTarget{
		Kind:            TargetLocalHTML,
		URL:             fileURL,
		LocalPath:       realPath,
		ApprovalSubject: "browser:file:" + realPath,
		DisplayLabel:    filepath.Base(realPath),
		AllowedRoots:    normalizePolicyRoots(opts),
	}, nil
}

func extractFileURLPath(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	unescaped, err := url.PathUnescape(u.Path)
	if err != nil || strings.TrimSpace(unescaped) == "" {
		return "", false
	}
	if runtime.GOOS == "windows" && len(unescaped) >= 3 && unescaped[0] == '/' && unescaped[2] == ':' {
		unescaped = unescaped[1:]
	}
	return unescaped, true
}

func normalizePolicyRoots(opts PolicyOptions) []string {
	var roots []string
	add := func(r string) {
		if c := canonicalizePath(r); c != "" && !slices.Contains(roots, c) {
			roots = append(roots, c)
		}
	}
	add(opts.CWD)
	for _, r := range opts.ExtraRoots {
		add(r)
	}
	return roots
}

func hasRawTraversalSegment(p string) bool {
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// canonicalizePath 对路径（含尚未创建的子目录）规范化符号链接，消除 macOS /var -> /private/var 等比对绕过。
func canonicalizePath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if real, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(real)
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				real = filepath.Join(real, tail[i])
			}
			return filepath.Clean(real)
		}
	}
}

func isPathWithinAny(target string, roots []string) bool {
	cleanTarget := canonicalizePath(target)
	if cleanTarget == "" {
		return false
	}
	for _, r := range roots {
		cleanRoot := canonicalizePath(r)
		if cleanRoot == "" {
			continue
		}
		rel, err := filepath.Rel(cleanRoot, cleanTarget)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func isSensitiveLocalPath(realPath, homeDir, dataDir string) bool {
	canonTarget := canonicalizePath(realPath)
	slashed := strings.ToLower(filepath.ToSlash(canonTarget))
	blockedPrefixes := []string{
		"/etc/", "/private/etc/", "/var/db/", "/private/var/db/",
		"/system/", "/library/keychains/", "/proc/", "/sys/", "/dev/",
	}
	for _, pfx := range blockedPrefixes {
		if strings.HasPrefix(slashed, pfx) {
			return true
		}
	}
	if strings.TrimSpace(homeDir) != "" {
		h := strings.TrimRight(strings.ToLower(filepath.ToSlash(canonicalizePath(homeDir))), "/")
		homeSensitive := []string{
			"/.ssh/", "/.aws/", "/.gnupg/", "/.kube/", "/.config/gcloud/",
			"/.config/google-chrome/", "/.config/chromium/",
			"/library/keychains/", "/library/application support/google/chrome/",
			"/library/cookies/", "/library/safari/",
			"/appdata/local/google/chrome/",
		}
		for _, sub := range homeSensitive {
			if strings.HasPrefix(slashed, h+sub) {
				return true
			}
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		if isPathWithinAny(canonTarget, []string{dataDir}) {
			return true
		}
	}
	return false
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
	// 排除 host:port 形式（冒号后紧跟纯数字端口或端口+路径）。
	rest := s[idx+1:]
	if len(rest) > 0 && rest[0] >= '0' && rest[0] <= '9' {
		return false
	}
	return true
}

func looksLikeHostOrLoopback(s string) bool {
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "127.0.0.1") || strings.HasPrefix(lower, "[::1]") {
		return true
	}
	host := s
	if slash := strings.IndexByte(host, '/'); slash >= 0 {
		host = host[:slash]
	}
	if colon := strings.LastIndexByte(host, ':'); colon >= 0 {
		host = host[:colon]
	}
	dot := strings.LastIndexByte(host, '.')
	return dot > 0 && dot < len(host)-1 && len(host)-dot-1 >= 2
}

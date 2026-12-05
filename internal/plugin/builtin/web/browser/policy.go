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
	URL             string // http(s) 规范 URL，或 file:// 展示 URL
	LocalPath       string // 仅 TargetLocalHTML 非空：解析符号链接后的规范绝对路径
	ApprovalSubject string // browser:site:<origin> 或 browser:file:<canonicalPath>
	DisplayLabel    string // 面向审批卡与 UI 的站点或文件名描述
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

// ShouldRouteExternalLinkInApp 判断应用内点击的外部链接是否应走内置浏览器。
// forceExternal（如按住 Shift 点击）始终强制交由系统浏览器。
func ShouldRouteExternalLinkInApp(rawURL string, st Settings, forceExternal bool) bool {
	if forceExternal || !st.DefaultOpenLinks {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	return (scheme == "http" || scheme == "https") && strings.TrimSpace(parsed.Host) != ""
}

// CanonicalURLKey 返回用于单会话同页去重的规范化键（去掉末尾斜杠差异与默认端口，保留路径、查询与片段）。
func CanonicalURLKey(rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return ""
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Host)
	if (scheme == "http" && strings.HasSuffix(host, ":80")) ||
		(scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	parsed.Scheme = scheme
	parsed.Host = host
	if parsed.Path == "/" {
		parsed.Path = ""
	}
	return parsed.String()
}

func looksLikeLocalHTMLInput(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(lower, "file://") {
		return true
	}
	if strings.HasPrefix(s, "~/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "/") {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	if !strings.Contains(s, "://") && (strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm")) {
		return true
	}
	return false
}

func resolveLocalHTML(raw string, opts PolicyOptions) (ResolvedTarget, error) {
	rawPath := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(rawPath), "file://") {
		u, err := url.Parse(rawPath)
		if err != nil {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		unescaped, err := url.PathUnescape(u.Path)
		if err != nil || strings.TrimSpace(unescaped) == "" {
			return ResolvedTarget{}, ErrInvalidLocalHTML
		}
		rawPath = unescaped
		if runtime.GOOS == "windows" && len(rawPath) >= 3 && rawPath[0] == '/' && rawPath[2] == ':' {
			rawPath = rawPath[1:]
		}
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
	realExt := strings.ToLower(filepath.Ext(realPath))
	if realExt != ".html" && realExt != ".htm" {
		return ResolvedTarget{}, ErrInvalidLocalHTML
	}
	if isSensitiveLocalPath(realPath, home, opts.DataDir) {
		return ResolvedTarget{}, ErrSensitivePath
	}

	// 相对路径解析后不得通过符号链接逃逸出工作目录或额外根（若存在 CWD 且原始输入非绝对/非 ~ 且非 file://）。
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "file://") &&
		!strings.HasPrefix(strings.TrimSpace(raw), "~/") &&
		!filepath.IsAbs(strings.TrimSpace(raw)) &&
		strings.TrimSpace(opts.CWD) != "" {
		cwdReal, cErr := filepath.EvalSymlinks(opts.CWD)
		if cErr != nil {
			cwdReal = filepath.Clean(opts.CWD)
		}
		if !isPathWithinAny(realPath, append([]string{cwdReal}, opts.ExtraRoots...)) {
			return ResolvedTarget{}, ErrPathTraversal
		}
	}

	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(realPath)}).String()
	return ResolvedTarget{
		Kind:            TargetLocalHTML,
		URL:             fileURL,
		LocalPath:       realPath,
		ApprovalSubject: "browser:file:" + realPath,
		DisplayLabel:    filepath.Base(realPath),
	}, nil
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

func isPathWithinAny(target string, roots []string) bool {
	cleanTarget := filepath.Clean(target)
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		cleanRoot := filepath.Clean(r)
		if rr, err := filepath.EvalSymlinks(cleanRoot); err == nil {
			cleanRoot = filepath.Clean(rr)
		}
		rel, err := filepath.Rel(cleanRoot, cleanTarget)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func isSensitiveLocalPath(realPath, homeDir, dataDir string) bool {
	slashed := strings.ToLower(filepath.ToSlash(filepath.Clean(realPath)))
	blockedPrefixes := []string{
		"/etc/", "/private/etc/", "/var/db/", "/private/var/db/",
		"/system/", "/library/keychains/", "/proc/", "/sys/", "/dev/",
	}
	for _, pfx := range blockedPrefixes {
		if strings.HasPrefix(slashed, pfx) {
			return true
		}
	}
	if homeDir != "" {
		h := strings.TrimRight(strings.ToLower(filepath.ToSlash(filepath.Clean(homeDir))), "/")
		if hr, err := filepath.EvalSymlinks(homeDir); err == nil {
			h = strings.TrimRight(strings.ToLower(filepath.ToSlash(filepath.Clean(hr))), "/")
		}
		homeSensitive := []string{
			"/.ssh/", "/.aws/", "/.gnupg/", "/.kube/", "/.config/gcloud/",
			"/library/keychains/", "/library/application support/google/chrome/",
			"/library/cookies/", "/library/safari/",
		}
		for _, sub := range homeSensitive {
			if strings.HasPrefix(slashed, h+sub) {
				return true
			}
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		if isPathWithinAny(realPath, []string{dataDir}) {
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

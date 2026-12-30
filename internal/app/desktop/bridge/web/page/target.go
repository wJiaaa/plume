// target.go 实现浏览器与预览共享的目标解析、本机单 .html 防穿越与防软链 TOCTOU 校验、
// 敏感路径识别、外链协议白名单与共享读取预算 MaxLocalHTMLBytes。
package page

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/workspace"
)

// MaxLocalHTMLBytes 限制单次受控读取本地单 .html/.htm 文件的最大字节数（16 MiB）。
const MaxLocalHTMLBytes = 16 * 1024 * 1024

// TargetKind 表示通过安全策略校验后的目标类型。
type TargetKind string

const (
	// TargetHTTP 表示已通过协议校验的 http/https 网页目标。
	TargetHTTP TargetKind = "http"
	// TargetLocalHTML 表示已通过路径与边界校验的本机单 .html/.htm 文件目标。
	TargetLocalHTML TargetKind = "local_html"
)

// ResolvedTarget 描述一条通过策略校验、可直接打开或授权的目标。
type ResolvedTarget struct {
	Kind            TargetKind
	URL             string
	LocalPath       string
	ApprovalSubject string
	DisplayLabel    string
	AllowedRoots    []string
}

// SchemeBlockedError 表示目标 URL 协议不被内置浏览器放行。
type SchemeBlockedError struct {
	Scheme string
	RawURL string
}

// Error 返回面向用户的协议拦截说明。
func (e *SchemeBlockedError) Error() string {
	return fmt.Sprintf("内置浏览器仅放行 http/https 与本机单 .html 文件，协议 %q 已拦截。", e.Scheme)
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

// ResolveTarget 校验并归一化 URL 或本地单 .html 路径（仅放行 http/https 与单 .html/.htm）。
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
		browserdata.RewriteUnspecifiedBindHost(parsed)
		origin := scheme + "://" + strings.ToLower(parsed.Host)
		return ResolvedTarget{
			Kind: TargetHTTP, URL: parsed.String(),
			ApprovalSubject: "browser:site:" + origin, DisplayLabel: origin,
		}, nil
	case "file":
		return resolveLocalHTML(trimmed, opts)
	case "":
		return ResolvedTarget{}, fmt.Errorf("browser: url %q missing scheme", trimmed)
	default:
		return ResolvedTarget{}, &SchemeBlockedError{Scheme: scheme, RawURL: trimmed}
	}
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
	if IsSensitiveLocalPath(clean, home, opts.DataDir) {
		return ErrSensitivePath
	}
	if strings.TrimSpace(opts.CWD) != "" || len(opts.ExtraRoots) > 0 {
		roots := make([]string, 0, 1+len(opts.ExtraRoots))
		if strings.TrimSpace(opts.CWD) != "" {
			roots = append(roots, opts.CWD)
		}
		roots = append(roots, opts.ExtraRoots...)
		if !workspace.IsPathWithinAny(clean, roots) {
			return ErrPathTraversal
		}
	}
	return nil
}

// ValidateLocalHTMLPathWithRoots 校验预览引用的本机单 .html/.htm 路径，强制限制在 cwd+extraRoots 边界内，
// 并同时返回规范化后的本地文件路径与授权根目录列表，避免调用方重复规范化。
func ValidateLocalHTMLPathWithRoots(rawPath, cwd, dataDir string, extraRoots []string) (string, []string, error) {
	roots := normalizePolicyRoots(PolicyOptions{CWD: cwd, ExtraRoots: extraRoots})
	if len(roots) == 0 {
		return "", nil, ErrLocalHTMLRejected
	}
	target, err := resolveLocalHTML(rawPath, PolicyOptions{CWD: cwd, DataDir: dataDir, ExtraRoots: extraRoots})
	if err != nil {
		return "", nil, ErrLocalHTMLRejected
	}
	return target.LocalPath, target.AllowedRoots, nil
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
	if err != nil || filepath.Clean(realPath) != clean {
		return nil, ErrLocalHTMLRejected
	}
	realPath = filepath.Clean(realPath)
	if err := ValidateLocalHTMLReopen(realPath, PolicyOptions{DataDir: dataDir, ExtraRoots: allowedRoots}); err != nil {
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
	raw, err := io.ReadAll(io.LimitReader(f, MaxLocalHTMLBytes+1))
	if err != nil || len(raw) > MaxLocalHTMLBytes {
		return nil, ErrLocalHTMLRejected
	}
	return raw, nil
}

func looksLikeLocalHTMLInput(s string) bool {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") ||
		strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, "./") ||
		strings.HasPrefix(trimmed, "../") || strings.HasPrefix(trimmed, "/") {
		return true
	}
	if len(trimmed) >= 3 &&
		((trimmed[0] >= 'a' && trimmed[0] <= 'z') || (trimmed[0] >= 'A' && trimmed[0] <= 'Z')) &&
		trimmed[1] == ':' && (trimmed[2] == '\\' || trimmed[2] == '/') {
		return true
	}
	return !strings.Contains(trimmed, "://") && (strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm"))
}

func resolveLocalHTML(raw string, opts PolicyOptions) (ResolvedTarget, error) {
	rawPath := strings.TrimSpace(raw)
	if strings.HasPrefix(rawPath, `\\`) || strings.HasPrefix(rawPath, "//") {
		return ResolvedTarget{}, &SchemeBlockedError{Scheme: "unc", RawURL: rawPath}
	}
	if strings.HasPrefix(strings.ToLower(rawPath), "file://") {
		extracted, ok := ExtractFileURLPath(rawPath)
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
		Kind: TargetLocalHTML, URL: fileURL, LocalPath: realPath,
		ApprovalSubject: "browser:file:" + realPath, DisplayLabel: filepath.Base(realPath),
		AllowedRoots: normalizePolicyRoots(opts),
	}, nil
}

// ExtractFileURLPath 将本机 file:// URL（仅允许空或 localhost 主机）解析为本地文件系统路径。
func ExtractFileURLPath(raw string) (string, bool) {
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
		if c := workspace.CanonicalizePath(r); c != "" && !slices.Contains(roots, c) {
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
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

// IsSensitiveLocalPath 校验系统、凭据、浏览器配置与应用私有路径，供本地页面和截图共用。
func IsSensitiveLocalPath(realPath, homeDir, dataDir string) bool {
	normalize := func(p string) string {
		return strings.TrimRight(strings.ToLower(strings.ReplaceAll(p, `\`, "/")), "/")
	}
	canonTarget := workspace.CanonicalizePath(realPath)
	if workspace.IsSecretPath(canonTarget) {
		return true
	}
	slashed := normalize(canonTarget) + "/"
	for _, pfx := range []string{
		"/etc/", "/private/etc/", "/var/db/", "/private/var/db/",
		"/system/", "/library/keychains/", "/proc/", "/sys/", "/dev/",
	} {
		if strings.HasPrefix(slashed, pfx) {
			return true
		}
	}
	// Windows 配置可能位于其他用户目录或重定向盘，按完整路径段匹配。
	for _, dir := range []string{
		"/windows/system32/config/", "/appdata/local/google/chrome/", "/appdata/local/chromium/",
		"/appdata/local/microsoft/edge/", "/appdata/local/mozilla/firefox/", "/appdata/roaming/mozilla/firefox/",
		"/microsoft/credentials/", "/microsoft/vault/", "/microsoft/protect/", "/microsoft/crypto/",
	} {
		if strings.Contains(slashed, dir) {
			return true
		}
	}
	if strings.TrimSpace(homeDir) != "" {
		h := normalize(workspace.CanonicalizePath(homeDir))
		for _, sub := range []string{
			"/.ssh/", "/.aws/", "/.gnupg/", "/.kube/", "/.config/gcloud/",
			"/.config/google-chrome/", "/.config/chromium/",
			"/library/keychains/", "/library/application support/google/chrome/",
			"/library/cookies/", "/library/safari/",
		} {
			if strings.HasPrefix(slashed, h+sub) {
				return true
			}
		}
	}
	return strings.TrimSpace(dataDir) != "" && workspace.IsPathWithinAny(canonTarget, []string{dataDir})
}

// ValidateOpenURLScheme 校验外链路由协议白名单（仅放行 http/https 与本地单 .html 候选）。
func ValidateOpenURLScheme(rawURL string) (scheme string, isLocalCandidate bool, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false, ErrEmptyTarget
	}
	if strings.HasPrefix(trimmed, `\\`) || strings.HasPrefix(trimmed, "//") {
		return "unc", false, &SchemeBlockedError{Scheme: "unc", RawURL: trimmed}
	}
	if looksLikeLocalHTMLInput(trimmed) {
		return "file", true, nil
	}
	parsed, pErr := url.Parse(trimmed)
	if pErr != nil {
		return "", false, fmt.Errorf("browser: invalid url: %w", pErr)
	}
	s := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if s == "http" || s == "https" {
		if strings.TrimSpace(parsed.Host) == "" {
			return s, false, fmt.Errorf("browser: url %q missing host", trimmed)
		}
		return s, false, nil
	}
	return s, false, &SchemeBlockedError{Scheme: s, RawURL: trimmed}
}

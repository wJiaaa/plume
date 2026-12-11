// policy.go 实现内置浏览器协议安全校验、本机单 .html 路径防穿越与敏感路径拦截、
// 站点/文件审批 Subject 归一化、地址栏输入解析以及外部链接分流策略。
package browser

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"plume/internal/core/workspace"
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
		if !workspace.IsPathWithinAny(clean, roots) {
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
	norm := strings.ReplaceAll(p, "\\", "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func isSensitiveLocalPath(realPath, homeDir, dataDir string) bool {
	canonTarget := workspace.CanonicalizePath(realPath)
	if workspace.IsSecretPath(canonTarget) {
		return true
	}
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
		h := strings.TrimRight(strings.ToLower(filepath.ToSlash(workspace.CanonicalizePath(homeDir))), "/")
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
		if workspace.IsPathWithinAny(canonTarget, []string{dataDir}) {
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

// isCanonicalMirrorOrigin 放行安全的同站规范镜像跳转（禁止 HTTPS→HTTP 降级、禁止私网/回环与任意兄弟子域）：
// 1. 同一主机的 http→https 升级或裸域↔www. 切换；
// 2. 必应官方区域镜像（www.bing.com / bing.com / cn.bing.com / global.bing.com）；
// 3. 维基百科桌面端↔移动版（<lang>.wikipedia.org ↔ <lang>.m.wikipedia.org）。
func isCanonicalMirrorOrigin(fromOrigin, toOrigin string) bool {
	fromScheme, _, fromHost, ok1 := NormalizeOrigin(fromOrigin)
	toScheme, _, toHost, ok2 := NormalizeOrigin(toOrigin)
	if !ok1 || !ok2 || IsPrivateOrLoopbackHost(fromHost) || IsPrivateOrLoopbackHost(toHost) {
		return false
	}
	if fromScheme == "https" && toScheme != "https" {
		return false
	}
	fromURL, err1 := url.Parse(fromOrigin)
	toURL, err2 := url.Parse(toOrigin)
	if err1 != nil || err2 != nil || fromURL.Port() != toURL.Port() {
		return false
	}
	if strings.TrimPrefix(fromHost, "www.") == strings.TrimPrefix(toHost, "www.") {
		return true
	}
	if toScheme == "https" && isBingOfficialHost(fromHost) && isBingOfficialHost(toHost) {
		return true
	}
	return toScheme == "https" && sameWikipediaLangHost(fromHost, toHost)
}

func isBingOfficialHost(host string) bool {
	switch host {
	case "bing.com", "www.bing.com", "cn.bing.com", "global.bing.com":
		return true
	default:
		return false
	}
}

func sameWikipediaLangHost(a, b string) bool {
	normWiki := func(h string) (string, bool) {
		if !strings.HasSuffix(h, ".wikipedia.org") {
			return "", false
		}
		prefix := strings.TrimSuffix(strings.TrimSuffix(h, ".wikipedia.org"), ".m")
		if prefix == "" || strings.Contains(prefix, ".") {
			return "", false
		}
		return prefix, true
	}
	la, ok1 := normWiki(a)
	lb, ok2 := normWiki(b)
	return ok1 && ok2 && la == lb
}

func hasRealPageTitle(title, pageURL string) bool {
	t := strings.TrimSpace(title)
	if t == "" || t == strings.TrimSpace(pageURL) {
		return false
	}
	lower := strings.ToLower(t)
	return !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://")
}

// IsCloudMetadataHost 判断主机名或 IP 是否命中云元数据服务或高危 SSRF 地址黑名单
// （如 169.254.0.0/16、fe80::/10、fd00:ec2::254、100.100.100.200、192.0.0.192、0.0.0.0 与主流云厂商 metadata 主机名）。
// 本地回环开发地址（localhost / 127.0.0.1 / ::1）不在此黑名单中，以便「完全访问」下顺畅调试本地页面。
func IsCloudMetadataHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return false
	}
	switch h {
	case "metadata", "metadata.google.internal", "metadata.goog",
		"instance-data", "instance-data.ec2.internal",
		"metadata.azure.internal", "metadata.tencentyun.com", "metadata.aliyun.internal":
		return true
	}
	if strings.HasSuffix(h, ".metadata.internal") || strings.HasSuffix(h, ".metadata.google.internal") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isCloudMetadataAddr(addr)
	}
	// 按 WHATWG URL IPv4 解析器规则复检 1–4 段十进制/十六进制(0x)/八进制(0前缀)及缩略段编码
	// （如 0251.0376.0251.0376、0xa9.0xfe.0xa9.0xfe、169.254.43518、169.16689662、2852039166）。
	if addr, ok := parseWHATWGIPv4(h); ok {
		return isCloudMetadataAddr(addr)
	}
	return false
}

func parseWHATWGIPv4(host string) (netip.Addr, bool) {
	parts := strings.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return netip.Addr{}, false
	}
	nums := make([]uint64, len(parts))
	for i, part := range parts {
		n, ok := parseWHATWGIPv4Number(part)
		if !ok {
			return netip.Addr{}, false
		}
		nums[i] = n
	}
	lastIdx := len(nums) - 1
	for i := 0; i < lastIdx; i++ {
		if nums[i] > 255 {
			return netip.Addr{}, false
		}
	}
	maxLast := uint64(1) << (8 * uint(5-len(nums)))
	if nums[lastIdx] >= maxLast {
		return netip.Addr{}, false
	}
	var ip uint32
	for i := 0; i < lastIdx; i++ {
		ip += uint32(nums[i]) << (8 * uint(3-i))
	}
	ip += uint32(nums[lastIdx])
	return netip.AddrFrom4([4]byte{byte(ip >> 24), byte(ip >> 16), byte(ip >> 8), byte(ip)}), true
}

func parseWHATWGIPv4Number(part string) (uint64, bool) {
	if part == "" {
		return 0, false
	}
	base := 10
	digits := part
	if strings.HasPrefix(part, "0x") {
		base = 16
		digits = part[2:]
		if digits == "" {
			return 0, true
		}
	} else if len(part) > 1 && part[0] == '0' {
		base = 8
		digits = part[1:]
	}
	for i := 0; i < len(digits); i++ {
		c := digits[i]
		switch base {
		case 8:
			if c < '0' || c > '7' {
				return 0, false
			}
		case 10:
			if c < '0' || c > '9' {
				return 0, false
			}
		case 16:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return 0, false
			}
		}
	}
	v, err := strconv.ParseUint(digits, base, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func isCloudMetadataAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() {
		return true
	}
	if addr.Is4() {
		b := addr.As4()
		if (b[0] == 100 && b[1] == 100 && b[2] == 100 && b[3] == 200) ||
			(b[0] == 192 && b[1] == 0 && b[2] == 0 && b[3] == 192) {
			return true
		}
	}
	if addr.String() == "fd00:ec2::254" {
		return true
	}
	return false
}

// IsCloudMetadataURL 判断 http/https URL 的目标主机是否命中云元数据/SSRF 黑名单。
func IsCloudMetadataURL(rawURL string) bool {
	_, _, host, ok := NormalizeOrigin(rawURL)
	if !ok {
		return false
	}
	return IsCloudMetadataHost(host)
}

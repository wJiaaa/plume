// browser_policy.go 实现内置浏览器与本地单 .html 的协议安全校验、防穿越与敏感路径拦截、
// 云元数据/私网/跨源导航守卫、外链协议白名单与 URL 规范化。
package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/core/workspace"
)

const (
	// BrowserPluginID 是内置浏览器插件的保留标识。
	BrowserPluginID = "plume.browser"
	// BrowserPanelKind 是内置浏览器在右侧多标签面板中的面板类型标识。
	BrowserPanelKind = "browser"
	// LocalScheme 是受控服务本机单 .html 文件的自定义 WebView 协议名。
	LocalScheme = "plume-local"

	// MaxTabsPerSession 限制单个会话内最多同时打开的标签页数量。
	MaxTabsPerSession = 20
	// MaxWarmSessions 限制后台保活的最近使用会话数量（不含当前轮正在使用浏览器的会话）。
	MaxWarmSessions = 3
	// DefaultReadChars 是单次读取正文默认返回字符上限。
	DefaultReadChars = 8000
	// MaxReadChars 是单次读取正文允许的最大字符上限。
	MaxReadChars = 40000
	// MaxInteractiveElements 是单次返回页面可操作元素的硬上限。
	MaxInteractiveElements = 120
	// DefaultStableWaitMs 是等待正文稳定的默认最大时长（5 秒）。
	DefaultStableWaitMs = 5000
	// MaxActSteps 限制单次批量动作流水线最多包含的步骤数。
	MaxActSteps = 20
	// DefaultWaitForTimeoutMs 是 wait_for 条件等待默认超时时长（5 秒）。
	DefaultWaitForTimeoutMs = 5000
	// MaxWaitForTimeoutMs 是 wait_for 条件等待允许的最大超时时长（10 秒）。
	MaxWaitForTimeoutMs = 10000
)

var (
	// ErrTabNotFound 表示目标标签页不存在。
	ErrTabNotFound = errors.New("browser: tab not found")
	// ErrTabLimitReached 表示当前会话已达到每会话 20 页上限。
	ErrTabLimitReached = fmt.Errorf("browser: tab limit reached (max %d per session)", MaxTabsPerSession)
)

// NormalizeOrigin 提取并规范化 http/https URL 的 origin（小写并去除默认端口）与纯主机名。
func NormalizeOrigin(rawURL string) (scheme, origin, host string, ok bool) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", "", false
	}
	s := strings.ToLower(strings.TrimSpace(parsed.Scheme))
	if s != "http" && s != "https" {
		return "", "", "", false
	}
	h := strings.ToLower(strings.TrimSpace(parsed.Host))
	if h == "" {
		return "", "", "", false
	}
	if (s == "http" && strings.HasSuffix(h, ":80")) || (s == "https" && strings.HasSuffix(h, ":443")) {
		h = h[:strings.LastIndex(h, ":")]
	}
	return s, s + "://" + h, strings.ToLower(strings.TrimSpace(parsed.Hostname())), true
}

// IsPrivateOrLoopbackHost 判断主机名或 IP 是否属于回环、内网私网、链路本地或未指定地址。
func IsPrivateOrLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(strings.Trim(host, "[]")))
	if h == "" {
		return false
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified()
	}
	return false
}

// CheckAgentNavigation 校验 Agent 模式下的页面导航是否被允许（拦截未获批跨源、私网/回环与非 http/https）。
func CheckAgentNavigation(currentURL, nextURL string, isApproved func(origin string) bool) (bool, string) {
	trimmed := strings.TrimSpace(nextURL)
	lower := strings.ToLower(trimmed)
	if trimmed == "" || lower == "about:blank" || lower == "about:srcdoc" {
		return true, ""
	}
	if strings.HasPrefix(lower, LocalScheme+"://") {
		curLower := strings.ToLower(strings.TrimSpace(currentURL))
		if strings.HasPrefix(curLower, LocalScheme+"://") {
			curU, err1 := url.Parse(curLower)
			nextU, err2 := url.Parse(lower)
			if err1 == nil && err2 == nil && curU.Host != "" && curU.Host == nextU.Host {
				return true, ""
			}
		}
		return false, "跨源跳转至本地受控协议已被拦截，请通过 browser_open 重新审批后访问"
	}
	_, nextOrigin, nextHost, ok := NormalizeOrigin(trimmed)
	if !ok {
		return false, fmt.Sprintf("Agent 模式下禁止跳转至非 http/https 地址 %q", trimmed)
	}
	if browserdata.IsCloudMetadataHost(nextHost) {
		return false, fmt.Sprintf("已拦截跳转至云元数据/高危保留地址 %s", nextOrigin)
	}
	if _, curOrigin, _, curOK := NormalizeOrigin(currentURL); curOK && (curOrigin == nextOrigin || isCanonicalMirrorOrigin(curOrigin, nextOrigin)) {
		return true, ""
	}
	if isApproved != nil && isApproved(nextOrigin) {
		return true, ""
	}
	if IsPrivateOrLoopbackHost(nextHost) {
		return false, fmt.Sprintf("已拦截跨源跳转至私网/回环地址 %s：该站点未获审批", nextOrigin)
	}
	return false, fmt.Sprintf("已拦截未获批的跨源跳转至 %s，请先向用户审批后再访问", nextOrigin)
}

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

func sameWikipediaLangHost(a, b string) bool {
	norm := func(h string) (string, bool) {
		if !strings.HasSuffix(h, ".wikipedia.org") {
			return "", false
		}
		pfx := strings.TrimSuffix(strings.TrimSuffix(h, ".wikipedia.org"), ".m")
		return pfx, pfx != "" && !strings.Contains(pfx, ".")
	}
	la, ok1 := norm(a)
	lb, ok2 := norm(b)
	return ok1 && ok2 && la == lb
}

// ShouldRouteExternalLinkInApp 判断应用内点击的外链是否应路由到内置浏览器。
func ShouldRouteExternalLinkInApp(rawURL string, st BrowserSettings, forceExternal bool) bool {
	if forceExternal || !st.DefaultOpenLinks {
		return false
	}
	_, _, _, ok := NormalizeOrigin(rawURL)
	return ok
}

// CanonicalURLKey 返回用于单会话同页去重的规范化键。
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
	if (scheme == "http" && strings.HasSuffix(host, ":80")) || (scheme == "https" && strings.HasSuffix(host, ":443")) {
		host = host[:strings.LastIndex(host, ":")]
	}
	parsed.Scheme = scheme
	parsed.Host = host
	if parsed.Path == "/" {
		parsed.Path = ""
	}
	return parsed.String()
}

func certTrustKey(host, fingerprint string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	fp := strings.ToLower(strings.TrimSpace(fingerprint))
	if h == "" {
		return ""
	}
	return h + "|" + fp
}

func certFingerprintHex(der []byte) string {
	if len(der) == 0 {
		return ""
	}
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func resolveCertErrorHost(e mygo.CertificateError) string {
	if h := strings.ToLower(strings.TrimSpace(e.Host)); h != "" {
		return h
	}
	if u, err := url.Parse(strings.TrimSpace(e.URL)); err == nil {
		return strings.ToLower(strings.TrimSpace(u.Hostname()))
	}
	return ""
}

func authPromptKey(host string, port int, realm string, isProxy bool) string {
	h := strings.ToLower(strings.TrimSpace(host))
	r := strings.TrimSpace(realm)
	proxyTag := "srv"
	if isProxy {
		proxyTag = "proxy"
	}
	return fmt.Sprintf("%s|%d|%s|%s", h, port, r, proxyTag)
}

func sitePermKey(origin, perm string) string {
	o := strings.ToLower(strings.TrimSpace(origin))
	k := strings.ToLower(strings.TrimSpace(perm))
	if o == "" || k == "" {
		return ""
	}
	return o + "|" + k
}

func normalizePermissionKinds(perms []mygo.Permission) []string {
	if len(perms) == 0 {
		return nil
	}
	out := make([]string, 0, len(perms))
	seen := make(map[string]struct{}, len(perms))
	for _, perm := range perms {
		k := strings.ToLower(strings.TrimSpace(string(perm)))
		if k == "" {
			continue
		}
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	return out
}

func effectiveURLPort(u *url.URL) int {
	if u == nil {
		return 0
	}
	if p := strings.TrimSpace(u.Port()); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			return n
		}
	}
	switch strings.ToLower(strings.TrimSpace(u.Scheme)) {
	case "https":
		return 443
	case "http":
		return 80
	default:
		return 0
	}
}

func sameAuthTarget(authHost string, authPort int, rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || !strings.EqualFold(host, strings.TrimSpace(authHost)) {
		return false
	}
	if authPort <= 0 {
		return true
	}
	return effectiveURLPort(u) == authPort
}

// ApproveOrigin 将已审批的 http/https 站点 origin 记入指定会话工作区白名单。
func (m *BrowserManager) ApproveOrigin(sessionID, rawURL string) {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	m.mutate(func(next *browserManagerState) bool {
		if next.approvedOrigins[sid] == nil {
			next.approvedOrigins[sid] = map[string]struct{}{}
		}
		next.approvedOrigins[sid][origin] = struct{}{}
		return true
	})
}

// IsOriginApproved 判断给定 URL 或 origin 是否位于指定会话工作区的已获批站点集合（兼容规范镜像站）。
func (m *BrowserManager) IsOriginApproved(sessionID, rawURL string) bool {
	_, origin, _, ok := NormalizeOrigin(rawURL)
	if !ok {
		return false
	}
	set := m.loadState().approvedOrigins[m.resolvePoolSID(sessionID)]
	if _, allowed := set[origin]; allowed {
		return true
	}
	for approved := range set {
		if isCanonicalMirrorOrigin(approved, origin) {
			return true
		}
	}
	return false
}

// ApproveFile 将已审批的本地单 .html 规范路径记入指定会话工作区白名单。
func (m *BrowserManager) ApproveFile(sessionID, localPath string) {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return
	}
	sid := m.resolvePoolSID(sessionID)
	m.mutate(func(next *browserManagerState) bool {
		if next.approvedFiles[sid] == nil {
			next.approvedFiles[sid] = map[string]struct{}{}
		}
		next.approvedFiles[sid][canon] = struct{}{}
		return true
	})
}

// IsFileApproved 判断本地文件路径是否已位于指定会话工作区获批集合中。
func (m *BrowserManager) IsFileApproved(sessionID, localPath string) bool {
	canon := workspace.CanonicalizePath(localPath)
	if canon == "" {
		return false
	}
	_, ok := m.loadState().approvedFiles[m.resolvePoolSID(sessionID)][canon]
	return ok
}

// CheckPageApproved 统一复核当前页面是否处于会话获批集合并返回规范页面标识；
// 对 about:blank / about:srcdoc / 空地址等未提交空白页（且无本地 HTML 路径）返回 ("", false)，绝不将其视为可审批站点。
func (m *BrowserManager) CheckPageApproved(sessionID, curURL, infoLocalPath string) (string, bool) {
	trimmed := strings.TrimSpace(curURL)
	if _, origin, _, isHTTP := NormalizeOrigin(trimmed); isHTTP {
		return origin, m.IsOriginApproved(sessionID, origin)
	}
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "file://") {
		if extracted, ok := webpage.ExtractFileURLPath(trimmed); ok {
			canon := workspace.CanonicalizePath(extracted)
			return canon, canon != "" && m.IsFileApproved(sessionID, canon)
		}
		return trimmed, false
	}
	if strings.TrimSpace(infoLocalPath) != "" && (isBlankOrUncommittedURL(trimmed) || strings.HasPrefix(lower, LocalScheme+"://")) {
		canon := workspace.CanonicalizePath(infoLocalPath)
		return canon, canon != "" && m.IsFileApproved(sessionID, canon)
	}
	if isBlankOrUncommittedURL(trimmed) {
		return "", false
	}
	return trimmed, false
}

func (s *Service) policyOptionsFor(sessionID string, extraRoots []string) webpage.PolicyOptions {
	opts := webpage.PolicyOptions{DataDir: s.opts.DataDir}
	if s.opts.ResolveSessionCWD != nil {
		opts.CWD = s.opts.ResolveSessionCWD(sessionID)
	}
	if len(extraRoots) > 0 {
		opts.ExtraRoots = append([]string(nil), extraRoots...)
	}
	return opts
}

// RouteOpenURL 按严格协议白名单分流外链与本地单 .html，绝不将 file:///smb:///UNC/javascript: 交给系统 OpenExternal。
func (s *Service) RouteOpenURL(ctx context.Context, lease webpage.Lease, rawURL, sessionID string, forceExternal bool) error {
	_, isLocalCandidate, err := webpage.ValidateOpenURLScheme(rawURL)
	if err != nil {
		return err
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && s.opts.ActiveSessionID != nil {
		sid = strings.TrimSpace(s.opts.ActiveSessionID())
	}
	if isLocalCandidate {
		if forceExternal {
			return &webpage.SchemeBlockedError{Scheme: "file", RawURL: rawURL}
		}
	} else if !ShouldRouteExternalLinkInApp(rawURL, s.browserSettings.Get(), forceExternal) {
		if s.opts.OpenExternalURL != nil {
			return s.opts.OpenExternalURL(rawURL, sid, forceExternal)
		}
		return mygo.Shell.OpenExternal(rawURL)
	}
	target, rErr := webpage.ResolveTarget(rawURL, s.policyOptionsFor(sid, nil))
	if rErr != nil {
		return rErr
	}
	_, _, oErr := s.browserMgr.OpenTabWithLease(ctx, lease, sid, "", target, true, false)
	return oErr
}

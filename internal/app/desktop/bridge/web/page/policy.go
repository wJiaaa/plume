// policy.go 实现内置浏览器与后台搜索共享的纯 URL/Origin/导航策略、私网与云元数据校验、
// 搜索引擎官方域名匹配、外链分流判断以及证书/HTTP 认证/站点权限键辅助函数。
package page

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"plume/internal/app/state/extensions/browserdata"
)

const (
	// BrowserPluginID 是内置浏览器模块的保留标识。
	BrowserPluginID = "plume.browser"
	// BrowserPanelKind 是内置浏览器在右侧多标签面板中的面板类型标识。
	BrowserPanelKind = "browser"
	// LocalScheme 是受控服务本机单 .html 文件的自定义 WebView 协议名。
	LocalScheme = "plume-local"
)

// IsBlankOrUncommittedURL 判断地址是否为空、about:blank 或 about:srcdoc 等未提交空白页。
func IsBlankOrUncommittedURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return low == "" || low == "about:blank" || low == "about:srcdoc"
}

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

// IsCloudMetadataURL 判断 http/https URL 的目标主机是否命中云元数据/SSRF 黑名单。
func IsCloudMetadataURL(rawURL string) bool {
	_, _, host, ok := NormalizeOrigin(rawURL)
	return ok && browserdata.IsCloudMetadataHost(host)
}

// IsBingOfficialHost 判断主机名是否属于必应官方规范镜像域名。
func IsBingOfficialHost(host string) bool {
	switch host {
	case "bing.com", "www.bing.com", "cn.bing.com", "global.bing.com":
		return true
	default:
		return false
	}
}

// 仅接受搜索站点公布的完整后缀，未知后缀默认拒绝。来源 https://www.google.com/supported_domains
var googleSearchSuffixes = strings.Fields(`
com ad ae com.af com.ag al am co.ao com.ar as at com.au az ba com.bd be bf bg com.bh bi bj com.bn com.bo com.br bs bt co.bw by
com.bz ca cd cf cg ch ci co.ck cl cm cn com.co co.cr com.cu cv com.cy cz de dj dk dm com.do dz com.ec ee com.eg es com.et fi
com.fj fm fr ga ge gg com.gh com.gi gl gm gr com.gt gy com.hk hn hr ht hu co.id ie co.il im co.in iq is it je com.jm jo co.jp
co.ke com.kh ki kg co.kr com.kw kz la com.lb li lk co.ls lt lu lv com.ly co.ma md me mg mk ml com.mm mn com.mt mu mv mw com.mx
com.my co.mz com.na com.ng com.ni ne nl no com.np nr nu co.nz com.om com.pa com.pe com.pg com.ph com.pk pl pn com.pr ps pt
com.py com.qa ro ru rw com.sa com.sb sc se com.sg sh si sk com.sl sn so sm sr st com.sv td tg co.th com.tj tl tm tn to com.tr
tt com.tw co.tz com.ua co.ug co.uk com.uy co.uz com.vc com.ve co.vi com.vn vu ws rs co.za co.zm co.zw cat
`)

func isGoogleSearchHost(host string) bool {
	for len(host) > 0 && len(host) <= 253 {
		label, suffix, _ := strings.Cut(host, ".")
		if !browserdata.IsSingleLabelHostname(label) {
			return false
		}
		if label == "google" && slices.Contains(googleSearchSuffixes, suffix) {
			return true
		}
		host = suffix
	}
	return false
}

// IsAllowedEngineHost 判断后台搜索槽位导航目标主机是否属于指定搜索引擎的允许域名范围。
func IsAllowedEngineHost(engineID, configuredOrigin, host string) bool {
	switch strings.ToLower(strings.TrimSpace(engineID)) {
	case "bing":
		return host == "bing.com" || strings.HasSuffix(host, ".bing.com") || strings.HasSuffix(host, ".microsoft.com")
	case "google":
		return isGoogleSearchHost(host)
	case "duckduckgo":
		return host == "duckduckgo.com" || strings.HasSuffix(host, ".duckduckgo.com")
	case "baidu":
		return host == "baidu.com" || strings.HasSuffix(host, ".baidu.com")
	default:
		_, _, cfgHost, ok := NormalizeOrigin(configuredOrigin)
		return ok && strings.TrimPrefix(host, "www.") == strings.TrimPrefix(cfgHost, "www.")
	}
}

// IsCanonicalMirrorOrigin 判断两个公网 origin 是否互为可信规范镜像站（www 变体、必应官方或同语种维基）。
func IsCanonicalMirrorOrigin(fromOrigin, toOrigin string) bool {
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
	if toScheme == "https" && IsBingOfficialHost(fromHost) && IsBingOfficialHost(toHost) {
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
	if _, curOrigin, _, curOK := NormalizeOrigin(currentURL); curOK && (curOrigin == nextOrigin || IsCanonicalMirrorOrigin(curOrigin, nextOrigin)) {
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

// ShouldRouteExternalLinkInApp 判断应用内点击的外链是否应路由到内置浏览器。
func ShouldRouteExternalLinkInApp(rawURL string, st browserdata.BrowserSettings, forceExternal bool) bool {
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

// CertTrustKey 构造证书临时信任白名单键（host|fingerprint）。
func CertTrustKey(host, fingerprint string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	fp := strings.ToLower(strings.TrimSpace(fingerprint))
	if h == "" {
		return ""
	}
	return h + "|" + fp
}

// CertFingerprintHex 计算 DER 证书字节的 SHA-256 大写十六进制指纹。
func CertFingerprintHex(der []byte) string {
	if len(der) == 0 {
		return ""
	}
	sum := sha256.Sum256(der)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

// ResolveCertErrorHost 从证书错误事件提取规范化小写主机名。
func ResolveCertErrorHost(e mygo.CertificateError) string {
	if h := strings.ToLower(strings.TrimSpace(e.Host)); h != "" {
		return h
	}
	if u, err := url.Parse(strings.TrimSpace(e.URL)); err == nil {
		return strings.ToLower(strings.TrimSpace(u.Hostname()))
	}
	return ""
}

// AuthPromptKey 构造 HTTP 基础认证提示的去重与记忆键。
func AuthPromptKey(host string, port int, realm string, isProxy bool) string {
	h := strings.ToLower(strings.TrimSpace(host))
	r := strings.TrimSpace(realm)
	proxyTag := "srv"
	if isProxy {
		proxyTag = "proxy"
	}
	return fmt.Sprintf("%s|%d|%s|%s", h, port, r, proxyTag)
}

// SitePermKey 构造站点级权限记忆键（origin|permission）。
func SitePermKey(origin, perm string) string {
	o := strings.ToLower(strings.TrimSpace(origin))
	k := strings.ToLower(strings.TrimSpace(perm))
	if o == "" || k == "" {
		return ""
	}
	return o + "|" + k
}

// NormalizePermissionKinds 去重并规范化浏览器权限名称列表。
func NormalizePermissionKinds(perms []mygo.Permission) []string {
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

// SameAuthTarget 判断目标 URL 的主机与端口是否匹配当前待审 HTTP 认证请求。
func SameAuthTarget(authHost string, authPort int, rawURL string) bool {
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

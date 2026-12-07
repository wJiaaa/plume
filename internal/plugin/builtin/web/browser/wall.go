// wall.go 实现登录墙/验证墙检测、Agent 跨源导航与私网拦截、外链白名单与 URL 规范化。
package browser

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
)

// WallKind 标识页面当前阻断自动化的墙类型。
type WallKind string

const (
	WallNone         WallKind = ""
	WallSignIn       WallKind = "sign-in"
	WallVerification WallKind = "verification"
)

// WallInputSignal 描述页面（含同源 iframe）采集到的单个表单输入特征。
type WallInputSignal struct {
	Type         string `json:"type"`
	Name         string `json:"name,omitempty"`
	ID           string `json:"id,omitempty"`
	Autocomplete string `json:"autocomplete,omitempty"`
	InputMode    string `json:"inputMode,omitempty"`
	Placeholder  string `json:"placeholder,omitempty"`
	AriaLabel    string `json:"ariaLabel,omitempty"`
	Visible      bool   `json:"visible"`
	InSameOrigin bool   `json:"inSameOrigin,omitempty"`
}

// WallWidgetSignal 描述页面（含同源 iframe）采集到的单个验证组件/iframe 特征。
type WallWidgetSignal struct {
	Tag       string `json:"tag,omitempty"`
	Src       string `json:"src,omitempty"`
	ID        string `json:"id,omitempty"`
	ClassName string `json:"className,omitempty"`
	Title     string `json:"title,omitempty"`
	Text      string `json:"text,omitempty"`
	Visible   bool   `json:"visible"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
}

// WallSignals 汇总来自主文档与同源 iframe 的墙检测快照。
type WallSignals struct {
	URL     string             `json:"url,omitempty"`
	Title   string             `json:"title,omitempty"`
	Inputs  []WallInputSignal  `json:"inputs,omitempty"`
	Widgets []WallWidgetSignal `json:"widgets,omitempty"`
}

// WallResult 是登录墙/验证墙检测的结构化结果。
type WallResult struct {
	Wall     WallKind `json:"wall,omitempty"`
	Provider string   `json:"wallProvider,omitempty"`
	Reason   string   `json:"wallReason,omitempty"`
	Hint     string   `json:"wallHint,omitempty"`
}

// DetectWall 根据主文档与同源 iframe 信号判定是否命中验证墙或登录墙。
// 优先级：先判验证墙（明确的人机校验拦截），再判登录墙（可见密码或 OTP 框）。
func DetectWall(sig WallSignals) WallResult {
	if provider, reason, ok := detectVerificationWall(sig.Widgets); ok {
		return WallResult{
			Wall:     WallVerification,
			Provider: provider,
			Reason:   reason,
			Hint:     fmt.Sprintf("Detected %s verification challenge. Do NOT attempt to bypass it; call ask_user to let the user complete verification in the built-in browser tab, then continue.", provider),
		}
	}
	if reason, ok := detectSignInWall(sig.Inputs); ok {
		return WallResult{
			Wall:   WallSignIn,
			Reason: reason,
			Hint:   "Detected sign-in / OTP wall. Do NOT guess credentials; call ask_user to let the user sign in inside the built-in browser tab, then continue.",
		}
	}
	return WallResult{}
}

func detectSignInWall(inputs []WallInputSignal) (string, bool) {
	for _, in := range inputs {
		if !in.Visible {
			continue
		}
		typ := strings.ToLower(strings.TrimSpace(in.Type))
		if typ == "password" {
			if in.InSameOrigin {
				return "visible password input in same-origin iframe", true
			}
			return "visible password input", true
		}
		if isOTPInput(in) {
			if in.InSameOrigin {
				return "visible OTP/verification-code input in same-origin iframe", true
			}
			return "visible OTP/verification-code input", true
		}
	}
	return "", false
}

func isOTPInput(in WallInputSignal) bool {
	ac := strings.ToLower(strings.TrimSpace(in.Autocomplete))
	if ac == "one-time-code" {
		return true
	}
	typ := strings.ToLower(strings.TrimSpace(in.Type))
	if typ != "" && typ != "text" && typ != "tel" && typ != "number" {
		return false
	}
	joined := strings.ToLower(strings.Join([]string{
		in.Name, in.ID, in.Placeholder, in.AriaLabel,
	}, " "))
	for _, kw := range []string{
		"otp", "totp", "2fa", "mfa", "passcode", "one-time", "verification code",
		"verify code", "sms code", "验证码", "动态码", "校验码",
	} {
		if strings.Contains(joined, kw) {
			return true
		}
	}
	return false
}

func detectVerificationWall(widgets []WallWidgetSignal) (provider, reason string, ok bool) {
	for _, w := range widgets {
		if !w.Visible {
			continue
		}
		if w.Width > 0 && w.Height > 0 && (w.Width < 12 || w.Height < 12) {
			continue
		}
		if isRecaptchaV3BadgeOrHidden(w) {
			continue
		}
		if prov, matched := matchVerificationProvider(w); matched {
			return prov, fmt.Sprintf("visible %s verification widget", prov), true
		}
	}
	return "", "", false
}

func isRecaptchaV3BadgeOrHidden(w WallWidgetSignal) bool {
	cls := strings.ToLower(w.ClassName)
	src := strings.ToLower(w.Src)
	id := strings.ToLower(w.ID)
	if strings.Contains(cls, "grecaptcha-badge") || strings.Contains(id, "grecaptcha-badge") {
		return true
	}
	if strings.Contains(src, "recaptcha") && (strings.Contains(src, "size=invisible") || strings.Contains(src, "/anchor?") && strings.Contains(src, "badge=")) {
		// 仅排除明确 invisible/v3 徽章，可见挑战 bframe 仍会命中。
		if !strings.Contains(src, "/bframe") && strings.Contains(src, "size=invisible") {
			return true
		}
	}
	if strings.Contains(cls, "cf-turnstile-hidden") || strings.Contains(cls, "hcaptcha-hidden") {
		return true
	}
	return false
}

func matchVerificationProvider(w WallWidgetSignal) (string, bool) {
	src := strings.ToLower(w.Src)
	cls := strings.ToLower(w.ClassName)
	id := strings.ToLower(w.ID)
	title := strings.ToLower(w.Title)
	text := strings.ToLower(w.Text)
	all := src + " " + cls + " " + id + " " + title + " " + text

	switch {
	case strings.Contains(src, "google.com/recaptcha") ||
		strings.Contains(src, "recaptcha.net/recaptcha") ||
		strings.Contains(cls, "g-recaptcha") ||
		strings.Contains(title, "recaptcha"):
		return "reCAPTCHA", true
	case strings.Contains(src, "hcaptcha.com") ||
		strings.Contains(cls, "h-captcha") ||
		strings.Contains(title, "hcaptcha"):
		return "hCaptcha", true
	case strings.Contains(src, "challenges.cloudflare.com") ||
		strings.Contains(cls, "cf-turnstile") ||
		strings.Contains(id, "cf-turnstile") ||
		strings.Contains(title, "cloudflare security challenge"):
		return "Cloudflare Turnstile", true
	case strings.Contains(all, "geetest") ||
		strings.Contains(cls, "gt_holder") ||
		strings.Contains(cls, "geetest_"):
		return "Geetest", true
	case strings.Contains(src, "alicdn.com/sd/ncpc") ||
		strings.Contains(src, "aliyun") && strings.Contains(all, "captcha") ||
		strings.Contains(cls, "nc-container") ||
		strings.Contains(id, "aliyun-captcha") ||
		strings.Contains(id, "nc_1_wrapper"):
		return "Aliyun Captcha", true
	case strings.Contains(src, "tcaptcha.qq.com") ||
		strings.Contains(src, "captcha.gtimg.com") ||
		strings.Contains(id, "tcaptcha") ||
		strings.Contains(cls, "tcaptcha"):
		return "Tencent TCaptcha", true
	default:
		return "", false
	}
}

// NormalizeOrigin 提取并规范化 http/https URL 的 origin（小写 scheme+host，去除默认端口 :80/:443）与纯主机名。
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

// CheckAgentNavigation 校验 Agent 模式下的页面导航是否被允许：
// 同 origin 放行；跨源（含重定向与 JS 跳转）必须目标 origin 已在会话获批站点集合中，
// 且禁止未获批跨源跳往私网/回环地址或任意非 http(s) 协议。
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
		return false, fmt.Sprintf("Agent 模式下禁止跳转至非 http/https 地址 %q，请通过 browser_open 重新审批", trimmed)
	}
	if _, curOrigin, _, curOK := NormalizeOrigin(currentURL); curOK && (curOrigin == nextOrigin || isCanonicalMirrorOrigin(curOrigin, nextOrigin)) {
		return true, ""
	}
	if isApproved != nil && isApproved(nextOrigin) {
		return true, ""
	}
	if IsPrivateOrLoopbackHost(nextHost) {
		return false, fmt.Sprintf("已拦截跨源跳转至私网/回环地址 %s：该站点未获审批，请先通过 browser_open 向用户重新审批", nextOrigin)
	}
	return false, fmt.Sprintf("已拦截未获批的跨源跳转至 %s，请先通过 browser_open 向用户重新审批后再访问", nextOrigin)
}

// ValidateOpenURLScheme 校验外链路由（a.Bus.OpenURL）的协议白名单：
// 仅放行 http/https 外链，以及可交由内置浏览器进一步做本地单 .html 策略校验的本地候选；
// 严禁把 file://、smb://、UNC \\host\share、javascript:、data: 等交给系统 OpenExternal。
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
	switch s {
	case "http", "https":
		if strings.TrimSpace(parsed.Host) == "" {
			return s, false, fmt.Errorf("browser: url %q missing host", trimmed)
		}
		return s, false, nil
	default:
		return s, false, &SchemeBlockedError{Scheme: s, RawURL: trimmed}
	}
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

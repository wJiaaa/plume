// wall.go 实现登录墙（可见密码/OTP 输入框含同源 iframe）与验证墙（reCAPTCHA/hCaptcha/Turnstile/极验/阿里/腾讯，
// 显式排除 reCAPTCHA v3 徽章与隐藏挂件）的纯 Go 判定与人工接管指引生成。
package browser

import (
	"fmt"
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

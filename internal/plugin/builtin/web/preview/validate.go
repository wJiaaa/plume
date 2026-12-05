// validate.go 实现交互网页预览的全部安全与配额校验：
// plume.state ≤16KB JSON、plume.tweak 12×12×12、plume.send ≤2000 字 + 真手势 + 只读禁发、
// 本地单 .html 路径防穿越、虚拟文件清洗、严格 CSP 生成与流式草稿去脚本摘要。
package preview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// TweakControlType 枚举 plume.tweak 支持的原生旋钮控件类型。
type TweakControlType string

const (
	TweakSlider TweakControlType = "slider"
	TweakNumber TweakControlType = "number"
	TweakToggle TweakControlType = "toggle"
	TweakSelect TweakControlType = "select"
	TweakColor  TweakControlType = "color"
	TweakText   TweakControlType = "text"
)

// TweakOption 描述下拉控件的单个选项。
type TweakOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// TweakControl 描述单个可调参数控件定义与当前值。
type TweakControl struct {
	Key     string           `json:"key"`
	Label   string           `json:"label"`
	Type    TweakControlType `json:"type"`
	Value   any              `json:"value,omitempty"`
	Min     float64          `json:"min,omitempty"`
	Max     float64          `json:"max,omitempty"`
	Step    float64          `json:"step,omitempty"`
	Options []TweakOption    `json:"options,omitempty"`
}

// TweakGroup 描述 plume.tweak 旋钮栏的一个参数分组。
type TweakGroup struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Controls []TweakControl `json:"controls"`
}

// TweakSchema 是完整校验后的旋钮栏定义。
type TweakSchema struct {
	Groups []TweakGroup `json:"groups"`
}

// ValidateStateJSON 校验并压缩规范化 plume.state JSON，强制 ≤ 16 KiB。
func ValidateStateJSON(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return json.RawMessage(`{}`), nil
	}
	if !json.Valid(trimmed) {
		return nil, ErrInvalidStateJSON
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, trimmed); err != nil {
		return nil, ErrInvalidStateJSON
	}
	if compact.Len() > MaxStateBytes {
		return nil, fmt.Errorf("%w: got %d bytes (max %d)", ErrStateTooLarge, compact.Len(), MaxStateBytes)
	}
	return json.RawMessage(compact.Bytes()), nil
}

// ValidateTweakSchema 严格校验 plume.tweak 配额：≤12 组 × ≤12 控件 × ≤12 下拉项。
func ValidateTweakSchema(schema TweakSchema) (TweakSchema, error) {
	if len(schema.Groups) > MaxTweakGroups {
		return TweakSchema{}, fmt.Errorf("%w: %d groups (max %d)", ErrTweakLimitExceeded, len(schema.Groups), MaxTweakGroups)
	}
	seenKeys := map[string]struct{}{}
	out := TweakSchema{Groups: make([]TweakGroup, 0, len(schema.Groups))}
	for gi, grp := range schema.Groups {
		if len(grp.Controls) > MaxTweakControls {
			return TweakSchema{}, fmt.Errorf("%w: group %d has %d controls (max %d)", ErrTweakLimitExceeded, gi, len(grp.Controls), MaxTweakControls)
		}
		ng := TweakGroup{
			ID:       strings.TrimSpace(grp.ID),
			Title:    strings.TrimSpace(grp.Title),
			Controls: make([]TweakControl, 0, len(grp.Controls)),
		}
		if ng.ID == "" {
			ng.ID = fmt.Sprintf("grp-%d", gi+1)
		}
		if ng.Title == "" {
			ng.Title = ng.ID
		}
		for ci, ctrl := range grp.Controls {
			key := strings.TrimSpace(ctrl.Key)
			if key == "" {
				return TweakSchema{}, fmt.Errorf("%w: empty control key in group %q index %d", ErrTweakLimitExceeded, ng.ID, ci)
			}
			if _, dup := seenKeys[key]; dup {
				return TweakSchema{}, fmt.Errorf("%w: duplicate control key %q", ErrTweakLimitExceeded, key)
			}
			seenKeys[key] = struct{}{}
			typ := TweakControlType(strings.ToLower(strings.TrimSpace(string(ctrl.Type))))
			switch typ {
			case TweakSlider, TweakNumber, TweakToggle, TweakSelect, TweakColor, TweakText:
			default:
				return TweakSchema{}, fmt.Errorf("%w: unsupported control type %q", ErrTweakLimitExceeded, ctrl.Type)
			}
			if typ == TweakSelect {
				if len(ctrl.Options) == 0 || len(ctrl.Options) > MaxTweakOptions {
					return TweakSchema{}, fmt.Errorf("%w: select %q has %d options (allowed 1..%d)", ErrTweakLimitExceeded, key, len(ctrl.Options), MaxTweakOptions)
				}
			}
			label := strings.TrimSpace(ctrl.Label)
			if label == "" {
				label = key
			}
			nc := ctrl
			nc.Key = key
			nc.Label = label
			nc.Type = typ
			if typ == TweakSlider && nc.Max <= nc.Min {
				nc.Min, nc.Max = 0, 100
			}
			if (typ == TweakSlider || typ == TweakNumber) && nc.Step <= 0 {
				nc.Step = 1
			}
			ng.Controls = append(ng.Controls, nc)
		}
		out.Groups = append(out.Groups, ng)
	}
	return out, nil
}

// ValidateSend 校验 plume.send(text)：非空、≤2000 Unicode 字符、必须真实点击/提交触发、只读会话禁发。
func ValidateSend(text string, trustedGesture bool, sessionReadOnly bool) (string, error) {
	if sessionReadOnly {
		return "", ErrSendReadOnly
	}
	if !trustedGesture {
		return "", ErrSendUntrusted
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", fmt.Errorf("preview: plume.send text is empty")
	}
	if n := utf8.RuneCountInString(trimmed); n > MaxSendChars {
		return "", fmt.Errorf("%w: got %d chars (max %d)", ErrSendTooLong, n, MaxSendChars)
	}
	return trimmed, nil
}

// ValidateLocalHTMLPath 校验预览引用的本机单 .html/.htm 文件路径；仅放行单个常规 HTML 文件，绝不开放工作目录。
func ValidateLocalHTMLPath(rawPath, cwd, dataDir string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", ErrLocalHTMLRejected
	}
	if strings.Contains(strings.ReplaceAll(p, "\\", "/"), "..") {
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
	return realPath, nil
}

// SanitizeVirtualFiles 清洗 files 虚拟文件映射，拒绝绝对路径与目录穿越，且必须包含入口 index.html 或单个 HTML。
func SanitizeVirtualFiles(files map[string]string) (map[string]string, error) {
	if len(files) == 0 {
		return nil, ErrInvalidSource
	}
	out := make(map[string]string, len(files))
	hasEntry := false
	for rawName, body := range files {
		norm := strings.TrimPrefix(strings.ReplaceAll(strings.TrimSpace(rawName), "\\", "/"), "./")
		if norm == "" || strings.HasPrefix(norm, "/") || strings.Contains(norm, "..") {
			return nil, fmt.Errorf("preview: invalid virtual file path %q", rawName)
		}
		cleaned := filepath.ToSlash(filepath.Clean(norm))
		if cleaned == "." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
			return nil, fmt.Errorf("preview: invalid virtual file path %q", rawName)
		}
		out[cleaned] = body
		lower := strings.ToLower(cleaned)
		if lower == "index.html" || lower == "index.htm" {
			hasEntry = true
		}
	}
	if !hasEntry {
		for k := range out {
			lower := strings.ToLower(k)
			if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
				hasEntry = true
				break
			}
		}
	}
	if !hasEntry {
		return nil, fmt.Errorf("preview: virtual files must include index.html or an .html entry")
	}
	return out, nil
}

// BuildStrictCSP 生成交互网页预览的严格 Content-Security-Policy（零磁盘/零 Node/禁任意外域代码执行）。
func BuildStrictCSP(origin string) string {
	orig := strings.TrimSpace(origin)
	if orig == "" {
		orig = "'self'"
	}
	return strings.Join([]string{
		"default-src " + orig + " 'self'",
		"script-src " + orig + " 'self' 'unsafe-inline'",
		"style-src " + orig + " 'self' 'unsafe-inline'",
		"img-src " + orig + " 'self' data: blob:",
		"font-src " + orig + " 'self' data:",
		"connect-src " + orig + " 'self'",
		"media-src " + orig + " 'self' data: blob:",
		"object-src 'none'",
		"frame-src 'none'",
		"base-uri 'none'",
		"form-action " + orig + " 'self'",
	}, "; ")
}

var (
	reScriptBlock = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	reStyleBlock  = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	reHTMLTags    = regexp.MustCompile(`(?s)<[^>]+>`)
	reMultiSpace  = regexp.MustCompile(`\s+`)
)

// StripScriptsForDraft 在流式参数生成期移除脚本与样式块，生成安全的无脚本静态草稿预览文案。
func StripScriptsForDraft(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 400
	}
	s := reScriptBlock.ReplaceAllString(raw, " ")
	s = reStyleBlock.ReplaceAllString(s, " ")
	s = reHTMLTags.ReplaceAllString(s, " ")
	s = strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

func isForbiddenLocalPath(realPath, dataDir string) bool {
	slashed := strings.ToLower(filepath.ToSlash(filepath.Clean(realPath)))
	for _, pfx := range []string{"/etc/", "/private/etc/", "/var/db/", "/private/var/db/", "/system/", "/proc/", "/sys/"} {
		if strings.HasPrefix(slashed, pfx) {
			return true
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		h := strings.TrimRight(strings.ToLower(filepath.ToSlash(filepath.Clean(home))), "/")
		for _, sub := range []string{"/.ssh/", "/.aws/", "/.gnupg/", "/library/keychains/"} {
			if strings.HasPrefix(slashed, h+sub) {
				return true
			}
		}
	}
	if strings.TrimSpace(dataDir) != "" {
		base := filepath.Clean(dataDir)
		if rel, err := filepath.Rel(base, realPath); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

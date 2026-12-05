// validate.go 实现交互网页预览的全部安全与配额校验：
// plume.state ≤16KB JSON、plume.tweak 12×12×12、plume.send ≤2000 字 + 真手势 + 只读禁发、
// 本地单 .html 路径防穿越、虚拟文件清洗、严格 CSP 生成与流式草稿去脚本摘要。
package preview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ValidateSnapshotID 强校验快照 ID 仅由小写字母、数字和连字符构成（^[a-z0-9-]+$，长度 1..64），
// 彻底杜绝经由 snapID 向 Content-Security-Policy 头注入分号或任意指令。
func ValidateSnapshotID(id string) error {
	if len(id) == 0 || len(id) > MaxSnapshotIDLen {
		return ErrInvalidSnapshotID
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		isLower := ch >= 'a' && ch <= 'z'
		isDigit := ch >= '0' && ch <= '9'
		if !isLower && !isDigit && ch != '-' {
			return ErrInvalidSnapshotID
		}
	}
	return nil
}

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

// BuildStrictCSP 生成交互网页预览的严格 Content-Security-Policy（零磁盘/零 Node/禁任意外域代码执行），
// 并严格过滤 origin 防止通过分号/空白/控制字符注入任意 CSP 指令。
func BuildStrictCSP(origin string) string {
	orig := sanitizeCSPOrigin(origin)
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

func sanitizeCSPOrigin(origin string) string {
	orig := strings.TrimSpace(origin)
	prefix := PreviewScheme + "://"
	if !strings.HasPrefix(orig, prefix) {
		return "'self'"
	}
	id := orig[len(prefix):]
	if ValidateSnapshotID(id) != nil {
		return "'self'"
	}
	return orig
}

var (
	reScriptBlock    = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>`)
	reStyleBlock     = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
	reScriptUnclosed = regexp.MustCompile(`(?is)<script\b[\s\S]*$`)
	reStyleUnclosed  = regexp.MustCompile(`(?is)<style\b[\s\S]*$`)
	reHTMLTags       = regexp.MustCompile(`(?s)<[^>]+>`)
	reTagUnclosed    = regexp.MustCompile(`(?s)<[^>]*$`)
	reMultiSpace     = regexp.MustCompile(`\s+`)
)

// StripScriptsForDraft 在流式参数生成期移除已闭合与未闭合的脚本/样式块，生成安全的无脚本静态草稿预览文案。
func StripScriptsForDraft(raw string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 400
	}
	s := reScriptBlock.ReplaceAllString(raw, " ")
	s = reStyleBlock.ReplaceAllString(s, " ")
	s = reScriptUnclosed.ReplaceAllString(s, " ")
	s = reStyleUnclosed.ReplaceAllString(s, " ")
	s = reHTMLTags.ReplaceAllString(s, " ")
	s = reTagUnclosed.ReplaceAllString(s, " ")
	s = strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
	runes := []rune(s)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return s
}

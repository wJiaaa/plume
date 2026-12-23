// reply_transform.go 定义零 IPC 回复文本改写规则（ReplyTransformRule）及其作用域枚举与线性时间正则校验。
package uischema

import (
	"fmt"
	"regexp"
)

// MaxMatchPatternRunes 与 MaxReplaceRunes 限定零 IPC 回复改写规则的模式与替换模板长度。
const (
	MaxMatchPatternRunes = 256
	MaxReplaceRunes      = 512
)

// ReplyTransformScope 表示零 IPC 回复文本改写规则的作用域。
type ReplyTransformScope string

// ReplyScopeAll、ReplyScopeProse 与 ReplyScopeCode 定义回复渲染变换的作用范围。
const (
	ReplyScopeAll   ReplyTransformScope = "all"
	ReplyScopeProse ReplyTransformScope = "prose"
	ReplyScopeCode  ReplyTransformScope = "code"
)

// Valid 报告回复文本改写作用域是否合法。
func (s ReplyTransformScope) Valid() bool {
	switch s {
	case ReplyScopeAll, ReplyScopeProse, ReplyScopeCode:
		return true
	default:
		return false
	}
}

// ReplyTransformRule 描述插件清单中声明的零 IPC 本地安全回复文本改写规则。
type ReplyTransformRule struct {
	ID      string              `json:"id"`
	Match   string              `json:"match"`
	Replace string              `json:"replace"`
	Scope   ReplyTransformScope `json:"scope,omitempty"`
}

// EffectiveScope 返回规则的生效作用域（缺省为 prose，避免误改围栏代码块）。
func (r ReplyTransformRule) EffectiveScope() ReplyTransformScope {
	if r.Scope == "" {
		return ReplyScopeProse
	}
	return r.Scope
}

// Validate 校验回复改写规则的 ID、线性时间 RE2 模式、替换文案与作用域。
func (r ReplyTransformRule) Validate() error {
	if !isValidID(r.ID) {
		return fmt.Errorf("invalid reply transform id %q", r.ID)
	}
	if r.Match == "" || !isValidBoundedText(r.Match, MaxMatchPatternRunes, false) {
		return fmt.Errorf("reply transform %q: invalid match pattern", r.ID)
	}
	re, err := regexp.Compile(r.Match)
	if err != nil {
		return fmt.Errorf("reply transform %q: invalid regex: %w", r.ID, err)
	}
	if re.MatchString("") {
		return fmt.Errorf("reply transform %q: match pattern must not match empty string", r.ID)
	}
	if !isValidBoundedText(r.Replace, MaxReplaceRunes, true) {
		return fmt.Errorf("reply transform %q: invalid replace template", r.ID)
	}
	if r.Scope != "" && !r.Scope.Valid() {
		return fmt.Errorf("reply transform %q: unsupported scope %q", r.ID, r.Scope)
	}
	return nil
}

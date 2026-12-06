// Package skinstudio 提供 Plume 换肤工坊的领域模型、WCAG 对比度与 SkinToken 校验、
// CSS/OKLCH 颜色求值、12 套内置预设、持久化皮肤库以及 skin_studio_theme Agent 工具。
// 本包零 GUI/动效依赖，与主窗口渲染层严格解耦。
package skinstudio

import (
	"fmt"

	"plume/internal/core/skinstudio/background"
)

// ColorKeys 固定定义一套 Plume 数据皮肤所需的 12 个基础颜色角色顺序。
var ColorKeys = []string{
	"bgRoot",
	"bgMain",
	"bgSidebar",
	"bgElevated",
	"bgHover",
	"bgActive",
	"textPrimary",
	"textSecondary",
	"textTertiary",
	"accent",
	"accentDim",
	"border",
}

// SkinColors 存储一套皮肤的全部 12 个基础颜色（规范为大写 #RRGGBB）。
type SkinColors struct {
	BgRoot        string `json:"bgRoot"`
	BgMain        string `json:"bgMain"`
	BgSidebar     string `json:"bgSidebar"`
	BgElevated    string `json:"bgElevated"`
	BgHover       string `json:"bgHover"`
	BgActive      string `json:"bgActive"`
	TextPrimary   string `json:"textPrimary"`
	TextSecondary string `json:"textSecondary"`
	TextTertiary  string `json:"textTertiary"`
	Accent        string `json:"accent"`
	AccentDim     string `json:"accentDim"`
	Border        string `json:"border"`
}

// Backdrop 描述窗口外圈与停靠侧栏的 160° 斜向渐变底纹。
type Backdrop struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Skin 是可共享、可校验的声明式皮肤数据（不包含内部 ID 与 builtin 标记）。
type Skin struct {
	Name       string                     `json:"name"`
	Base       string                     `json:"base"`
	Colors     SkinColors                 `json:"colors"`
	Backdrop   *Backdrop                  `json:"backdrop,omitempty"`
	Tokens     map[string]string          `json:"tokens,omitempty"`
	Background *background.SkinBackground `json:"background,omitempty"`
}

// StudioSkin 是皮肤库内保存的完整作品条目（内置预设、外置插件只读皮肤或用户自定义作品）。
type StudioSkin struct {
	ID         string                     `json:"id"`
	Builtin    bool                       `json:"builtin"`
	PluginID   string                     `json:"pluginId,omitempty"`
	Name       string                     `json:"name"`
	Base       string                     `json:"base"`
	Colors     SkinColors                 `json:"colors"`
	Backdrop   *Backdrop                  `json:"backdrop,omitempty"`
	Tokens     map[string]string          `json:"tokens,omitempty"`
	Background *background.SkinBackground `json:"background,omitempty"`
}

// IsReadOnly 报告该皮肤是否为不可直接删除的内置预设或外部插件只读皮肤。
func (s StudioSkin) IsReadOnly() bool {
	return s.Builtin || s.PluginID != ""
}

func newCustomStudioSkin(id string, skin Skin) StudioSkin {
	return StudioSkin{
		ID:         id,
		Builtin:    false,
		Name:       skin.Name,
		Base:       skin.Base,
		Colors:     skin.Colors,
		Backdrop:   skin.Backdrop,
		Tokens:     skin.Tokens,
		Background: skin.Background.Clone(),
	}
}

// ToSkin 剥离内部 id/builtin 字段，导出用于分享或复验的纯数据 Skin 副本。
func (s StudioSkin) ToSkin() Skin {
	out := Skin{
		Name:       s.Name,
		Base:       s.Base,
		Colors:     s.Colors,
		Background: s.Background.Clone(),
	}
	if s.Backdrop != nil {
		cp := *s.Backdrop
		out.Backdrop = &cp
	}
	if len(s.Tokens) > 0 {
		out.Tokens = make(map[string]string, len(s.Tokens))
		for k, v := range s.Tokens {
			out.Tokens[k] = v
		}
	}
	return out
}

// Clone 返回 StudioSkin 的深拷贝，确保外部调用方无法意外改写库内状态。
func (s StudioSkin) Clone() StudioSkin {
	out := s
	out.Background = s.Background.Clone()
	if s.Backdrop != nil {
		cp := *s.Backdrop
		out.Backdrop = &cp
	}
	if len(s.Tokens) > 0 {
		out.Tokens = make(map[string]string, len(s.Tokens))
		for k, v := range s.Tokens {
			out.Tokens[k] = v
		}
	}
	return out
}

// View 是皮肤库对外暴露的不可变快照。
type View struct {
	Skins    []StudioSkin `json:"skins"`
	ActiveID *string      `json:"activeId"`
}

// ActiveSkin 返回当前激活的作品；未应用工坊皮肤时 ok 为 false。
func (v View) ActiveSkin() (StudioSkin, bool) {
	if v.ActiveID == nil || *v.ActiveID == "" {
		return StudioSkin{}, false
	}
	for _, s := range v.Skins {
		if s.ID == *v.ActiveID {
			return s, true
		}
	}
	return StudioSkin{}, false
}

// ErrorCode 是与旧版 skin-studio 对齐的稳定错误码，供 UI 与工具分别本地化解释。
type ErrorCode string

const (
	ErrInvalidSkin       ErrorCode = "invalidSkin"
	ErrInvalidName       ErrorCode = "invalidName"
	ErrInvalidBase       ErrorCode = "invalidBase"
	ErrInvalidColors     ErrorCode = "invalidColors"
	ErrInvalidTokens     ErrorCode = "invalidTokens"
	ErrInvalidBackdrop   ErrorCode = "invalidBackdrop"
	ErrInvalidBackground ErrorCode = "invalidBackground"
	ErrLowContrast       ErrorCode = "lowContrast"
	ErrMissingSkin       ErrorCode = "missingSkin"
	ErrNoCurrent         ErrorCode = "noCurrent"
	ErrBuiltinSkin       ErrorCode = "builtinSkin"
	ErrTooMany           ErrorCode = "tooMany"
	ErrInvalidLibrary    ErrorCode = "invalidLibrary"
)

// StudioError 包装稳定错误码，便于调用方精准映射到多语言文案。
type StudioError struct {
	Code  ErrorCode
	Cause error
}

func (e *StudioError) Error() string { return EnglishErrorText(e.Code) }
func (e *StudioError) Unwrap() error { return e.Cause }

func newCodeError(code ErrorCode, cause error) error {
	return &StudioError{Code: code, Cause: cause}
}

// ErrorCodeOf 从任意 error 中提取 StudioError 错误码；非工坊错误返回空串。
func ErrorCodeOf(err error) ErrorCode {
	for cur := err; cur != nil; {
		if se, ok := cur.(*StudioError); ok {
			return se.Code
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := cur.(unwrapper)
		if !ok {
			return ""
		}
		cur = u.Unwrap()
	}
	return ""
}

// EnglishErrorText 返回供 AI 工具消费的标准英文错误描述。
func EnglishErrorText(code ErrorCode) string {
	switch code {
	case ErrInvalidSkin:
		return "A skin needs a name, base mode and 12 colors."
	case ErrInvalidName:
		return "Use a non-empty skin name of at most 80 characters."
	case ErrInvalidBase:
		return "The base mode must be light or dark."
	case ErrInvalidColors:
		return "Provide all 12 colors in #RRGGBB format."
	case ErrInvalidTokens:
		return "Optional tokens must use supported Plume SkinToken names with safe color, numeric, radius, or font values."
	case ErrInvalidBackdrop:
		return "The backdrop needs from and to colors in #RRGGBB format."
	case ErrInvalidBackground:
		return "The background image slot must be a valid base64 image data URL up to 5 MiB with valid fit, strength and effect."
	case ErrLowContrast:
		return "Text contrast must be at least 4.5:1 for primary and secondary text, and 3:1 for tertiary text on every surface."
	case ErrMissingSkin:
		return "This skin is no longer available. Refresh and try again."
	case ErrNoCurrent:
		return "Apply a Studio skin before saving a copy."
	case ErrBuiltinSkin:
		return "Built-in skins cannot be deleted."
	case ErrTooMany:
		return "You can save up to 200 custom skins. Remove unused skins first."
	case ErrInvalidLibrary:
		return "The skin library is damaged. The original file has not been overwritten."
	default:
		return fmt.Sprintf("skin studio error: %s", code)
	}
}

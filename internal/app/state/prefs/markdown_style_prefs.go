// markdown_style_prefs.go 定义阅读排版偏好的持久化模型（MarkdownStylePref）、可比较快照（MarkdownStyleSnapshot）、
// 四来源优先级解析、外部皮肤插件排版建议映射与卸载自动回退对账逻辑。
package prefs

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/appearance"
	"plume/internal/ui/tokens/markdownstyle"
)

// MarkdownStyleSource 标识当前阅读排版配置的来源。
type MarkdownStyleSource string

const (
	// MarkdownBuiltin 表示用户显式选用内置四套预设之一（通透 / 清雅 / 纯净 / 紧凑）。
	MarkdownBuiltin MarkdownStyleSource = "builtin"
	// MarkdownCustom 表示用户拥有并维护的独立自定义参数配置。
	MarkdownCustom MarkdownStyleSource = "custom"
	// MarkdownPlugin 表示用户显式选用某外部主题皮肤插件声明的只读阅读排版建议。
	MarkdownPlugin MarkdownStyleSource = "plugin"
	// MarkdownSkin 表示用户主动开启「跟随当前激活皮肤」推荐排版（默认关闭）。
	MarkdownSkin MarkdownStyleSource = "skin"
)

// MarkdownPluginRef 稳定标识某外部插件的某份皮肤声明（明暗变体共享同一排版来源）。
type MarkdownPluginRef struct {
	PluginID string `json:"pluginId"`
	SkinID   string `json:"skinId"`
}

// MarkdownStylePref 持久化用户阅读排版来源、内置预设、自定义参数、插件引用与回退目标。
// 整个字段在 Preferences 中为 nil 时表示应用默认「通透」方案。
type MarkdownStylePref struct {
	Source      MarkdownStyleSource       `json:"source"`
	Preset      markdownstyle.PresetID    `json:"preset"`
	Custom      *markdownstyle.Parameters `json:"custom,omitempty"`
	Plugin      *MarkdownPluginRef        `json:"plugin,omitempty"`
	LocalSource MarkdownStyleSource       `json:"localSource"`
}

// MarkdownStyleSnapshot 是无指针的严格可比较阅读排版偏好快照，供 state.SettingsReactiveSignals 精确去重。
type MarkdownStyleSnapshot struct {
	Source      MarkdownStyleSource
	Preset      markdownstyle.PresetID
	HasCustom   bool
	Custom      markdownstyle.Parameters
	PluginID    string
	SkinID      string
	LocalSource MarkdownStyleSource
}

// MarkdownStyleDraftSnap 表示「设置 › 阅读排版」页面拖动参数滑块期间的当前窗口实时草稿（仅内存、零落盘）。
type MarkdownStyleDraftSnap struct {
	Active bool
	Params markdownstyle.Parameters
}

// MarkdownStyleEffectiveMeta 描述当前实际生效阅读排版的解析来源元数据，供设置页与外观跳转行展示。
type MarkdownStyleEffectiveMeta struct {
	EffectiveSource MarkdownStyleSource
	Preset          markdownstyle.PresetID
	PluginID        string
	SkinID          string
	SkinName        string
	Params          markdownstyle.Parameters
}

// DefaultMarkdownStyle 返回默认「通透」阅读排版偏好副本（跟随皮肤默认关闭）。
func DefaultMarkdownStyle() MarkdownStylePref {
	return MarkdownStylePref{
		Source:      MarkdownBuiltin,
		Preset:      markdownstyle.PresetAiry,
		LocalSource: MarkdownBuiltin,
	}
}

// Clone 返回 MarkdownStylePref 的深拷贝。
func (m *MarkdownStylePref) Clone() *MarkdownStylePref {
	if m == nil {
		return nil
	}
	cp := *m
	if m.Custom != nil {
		p := *m.Custom
		cp.Custom = &p
	}
	if m.Plugin != nil {
		ref := *m.Plugin
		cp.Plugin = &ref
	}
	return &cp
}

// Normalized 校验并归一化 MarkdownStylePref，确保来源、自定义参数、插件引用与回退目标合法一致。
func (m MarkdownStylePref) Normalized() MarkdownStylePref {
	if !m.Preset.Valid() {
		m.Preset = markdownstyle.PresetAiry
	}
	if m.Custom != nil {
		normCustom := m.Custom.Normalized()
		m.Custom = &normCustom
	}
	if m.LocalSource != MarkdownCustom {
		m.LocalSource = MarkdownBuiltin
	}
	if m.LocalSource == MarkdownCustom && m.Custom == nil {
		m.LocalSource = MarkdownBuiltin
	}
	if m.Plugin != nil {
		m.Plugin.PluginID = strings.TrimSpace(m.Plugin.PluginID)
		m.Plugin.SkinID = strings.TrimSpace(m.Plugin.SkinID)
		if m.Plugin.PluginID == "" || m.Plugin.SkinID == "" {
			m.Plugin = nil
		}
	}
	switch m.Source {
	case MarkdownBuiltin:
	case MarkdownCustom:
		if m.Custom == nil {
			m.Source = MarkdownBuiltin
		}
	case MarkdownPlugin:
		if m.Plugin == nil {
			m.Source = m.LocalSource
		}
	case MarkdownSkin:
	default:
		m.Source = MarkdownBuiltin
	}
	return m
}

// Snapshot 将偏好转换为无指针可比较快照。
func (m MarkdownStylePref) Snapshot() MarkdownStyleSnapshot {
	n := m.Normalized()
	snap := MarkdownStyleSnapshot{
		Source:      n.Source,
		Preset:      n.Preset,
		LocalSource: n.LocalSource,
	}
	if n.Custom != nil {
		snap.HasCustom = true
		snap.Custom = *n.Custom
	}
	if n.Plugin != nil {
		snap.PluginID = n.Plugin.PluginID
		snap.SkinID = n.Plugin.SkinID
	}
	return snap
}

// ToPref 将纯值快照还原为可持久化的 MarkdownStylePref。
func (s MarkdownStyleSnapshot) ToPref() MarkdownStylePref {
	out := MarkdownStylePref{
		Source:      s.Source,
		Preset:      s.Preset,
		LocalSource: s.LocalSource,
	}
	if s.HasCustom {
		cp := s.Custom
		out.Custom = &cp
	}
	if s.PluginID != "" && s.SkinID != "" {
		out.Plugin = &MarkdownPluginRef{PluginID: s.PluginID, SkinID: s.SkinID}
	}
	return out.Normalized()
}

// ParametersFromSkinMarkdown 将皮肤的轻量阅读排版建议转换为宿主合法 Parameters。
func ParametersFromSkinMarkdown(spec appearance.MarkdownSuggestion) (markdownstyle.Parameters, bool) {
	if !spec.Valid() {
		return markdownstyle.Parameters{}, false
	}
	pid := markdownstyle.PresetID(spec.Preset)
	if !pid.Valid() {
		return markdownstyle.Parameters{}, false
	}
	params := markdownstyle.Preset(pid)
	if spec.InlineStyle != "" {
		params.InlineStyle = markdownstyle.InlineCodeStyle(spec.InlineStyle)
	}
	if spec.InlineTintPct != nil {
		params.InlineTintPct = *spec.InlineTintPct
	}
	if spec.CodeStyle != "" {
		params.CodeStyle = markdownstyle.CodeBlockStyle(spec.CodeStyle)
	}
	if spec.LineHeightPct != nil {
		params.LineHeightPct = *spec.LineHeightPct
	}
	return params.Normalized(), true
}

// ResolveMarkdownStyleSnapshot 按「用户自定义 > 显式内置/插件方案 > 跟随当前皮肤 > 默认通透」
// 解析当前窗口的运行时 markdownstyle.Profile 与来源元数据；失效来源平滑回退至 LocalSource。
func ResolveMarkdownStyleSnapshot(snap MarkdownStyleSnapshot, skinView appearance.View) (markdownstyle.Profile, MarkdownStyleEffectiveMeta) {
	p := snap.ToPref()
	localParams := markdownstyle.Preset(p.Preset)
	localMeta := MarkdownStyleEffectiveMeta{
		EffectiveSource: MarkdownBuiltin,
		Preset:          p.Preset,
		Params:          localParams,
	}
	if p.LocalSource == MarkdownCustom && p.Custom != nil {
		localParams = p.Custom.Normalized()
		localMeta = MarkdownStyleEffectiveMeta{
			EffectiveSource: MarkdownCustom,
			Preset:          localParams.Base,
			Params:          localParams,
		}
	}

	switch p.Source {
	case MarkdownCustom:
		if p.Custom != nil {
			cp := p.Custom.Normalized()
			return markdownstyle.Resolve(cp), MarkdownStyleEffectiveMeta{
				EffectiveSource: MarkdownCustom,
				Preset:          cp.Base,
				Params:          cp,
			}
		}
	case MarkdownPlugin:
		if p.Plugin != nil {
			if ext, ok := skinView.FindExternalMarkdownPreset(p.Plugin.PluginID, p.Plugin.SkinID); ok {
				if params, valid := ParametersFromSkinMarkdown(ext.Markdown); valid {
					return markdownstyle.Resolve(params), MarkdownStyleEffectiveMeta{
						EffectiveSource: MarkdownPlugin,
						Preset:          params.Base,
						PluginID:        ext.PluginID,
						SkinID:          ext.SkinID,
						SkinName:        ext.SkinName,
						Params:          params,
					}
				}
			}
		}
		return markdownstyle.Resolve(localParams), localMeta
	case MarkdownSkin:
		if active, ok := skinView.ActiveSkin(); ok && active.Markdown != nil {
			if params, valid := ParametersFromSkinMarkdown(*active.Markdown); valid {
				return markdownstyle.Resolve(params), MarkdownStyleEffectiveMeta{
					EffectiveSource: MarkdownSkin,
					Preset:          params.Base,
					PluginID:        active.PluginID,
					SkinID:          active.ManifestSkinID,
					SkinName:        active.Name,
					Params:          params,
				}
			}
		}
		return markdownstyle.Resolve(localParams), localMeta
	}

	params := markdownstyle.Preset(p.Preset)
	return markdownstyle.Resolve(params), MarkdownStyleEffectiveMeta{
		EffectiveSource: MarkdownBuiltin,
		Preset:          p.Preset,
		Params:          params,
	}
}

// ResolvedMarkdownStyle 返回归一化后的阅读排版偏好，未配置时回落默认「通透」方案。
func (p Preferences) ResolvedMarkdownStyle() MarkdownStylePref {
	if p.MarkdownStyle == nil {
		return DefaultMarkdownStyle()
	}
	return p.MarkdownStyle.Normalized()
}

// MarkdownStyleSnapshot 返回可比较的阅读排版偏好快照。
func (p Preferences) MarkdownStyleSnapshot() MarkdownStyleSnapshot {
	return p.ResolvedMarkdownStyle().Snapshot()
}

// SetMarkdownStyle 写入归一化后的阅读排版偏好（默认通透且无自定义/插件覆盖时落为 nil）。
func (p *Preferences) SetMarkdownStyle(next MarkdownStylePref) {
	if p == nil {
		return
	}
	n := next.Normalized()
	if n.Source == MarkdownBuiltin && n.Preset == markdownstyle.PresetAiry && n.Custom == nil && n.Plugin == nil {
		p.MarkdownStyle = nil
		return
	}
	p.MarkdownStyle = &n
}

// ResetMarkdownStyle 恢复阅读排版至默认「通透」，清除自定义覆盖、插件关联与自定义行内代码色值覆写。
func (p *Preferences) ResetMarkdownStyle() {
	if p == nil {
		return
	}
	p.MarkdownStyle = nil
	p.InlineCodeLightBg = ""
	p.InlineCodeLightFg = ""
	p.InlineCodeDarkBg = ""
	p.InlineCodeDarkFg = ""
}

// ReconcileMarkdownPluginOwner 在外部插件皮肤热同步/停用/卸载后对账：
// 若用户正显式选用该插件的阅读排版预设且已移除，则自动回退至 LocalSource 并清除失效引用。
func (p *Preferences) ReconcileMarkdownPluginOwner(owner string, skinView appearance.View) bool {
	if p == nil || p.MarkdownStyle == nil {
		return false
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return false
	}
	cur := p.MarkdownStyle.Normalized()
	if cur.Source != MarkdownPlugin || cur.Plugin == nil || cur.Plugin.PluginID != owner {
		return false
	}
	if _, ok := skinView.FindExternalMarkdownPreset(cur.Plugin.PluginID, cur.Plugin.SkinID); ok {
		return false
	}
	cur.Source = cur.LocalSource
	cur.Plugin = nil
	p.SetMarkdownStyle(cur)
	return true
}

// normalizeRawMarkdownStyle 在读取偏好文件边界解析自定义参数时，以所选 Base 预设为底填充缺省字段再覆盖 JSON 明确值，
// 既保证老文件新增字段向后兼容，又完整保留 0 浓度、0 圆角、0 内边距与 0 字距等有效边界值。
func normalizeRawMarkdownStyle(raw []byte, p *Preferences) {
	if p == nil || p.MarkdownStyle == nil {
		return
	}
	var env struct {
		MarkdownStyle *struct {
			Custom json.RawMessage `json:"custom"`
		} `json:"markdownStyle"`
	}
	if err := json.Unmarshal(raw, &env); err == nil && env.MarkdownStyle != nil && len(env.MarkdownStyle.Custom) > 0 {
		var baseProbe struct {
			Base markdownstyle.PresetID `json:"base"`
		}
		_ = json.Unmarshal(env.MarkdownStyle.Custom, &baseProbe)
		baseID := baseProbe.Base
		if !baseID.Valid() {
			baseID = markdownstyle.PresetAiry
		}
		seeded := markdownstyle.Preset(baseID)
		if err := json.Unmarshal(env.MarkdownStyle.Custom, &seeded); err == nil {
			norm := seeded.Normalized()
			p.MarkdownStyle.Custom = &norm
		}
	}
	norm := p.MarkdownStyle.Normalized()
	p.MarkdownStyle = &norm
}

// MarkdownStyleThemeDecorator 构造零重建阅读排版 Profile 的 *ui.Theme 装饰器，供窗口挂载期单次 theme.Bind 附着。
func MarkdownStyleThemeDecorator(
	readSnap func() MarkdownStyleSnapshot,
	readDraft func() MarkdownStyleDraftSnap,
	readSkinView func() appearance.View,
) func(*ui.Theme) *ui.Theme {
	profMemo := ui.NewMemo(func() markdownstyle.Profile {
		if readDraft != nil {
			if draft := readDraft(); draft.Active {
				return markdownstyle.Resolve(draft.Params)
			}
		}
		var snap MarkdownStyleSnapshot
		if readSnap != nil {
			snap = readSnap()
		}
		var skinView appearance.View
		if readSkinView != nil {
			skinView = readSkinView()
		}
		prof, _ := ResolveMarkdownStyleSnapshot(snap, skinView)
		return prof
	})
	return markdownstyle.Attach(profMemo)
}

// widgets.go 收口应用层常用的 UI 按钮、输入框、开关、拖拽分隔条、空态与统计微控件入口。
package kit

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

const CopyFeedbackDuration = action.CopyFeedbackDuration

type (
	IconButtonTone   = action.IconTone
	IconButtonSpec   = action.IconSpec
	TooltipPlacement = theme.TooltipPlacement
	ActionButtonTone = action.ButtonTone
	ActionButtonSize = action.ButtonSize
	ActionButtonSpec = action.ButtonSpec
	CopyButtonSpec   = action.CopySpec
	EdgeResizerState = layout.EdgeResizerState
	EdgeResizerSpec  = layout.EdgeResizerSpec
	SearchInputSpec  = form.SearchBoxSpec
	PlaceholderSpec  = feedback.EmptySpec
)

const (
	IconToneGhost        = action.IconToneGhost
	IconToneMuted        = action.IconToneMuted
	IconToneActiveAccent = action.IconToneActiveAccent
	IconToneDangerHover  = action.IconToneDangerHover
	IconToneAccent       = action.IconToneAccent
	IconToneSubtle       = action.IconToneSubtle

	ActionToneOutline       = action.ToneOutline
	ActionToneCard          = action.ToneCard
	ActionToneSoft          = action.ToneSoft
	ActionToneSecondary     = action.ToneSecondary
	ActionTonePrimary       = action.TonePrimary
	ActionToneDanger        = action.ToneDanger
	ActionToneDangerOutline = action.ToneDangerOutline
	ActionToneGhost         = action.ToneGhost

	ActionSizeMD = action.SizeMD
	ActionSizeXS = action.SizeXS
	ActionSizeSM = action.SizeSM
	ActionSizeLG = action.SizeLG
	ActionSizeXL = action.SizeXL

	TooltipTop    = theme.TooltipTop
	TooltipBottom = theme.TooltipBottom
	TooltipRight  = theme.TooltipRight
	TooltipLeft   = theme.TooltipLeft
)

// IconButton 渲染标准图标按钮。
func IconButton(c *ui.Context, p theme.Palette, spec IconButtonSpec) ui.Element {
	return action.IconButton(c, p, spec)
}

// AnimatedIcon 渲染支持 Lucide Animated 风格悬停微动效的矢量图标。
func AnimatedIcon(c *ui.Context, key string, icon *ui.SVG, size float32, fg ui.Color, hovered, reduced bool) {
	action.AnimatedIcon(c, key, icon, size, fg, hovered, reduced)
}

// ActionButton 渲染标准文字/图标操作按钮。
func ActionButton(c *ui.Context, p theme.Palette, spec ActionButtonSpec) ui.Element {
	return action.Button(c, p, spec)
}

// CopyIconButton 渲染带复制成功短暂打勾反馈的图标按钮（自动填充默认本地化标签）。
func CopyIconButton(c *ui.Context, p theme.Palette, spec CopyButtonSpec) (ui.Element, bool) {
	if spec.Label == "" {
		spec.Label = locales.In(c.Locale()).CommonCopy()
	}
	return action.CopyButton(c, p, spec)
}

// CopyPillSpec 透传带文字标签的固定宽度复制按钮参数。
type CopyPillSpec = action.CopyPillSpec

// CopyPillButton 渲染固定宽度、零抖动的图标+文字复制按钮（自动填充默认本地化文案）。
func CopyPillButton(c *ui.Context, p theme.Palette, spec CopyPillSpec) (ui.Element, bool) {
	m := locales.In(c.Locale())
	if spec.CopyText == "" {
		spec.CopyText = m.CommonCopy()
	}
	if spec.CopiedText == "" {
		spec.CopiedText = m.CommonCopied()
	}
	if spec.Label == "" {
		spec.Label = spec.CopyText
	}
	return action.CopyPillButton(c, p, spec)
}

// BuildEdgeResizer 渲染带统一 CardInset 底边距的面板边缘拖拽调节器。
func BuildEdgeResizer(c *ui.Context, st *EdgeResizerState, spec EdgeResizerSpec) (width float32, active bool) {
	if spec.BottomInset == 0 {
		spec.BottomInset = CardInset
	}
	return layout.EdgeResizer(c, st, spec)
}

// SplitPaneToggleButton 渲染侧栏/右侧面板折叠切换按钮。
func SplitPaneToggleButton(c *ui.Context, key, label, tip string, open, rightSide, reduced bool, p theme.Palette, onClick func()) ui.Element {
	return layout.SplitPaneToggle(c, p, key, label, tip, open, rightSide, reduced, onClick)
}

// PlumeSwitch 渲染带平滑滑动旋钮的布尔开关。
func PlumeSwitch(c *ui.Context, key, label string, checked, reduced bool, p theme.Palette, onChange func(bool)) {
	form.Switch(c, p, key, label, checked, reduced, onChange)
}

// DrawWhiteKnob 绘制开关或滑块上的白色高光圆钮。
func DrawWhiteKnob(painter *ui.Painter, rect ui.Rect, radius float32, darkMix float32) {
	form.DrawWhiteKnob(painter, rect, radius, darkMix)
}

// SearchInputBox 渲染带清除按钮的搜索输入框（自动填充默认本地化清除标签）。
func SearchInputBox(c *ui.Context, p theme.Palette, spec SearchInputSpec) ui.Element {
	if spec.ClearLabel == "" {
		spec.ClearLabel = locales.In(c.Locale()).CommonClearSearch()
	}
	return form.SearchBox(c, p, spec)
}

// PanelPlaceholder 渲染空状态提示块。
func PanelPlaceholder(c *ui.Context, p theme.Palette, spec PlaceholderSpec) {
	feedback.EmptyState(c, p, spec)
}

// DiffStat 渲染绿 +N / 红 −M 改动行数统计。
func DiffStat(c *ui.Context, p theme.Palette, added, removed int, fontSize, gap float32, grouped, showZero bool) {
	display.DiffStat(c, p, added, removed, fontSize, gap, grouped, showZero)
}

// StatusDot 渲染实心或空心状态指示圆点。
func StatusDot(c *ui.Context, size float32, col ui.Color, hollow bool) ui.Element {
	return feedback.StatusDot(c, size, col, hollow)
}

// MarkNumber 渲染实心强调色圆形白字序号标（供计划审批卡与计划面板评论序号复用）。
func MarkNumber(c *ui.Context, p theme.Palette, n int) ui.Element {
	return display.MarkNumber(c, p, n)
}

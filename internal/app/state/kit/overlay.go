// overlay.go 收口锚点弹层、弹层搜索栏、菜单项、模态窗与确认弹窗的应用层统一入口。
package kit

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	PopoverGap          = overlay.PopoverGap
	PopoverEdgeMargin   = overlay.PopoverEdgeMargin
	PopoverMenuInset    = overlay.PopoverMenuInset
	PopoverMenuRowH     = overlay.PopoverMenuRowH
	PopoverMaxHeight    = overlay.PopoverMaxHeight
	PopoverWidthCompact = overlay.PopoverWidthCompact
	PopoverWidthDefault = overlay.PopoverWidthDefault
	PopoverWidthWide    = overlay.PopoverWidthWide
	PopoverWidthPanel   = overlay.PopoverWidthPanel

	CommandMenuMaxWidth          = overlay.CommandMenuMaxWidth
	CommandMenuDefaultWidth      = overlay.CommandMenuDefaultWidth
	CommandMenuMaxHeight         = overlay.CommandMenuMaxHeight
	CommandMenuCompactBreakpoint = overlay.CommandMenuCompactBreakpoint

	DialogOverlayEpsilon float32 = 0.001
)

type (
	PopoverPlacement     = overlay.PopoverPlacement
	PopoverAlign         = overlay.PopoverAlign
	PopoverSurface       = overlay.PopoverSurface
	PopoverSpec          = overlay.PopoverSpec
	PopoverSearchBarSpec = form.PopoverSearchSpec
	PopoverMenuItemSpec  = overlay.MenuItemSpec
	CommandMenuItem      = overlay.CommandMenuItem
	CommandMenuSpec      = overlay.CommandMenuSpec
	DialogActionTone     = overlay.DialogActionTone
	ModalDialogSpec      = overlay.ModalDialogSpec
	ConfirmDialogSpec    = overlay.ConfirmDialogSpec
)

const (
	PopoverTop          = overlay.PlacementTop
	PopoverBottom       = overlay.PlacementBottom
	PopoverRight        = overlay.PlacementRight
	PopoverAlignStart   = overlay.AlignStart
	PopoverAlignCenter  = overlay.AlignCenter
	PopoverAlignEnd     = overlay.AlignEnd
	PopoverSurfaceMenu  = overlay.SurfaceMenu
	PopoverSurfacePanel = overlay.SurfacePanel

	DialogToneSecondary = overlay.DialogToneSecondary
	DialogTonePrimary   = overlay.DialogTonePrimary
	DialogToneDanger    = overlay.DialogToneDanger
)

func PopoverRowRadius(p theme.Palette) float32          { return overlay.PopoverRowRadius(p) }
func ApplyPopoverShadow(el ui.Element, p theme.Palette) { p.ApplyPopoverShadow(el) }
func ApplyDialogShadow(el ui.Element, p theme.Palette)  { p.ApplyDialogShadow(el) }
func PopoverMotion(placement PopoverPlacement) ui.ElementTransition {
	return overlay.PopoverMotion(placement)
}

// Popover 渲染锚点或坐标定位的浮层卡片。
func Popover(c *ui.Context, p theme.Palette, spec PopoverSpec) {
	overlay.Popover(c, p, spec)
}

// BuildPopoverSearchBar 渲染带自动聚焦与 Escape 关闭的弹层内置搜索栏。
func BuildPopoverSearchBar(c *ui.Context, key string, query *string, handle *ui.Handle, placeholder string, p theme.Palette, onEscape func()) {
	BuildPopoverSearchBarEx(c, p, PopoverSearchBarSpec{
		BarKey:      key + "-bar",
		InputKey:    key + "-input",
		ClearKey:    key + "-clear",
		Query:       query,
		Handle:      handle,
		Placeholder: placeholder,
		ClearLabel:  locales.In(c.Locale()).CommonClearSearch(),
		FontSize:    13.5,
		AutoFocus:   true,
		OnEscape:    onEscape,
	})
}

// BuildPopoverSearchBarEx 渲染可完全定制的弹层搜索栏（自动补默认清除文案）。
func BuildPopoverSearchBarEx(c *ui.Context, p theme.Palette, spec PopoverSearchBarSpec) {
	if spec.ClearLabel == "" {
		spec.ClearLabel = locales.In(c.Locale()).CommonClearSearch()
	}
	form.PopoverSearchBar(c, p, spec)
}

// PopoverMenuItem 渲染弹出菜单中的单行条目。
func PopoverMenuItem(c *ui.Context, p theme.Palette, spec PopoverMenuItemSpec) ui.Element {
	return overlay.MenuItem(c, p, spec)
}

func PopoverMenuSeparator(c *ui.Context, p theme.Palette) { overlay.MenuSeparator(c, p) }
func PopoverMenuSectionLabel(c *ui.Context, key, title string, topPad float32, p theme.Palette) {
	overlay.MenuSection(c, p, key, title, topPad)
}
func PopoverMenuEmpty(c *ui.Context, text string, p theme.Palette) { overlay.MenuEmpty(c, p, text) }

// CommandMenu 渲染面向斜杠等前缀命令补全的专用浮层菜单。
func CommandMenu(c *ui.Context, p theme.Palette, spec CommandMenuSpec) {
	overlay.CommandMenu(c, p, spec)
}

// CommandMenuActiveScrollY 计算命令菜单当前选中项滚入视口所需的纵向滚动偏移。
func CommandMenuActiveScrollY(items []CommandMenuItem, active int, showGroups, compactTwoLine bool, headerTitle string, viewH, curY float32) float32 {
	return overlay.CommandMenuActiveScrollY(items, active, showGroups, compactTwoLine, headerTitle, viewH, curY)
}

// DialogOverlayMotion 在窗口根节点追踪常驻浮层（设置、Cmd+K）的统一开关轨迹。
func DialogOverlayMotion(c *ui.Context, key string, open, reduced bool) (track *theme.DialogMotionTrack, progress float32, moving bool) {
	track = ui.Local(c.Root(), key, func() theme.DialogMotionTrack { return theme.DialogMotionTrack{} })
	progress, moving, remaining := track.Sync(c.Now(), open, reduced)
	if moving && remaining > 0 {
		c.After(remaining)
	}
	return track, progress, moving
}

// DialogOverlayEffect 根据当前动效轨迹返回原地微缩放淡变效果；落定稳态时返回 nil。
func DialogOverlayEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.Effect {
	if !moving && progress >= 1-DialogOverlayEpsilon {
		return nil
	}
	return theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin)
}

// ModalDialog 渲染标准全屏暗幕模态弹窗。
func ModalDialog(c *ui.Context, p theme.Palette, spec ModalDialogSpec) {
	overlay.ModalDialog(c, p, spec)
}

// ConfirmDialog 渲染带默认本地化取消文案的二次确认弹窗。
func ConfirmDialog(c *ui.Context, p theme.Palette, spec ConfirmDialogSpec) {
	if spec.CancelLabel == "" {
		spec.CancelLabel = locales.In(c.Locale()).CommonCancel()
	}
	overlay.ConfirmDialog(c, p, spec)
}

// DialogActionButton 渲染弹窗底栏标准操作按钮。
func DialogActionButton(c *ui.Context, key, label string, tone DialogActionTone, disabled bool, p theme.Palette, onClick func()) {
	overlay.DialogActionButton(c, p, key, label, tone, disabled, onClick)
}

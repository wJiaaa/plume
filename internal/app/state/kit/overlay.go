// overlay.go 收口锚点弹层、弹层搜索栏、菜单项、模态窗与确认弹窗的应用层统一入口。
package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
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
	MenuCheckSlotWidth  = overlay.MenuCheckSlotWidth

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
	PopoverMotionPreset  = overlay.MotionPreset
	DropdownMotionConfig = overlay.DropdownMotionConfig
	PopoverClosePolicy   = overlay.ClosePolicy
	PopoverWidthMode     = overlay.WidthMode
	PopoverHostOptions   = overlay.PopoverHostOptions
	PopoverSpec          = overlay.PopoverSpec
	PopoverSearchBarSpec = form.PopoverSearchSpec
	PopoverMenuItemSpec  = overlay.MenuItemSpec
	MenuItemShellSpec    = overlay.MenuItemShellSpec
	DropdownItem         = overlay.DropdownItem
	DropdownRowState     = overlay.DropdownRowState
	DropdownSpec         = overlay.DropdownSpec
	PointerHoverGate     = overlay.PointerHoverGate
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

	PopoverMotionStandard = overlay.MotionStandard
	PopoverMotionCrisp    = overlay.MotionCrisp
	PopoverMotionInstant  = overlay.MotionInstant

	PopoverCloseOnSelect = overlay.CloseOnSelect
	PopoverKeepOpen      = overlay.KeepOpen
	PopoverOutsideOnly   = overlay.OutsideOnly

	PopoverWidthAuto        = overlay.WidthAuto
	PopoverWidthMatchAnchor = overlay.WidthMatchAnchor
	PopoverWidthFixed       = overlay.WidthFixed
	PopoverWidthClamp       = overlay.WidthClamp

	DialogToneSecondary = overlay.DialogToneSecondary
	DialogTonePrimary   = overlay.DialogTonePrimary
	DialogToneDanger    = overlay.DialogToneDanger
)

func PopoverRowRadius(p theme.Palette) float32          { return overlay.PopoverRowRadius(p) }
func ApplyPopoverShadow(el ui.Element, p theme.Palette) { p.ApplyPopoverShadow(el) }
func ApplyDialogShadow(el ui.Element, p theme.Palette)  { p.ApplyDialogShadow(el) }
func PopoverMotion(placement PopoverPlacement) motion.Spec {
	return overlay.PopoverMotion(placement)
}

// Popover 渲染锚点或坐标定位的浮层卡片。
func Popover(p theme.Palette, spec PopoverSpec) {
	overlay.Popover(p, spec)
}

// PopoverHost 托管布尔受控浮层的完整内容入退场生命周期，消除关闭惨白空壳。
func PopoverHost(p theme.Palette, open func() bool, opts PopoverHostOptions, build func()) {
	overlay.PopoverHost(p, open, opts, build)
}

// PopoverHostKeyed 托管按键区分身份的受控浮层完整内容入退场生命周期。
func PopoverHostKeyed(p theme.Palette, keyFn func() string, opts PopoverHostOptions, build func(activeKey string)) {
	overlay.PopoverHostKeyed(p, keyFn, opts, build)
}

// PopoverExiting 报告当前 PopoverHost 是否处于退场期。
func PopoverExiting() bool { return overlay.PopoverExiting() }

// Dropdown 渲染遵循全站统一视觉与动效基线的受控下拉菜单。
func Dropdown(p theme.Palette, spec DropdownSpec) {
	overlay.Dropdown(p, spec)
}

// MenuItemShell 渲染带统一五态底板、防抢焦与可选固定右勾占位槽的自定义菜单行。
func MenuItemShell(p theme.Palette, spec MenuItemShellSpec, body func()) ui.Element {
	return overlay.MenuItemShell(p, spec, body)
}

// DropdownChevron 渲染全站统一的 0°↔180° 对称平滑旋转下拉箭头（透传 action.DropdownChevron）。
func DropdownChevron[V ui.BoolValue](key string, open V, size float32, fg s.Color, reduced bool) ui.Element {
	return action.DropdownChevron(key, open, size, fg, reduced)
}

// DropdownChevronDynamic 渲染支持动态读取减弱动效偏好的 0°↔180° 对称平滑旋转下拉箭头。
func DropdownChevronDynamic[V ui.BoolValue](key string, open V, size float32, fg s.Color, reduced func() bool) ui.Element {
	return action.DropdownChevronDynamic(key, open, size, fg, reduced)
}

// BuildPopoverSearchBar 渲染带自动聚焦与 Escape 关闭的弹层内置搜索栏。
func BuildPopoverSearchBar(key string, query *ui.Signal[string], ref *ui.Element, placeholder string, p theme.Palette, onEscape func()) {
	BuildPopoverSearchBarEx(p, PopoverSearchBarSpec{
		BarKey:      key + "-bar",
		InputKey:    key + "-input",
		ClearKey:    key + "-clear",
		Query:       query,
		Ref:         ref,
		Placeholder: placeholder,
		ClearLabel:  locales.In(ui.Current().Locale()).CommonClearSearch(),
		FontSize:    13.5,
		AutoFocus:   true,
		OnEscape:    onEscape,
	})
}

// BuildPopoverSearchBarEx 渲染可完全定制的弹层搜索栏（自动补默认清除文案）。
func BuildPopoverSearchBarEx(p theme.Palette, spec PopoverSearchBarSpec) {
	if spec.ClearLabel == "" {
		spec.ClearLabel = locales.In(ui.Current().Locale()).CommonClearSearch()
	}
	form.PopoverSearchBar(p, spec)
}

// NewPointerHoverGate 创建绑定当前窗口上下文的菜单键鼠悬停防抢焦门控。
func NewPointerHoverGate() *PointerHoverGate {
	return overlay.NewPointerHoverGate()
}

// PopoverMenuItem 渲染弹出菜单中的单行条目。
func PopoverMenuItem(p theme.Palette, spec PopoverMenuItemSpec) ui.Element {
	return overlay.MenuItem(p, spec)
}

func PopoverMenuSeparator(p theme.Palette) { overlay.MenuSeparator(p) }
func PopoverMenuSectionLabel(key, title string, topPad float32, p theme.Palette) {
	overlay.MenuSection(p, key, title, topPad)
}
func PopoverMenuEmpty(text string, p theme.Palette) { overlay.MenuEmpty(p, text) }

// CommandMenu 渲染面向斜杠等前缀命令补全的专用浮层菜单。
func CommandMenu(p theme.Palette, spec CommandMenuSpec) {
	overlay.CommandMenu(p, spec)
}

// CommandMenuActiveScrollY 计算命令菜单当前选中项滚入视口所需的纵向滚动偏移。
func CommandMenuActiveScrollY(items []CommandMenuItem, active int, showGroups, compactTwoLine bool, headerTitle string, viewH, curY float32) float32 {
	return overlay.CommandMenuActiveScrollY(items, active, showGroups, compactTwoLine, headerTitle, viewH, curY)
}

// DialogOverlayMotion 在当前组件作用域追踪常驻浮层（设置、Cmd+K）的统一开关轨迹，
// 返回轨迹指针、是否应保持挂载的响应式 Reader 与是否正处于缩放淡变期的响应式 Reader。
func DialogOverlayMotion[V ui.BoolValue](open V, reduced bool) (track *theme.DialogMotionTrack, mounted ui.Reader[bool], animating ui.Reader[bool]) {
	readOpen := readBoolVal(open)
	c := ui.Current()
	track = &theme.DialogMotionTrack{}
	initOpen := ui.Untrack(readOpen)
	prog, moving, rem := track.Sync(c.Now(), initOpen, reduced)
	initMounted := initOpen || moving || prog > DialogOverlayEpsilon
	initAnimating := initMounted && (moving || prog < 1-DialogOverlayEpsilon)

	mountedSig := ui.NewSignal(initMounted)
	animatingSig := ui.NewSignal(initAnimating)
	curOpen := initOpen
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)

	var scheduleTimer func(d time.Duration)
	scheduleTimer = func(d time.Duration) {
		stopTimer()
		if d <= 0 {
			d = 16 * time.Millisecond
		}
		cancel = c.After(d, func() {
			cancel = nil
			pNow, stillMoving, nextRem := track.Sample(c.Now())
			if stillMoving {
				scheduleTimer(nextRem)
				return
			}
			animatingSig.Set(curOpen && pNow < 1-DialogOverlayEpsilon)
			if !curOpen && pNow <= DialogOverlayEpsilon {
				mountedSig.Set(false)
			}
		})
	}
	if moving {
		scheduleTimer(rem)
	}

	ui.Watch(readOpen, func(nextOpen, _ bool) {
		curOpen = nextOpen
		stopTimer()
		pNow, isMoving, nextRem := track.Sync(c.Now(), nextOpen, reduced)
		if !nextOpen && !isMoving && pNow <= DialogOverlayEpsilon {
			mountedSig.Set(false)
			animatingSig.Set(false)
			return
		}
		mountedSig.Set(true)
		animatingSig.Set(isMoving || pNow < 1-DialogOverlayEpsilon)
		if isMoving {
			scheduleTimer(nextRem)
		}
	})
	return track, mountedSig, animatingSig
}

// DialogOverlayEffect 根据当前动效轨迹返回原地微缩放淡变效果；落定稳态时返回 nil。
func DialogOverlayEffect(track *theme.DialogMotionTrack, progress float32, moving bool) ui.ElementEffect {
	if !moving && progress >= 1-DialogOverlayEpsilon {
		return nil
	}
	return theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin)
}

// ModalDialog 渲染标准全屏暗幕模态弹窗。
func ModalDialog(p theme.Palette, spec ModalDialogSpec) {
	overlay.ModalDialog(p, spec)
}

// ConfirmDialog 渲染带默认本地化取消文案的二次确认弹窗。
func ConfirmDialog(p theme.Palette, spec ConfirmDialogSpec) {
	if spec.CancelLabel == "" {
		spec.CancelLabel = locales.In(ui.Current().Locale()).CommonCancel()
	}
	overlay.ConfirmDialog(p, spec)
}

// DialogActionButton 渲染弹窗底栏标准操作按钮。
func DialogActionButton(key, label string, tone DialogActionTone, disabled bool, p theme.Palette, onClick func()) {
	overlay.DialogActionButton(p, key, label, tone, disabled, onClick)
}

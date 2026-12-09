// overlay.go 收口锚点弹层、弹层搜索栏、菜单项、模态窗与确认弹窗的应用层统一入口。
package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/kittors/satin-mygo/motion"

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

	DialogToneSecondary = overlay.DialogToneSecondary
	DialogTonePrimary   = overlay.DialogTonePrimary
	DialogToneDanger    = overlay.DialogToneDanger
)

func PopoverRowRadius(p theme.Palette) float32 { return overlay.PopoverRowRadius(p) }
func ApplyPopoverShadow(el ui.Element)         { el.Style(theme.LivePopoverShadow()) }
func ApplyDialogShadow(el ui.Element)          { el.Style(theme.LiveDialogShadow()) }
func PopoverMotion(placement PopoverPlacement) motion.Spec {
	return overlay.PopoverMotion(placement)
}

// Popover 渲染锚点或坐标定位的浮层卡片。
func Popover(spec PopoverSpec) {
	overlay.Popover(spec)
}

// BuildPopoverSearchBar 渲染带自动聚焦与 Escape 关闭的弹层内置搜索栏。
func BuildPopoverSearchBar(key string, query *ui.Signal[string], ref *ui.Element, placeholder string, onEscape func()) {
	BuildPopoverSearchBarEx(PopoverSearchBarSpec{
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
func BuildPopoverSearchBarEx(spec PopoverSearchBarSpec) {
	if spec.ClearLabel == "" {
		spec.ClearLabel = locales.In(ui.Current().Locale()).CommonClearSearch()
	}
	form.PopoverSearchBar(spec)
}

// NewPointerHoverGate 创建绑定当前窗口上下文的菜单键鼠悬停防抢焦门控。
func NewPointerHoverGate() *PointerHoverGate {
	return overlay.NewPointerHoverGate()
}

// PopoverMenuItem 渲染弹出菜单中的单行条目。
func PopoverMenuItem(spec PopoverMenuItemSpec) ui.Element {
	return overlay.MenuItem(spec)
}

func PopoverMenuSeparator() { overlay.MenuSeparator() }
func PopoverMenuSectionLabel(key, title string, topPad float32) {
	overlay.MenuSection(key, title, topPad)
}
func PopoverMenuEmpty(text string) { overlay.MenuEmpty(text) }

// CommandMenu 渲染面向斜杠等前缀命令补全的专用浮层菜单。
func CommandMenu(spec CommandMenuSpec) {
	overlay.CommandMenu(spec)
}

// CommandMenuActiveScrollY 计算命令菜单当前选中项滚入视口所需的纵向滚动偏移。
func CommandMenuActiveScrollY(items []CommandMenuItem, active int, showGroups, compactTwoLine bool, headerTitle string, viewH, curY float32) float32 {
	return overlay.CommandMenuActiveScrollY(items, active, showGroups, compactTwoLine, headerTitle, viewH, curY)
}

// DialogOverlayMotion 在当前组件作用域追踪常驻浮层（设置、Cmd+K）的统一开关轨迹，
// 返回轨迹指针、是否应保持挂载的响应式 Reader 与是否正处于缩放淡变期的响应式 Reader。
func DialogOverlayMotion[V ui.BoolValue](open V, reduced bool) (track *theme.DialogMotionTrack, mounted ui.Reader[bool], animating ui.Reader[bool]) {
	readOpen, _ := readBoolVal(open)
	peekReduced := func() bool { return reduced || theme.Peek().Reduced }
	c := ui.Current()
	track = &theme.DialogMotionTrack{}
	initOpen := ui.Untrack(readOpen)
	prog, moving, rem := track.Sync(c.Now(), initOpen, peekReduced())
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
		pNow, isMoving, nextRem := track.Sync(c.Now(), nextOpen, peekReduced())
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
func ModalDialog(spec ModalDialogSpec) {
	overlay.ModalDialog(spec)
}

// ConfirmDialog 渲染带默认本地化取消文案的二次确认弹窗。
func ConfirmDialog(spec ConfirmDialogSpec) {
	if spec.CancelLabel == "" {
		spec.CancelLabel = locales.In(ui.Current().Locale()).CommonCancel()
	}
	overlay.ConfirmDialog(spec)
}

// DialogActionButton 渲染弹窗底栏标准操作按钮。
func DialogActionButton(key, label string, tone DialogActionTone, disabled bool, onClick func()) {
	overlay.DialogActionButton(key, label, tone, disabled, onClick)
}

// cloneEditorState 拷贝公开配置字段并共享底层 *editor.Buffer，返回带全新私有渲染态的新 *editor.State（仅供并发副窗格隔离使用）。
func cloneEditorState(src *editor.State) *editor.State {
	if src == nil {
		return nil
	}
	dst := &editor.State{
		Buffer: src.Buffer, Font: src.Font, LineHeight: src.LineHeight, TabSize: src.TabSize, Indent: src.Indent,
		SoftWrap: src.SoftWrap, WrapColumn: src.WrapColumn, LineNumbers: src.LineNumbers, GutterDigits: src.GutterDigits,
		ReadOnly: src.ReadOnly, Whitespace: src.Whitespace, WrapGuides: src.WrapGuides, NoIndentGuides: src.NoIndentGuides,
		NoScrollPastEnd: src.NoScrollPastEnd, ScrollMargin: src.ScrollMargin, NoAutoClose: src.NoAutoClose,
		NoFolding: src.NoFolding, NoActiveLine: src.NoActiveLine, CursorShape: src.CursorShape, FitContent: src.FitContent,
		KeepScrollbars: src.KeepScrollbars, NoScrollbars: src.NoScrollbars, Scrollbar: src.Scrollbar,
		Placeholder: src.Placeholder, Label: src.Label, Theme: src.Theme, Bindings: src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier, DiffBase: src.DiffBase, OnCompletion: src.OnCompletion,
		OnHover: src.OnHover, HoverDelay: src.HoverDelay, NoPointerHover: src.NoPointerHover, OnDefinition: src.OnDefinition,
		NoDefinitionClick: src.NoDefinitionClick, NoDefinitionLink: src.NoDefinitionLink, OnGutterClick: src.OnGutterClick,
		ContextMenu: src.ContextMenu, GutterMarks: src.GutterMarks, LineBackgrounds: src.LineBackgrounds,
		TextBackgrounds: src.TextBackgrounds, OnInput: src.OnInput, NoInputMethod: src.NoInputMethod,
		RenderFindBar: src.RenderFindBar, RenderGoToLine: src.RenderGoToLine,
		RenderCompletions: src.RenderCompletions, RenderHover: src.RenderHover,
	}
	if sy := src.ScrollY(); sy > 0 {
		dst.SetScrollY(sy)
	}
	if sx := src.ScrollX(); sx > 0 {
		dst.SetScrollX(sx)
	}
	return dst
}

// cloneDiffState 拷贝公开配置字段并共享底层 Old/New *editor.Buffer，返回带全新私有渲染态的 *editor.DiffState（仅供并发副窗格隔离使用）。
func cloneDiffState(src *editor.DiffState) *editor.DiffState {
	if src == nil {
		return nil
	}
	dst := &editor.DiffState{
		Old: src.Old, New: src.New, Layout: src.Layout, SplitPercent: src.SplitPercent, Editable: src.Editable,
		Inline: src.Inline, Indicators: src.Indicators, ContextLines: src.ContextLines,
		ExpansionLines: src.ExpansionLines, ExpandUnchanged: src.ExpandUnchanged,
		NoBackground: src.NoBackground, NoLineNumbers: src.NoLineNumbers, Wrap: src.Wrap, FitContent: src.FitContent,
		ScrollPastEnd: src.ScrollPastEnd, KeepScrollbars: src.KeepScrollbars, NoScrollbars: src.NoScrollbars,
		Font: src.Font, LineHeight: src.LineHeight, TabSize: src.TabSize, Theme: src.Theme, Bindings: src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier, HunkActions: src.HunkActions, LineSelection: src.LineSelection,
		OnLineSelection: src.OnLineSelection, OnGutterButton: src.OnGutterButton, Annotations: src.Annotations,
		RenderAnnotation: src.RenderAnnotation, OnView: src.OnView, RenderSeparator: src.RenderSeparator,
		RenderHunkActions: src.RenderHunkActions, RenderGutterButton: src.RenderGutterButton,
		RenderFindBar: src.RenderFindBar, RenderGoToLine: src.RenderGoToLine,
	}
	if sy := src.ScrollY(); sy > 0 {
		dst.SetScrollY(sy)
	}
	return dst
}

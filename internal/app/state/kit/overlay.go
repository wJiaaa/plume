// overlay.go 收口锚点弹层、弹层搜索栏、菜单项、模态窗与确认弹窗的应用层统一入口。
package kit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/motion"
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
	CommandMenuSingleRowH        = overlay.CommandMenuSingleRowH
	CommandMenuPadY              = overlay.CommandMenuPadY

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

func PopoverRowRadius() func() float32 { return overlay.PopoverRowRadius() }
func ApplyPopoverShadow(el ui.Element) { el.Style(theme.LivePopoverShadow()) }
func ApplyDialogShadow(el ui.Element)  { el.Style(theme.LiveDialogShadow()) }
func PopoverMotion(placement PopoverPlacement) motion.Spec {
	return overlay.PopoverMotion(placement)
}

// Popover 渲染锚点或坐标定位的浮层卡片。
func Popover(spec PopoverSpec) {
	overlay.Popover(spec)
}

// PopoverHost 托管布尔受控浮层的完整内容入退场生命周期，消除关闭惨白空壳。
func PopoverHost(open func() bool, opts PopoverHostOptions, build func()) {
	overlay.PopoverHost(open, opts, build)
}

// PopoverHostKeyed 托管按键区分身份的受控浮层完整内容入退场生命周期。
func PopoverHostKeyed(keyFn func() string, opts PopoverHostOptions, build func(activeKey string)) {
	overlay.PopoverHostKeyed(keyFn, opts, build)
}

// Dropdown 渲染遵循全站统一视觉与动效基线的受控下拉菜单。
func Dropdown(spec DropdownSpec) {
	overlay.Dropdown(spec)
}

// MenuItemShell 渲染带统一五态底板、防抢焦与可选固定右勾占位槽的自定义菜单行。
func MenuItemShell(spec MenuItemShellSpec, body func()) ui.Element {
	return overlay.MenuItemShell(spec, body)
}

// DropdownChevron 渲染全站统一的 0°↔180° 对称平滑旋转下拉箭头（透传 action.DropdownChevron）。
func DropdownChevron[V ui.BoolValue, C s.ColorValue](key string, open V, size float32, fg C) ui.Element {
	return action.DropdownChevron(key, open, size, fg)
}

// BuildPopoverSearchBar 渲染带自动聚焦与 Escape 关闭的弹层内置搜索栏（placeholder 由响应式读取器提供）。
func BuildPopoverSearchBar(key string, query *ui.Signal[string], ref *ui.Element, placeholder func() string, onEscape func()) {
	BuildPopoverSearchBarEx(PopoverSearchBarSpec{
		BarKey:      key + "-bar",
		InputKey:    key + "-input",
		ClearKey:    key + "-clear",
		Query:       query,
		Ref:         ref,
		Placeholder: placeholder,
		FontSize:    13.5,
		AutoFocus:   true,
		OnEscape:    onEscape,
	})
}

// BuildPopoverSearchBarEx 渲染可完全定制的弹层搜索栏（自动补默认响应式清除文案）。
func BuildPopoverSearchBarEx(spec PopoverSearchBarSpec) {
	if spec.ClearLabel == nil {
		spec.ClearLabel = locales.CommonClearSearch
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
func PopoverMenuSectionLabel[L ui.StringValue](key string, title L, topPad float32) {
	overlay.MenuSection(key, title, topPad)
}
func PopoverMenuEmpty[L ui.StringValue](text L) { overlay.MenuEmpty(text) }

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
func DialogOverlayMotion[V ui.BoolValue](open V) (track *theme.DialogMotionTrack, mounted ui.Reader[bool], animating ui.Reader[bool]) {
	readOpen, _ := readBoolVal(open)
	peekReduced := func() bool { return theme.Peek().Reduced }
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
	if spec.CancelLabel == nil {
		spec.CancelLabel = locales.CommonCancel
	}
	overlay.ConfirmDialog(spec)
}

// DialogActionButton 渲染弹窗底栏标准操作按钮，label 支持静态字符串与响应式读取器。
func DialogActionButton[L ui.StringValue](key string, label L, tone DialogActionTone, disabled bool, onClick func()) {
	overlay.DialogActionButton(key, label, tone, disabled, onClick)
}

// EditorView 在 ui.Untrack 中挂载 MyGo editor.View：
// MyGo v1.0.0-beta.8 的 editor.mount 在挂载体直接读取 c.Locale()，未隔离时会置位整窗 e.langInBody=true
// 导致打开任意代码预览后切换语言触发整棵主窗口重建；Untrack 保留当前 Owner 仅免除该次语言读取。
func EditorView(st *editor.State) ui.Element {
	return ui.Untrack(func() ui.Element { return editor.View(st) })
}

// DiffView 在局部 ui.Dynamic 内挂载 MyGo editor.DiffView：
// MyGo v1.0.0-beta.8 的 DiffView 会在 root.Children 回调（重新 EnterBody）中再次调用 d.eds[i].mount -> c.Locale()，
// 仅用 ui.Untrack 无法拦截子体内的 c.Locale()；借助 ui.Dynamic 保持非空 observer，既可防止置位整窗 e.langInBody=true，
// 又能在切语言时仅原地刷新 DiffView 自身本地化标签（复用同一 *editor.DiffState 与滚动/缓冲区状态）。
func DiffView(st *editor.DiffState) ui.Element {
	host := ui.Box()
	host.Children(func() {
		ui.Dynamic(func() {
			attrs := []s.Attr{s.Width(s.Fill)}
			if st != nil && !st.FitContent {
				attrs = append(attrs, s.Height(s.Fill))
			}
			editor.DiffView(st).Style(attrs...)
		})
	})
	return host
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

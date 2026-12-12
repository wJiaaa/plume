// overlay.go 提供应用层搜索文案、命令菜单、确认弹窗和编辑器挂载隔离。
package kit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

const (
	CommandMenuMaxWidth          = overlay.CommandMenuMaxWidth
	CommandMenuDefaultWidth      = overlay.CommandMenuDefaultWidth
	CommandMenuMaxHeight         = overlay.CommandMenuMaxHeight
	CommandMenuCompactBreakpoint = overlay.CommandMenuCompactBreakpoint
	CommandMenuSingleRowH        = overlay.CommandMenuSingleRowH
	CommandMenuPadY              = overlay.CommandMenuPadY

	DialogOverlayEpsilon float32 = 0.001
)

type (
	PopoverSearchBarSpec = form.PopoverSearchSpec
	CommandMenuItem      = overlay.CommandMenuItem
	CommandMenuSpec      = overlay.CommandMenuSpec
	DialogActionTone     = overlay.DialogActionTone
	ModalDialogSpec      = overlay.ModalDialogSpec
	ConfirmDialogSpec    = overlay.ConfirmDialogSpec
)

const (
	DialogToneSecondary = overlay.DialogToneSecondary
	DialogTonePrimary   = overlay.DialogTonePrimary
	DialogToneDanger    = overlay.DialogToneDanger
)

func ApplyPopoverShadow(el ui.Element) { el.Style(theme.LivePopoverShadow()) }
func ApplyDialogShadow(el ui.Element)  { el.Style(theme.LiveDialogShadow()) }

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

// CommandMenu 渲染面向斜杠等前缀命令补全的专用浮层菜单。
func CommandMenu(spec CommandMenuSpec) {
	overlay.CommandMenu(spec)
}

// CommandMenuActiveScrollY 计算命令菜单当前选中项滚入视口所需的纵向滚动偏移。
func CommandMenuActiveScrollY(items []CommandMenuItem, active int, showGroups, compactTwoLine bool, headerTitle string, viewH, curY float32) float32 {
	return overlay.CommandMenuActiveScrollY(items, active, showGroups, compactTwoLine, headerTitle, viewH, curY)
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

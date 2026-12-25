// overlay.go 提供应用层搜索文案、命令菜单、确认弹窗和编辑器挂载隔离。
package kit

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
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

type readOnlyEditorMenuState struct {
	seq      uint64
	point    ui.Point
	label    string
	selected string
	editorEl ui.Element
}

// EditorView 让挂载时缓存的菜单词条跟随语言，同时复用编辑器的缓冲区与选区。
func EditorView(st *editor.State) ui.Element {
	return EditorViewWithRef(st, nil)
}

// EditorViewWithRef 将面板句柄绑定到真正接收键盘输入的元素。
func EditorViewWithRef(st *editor.State, ref *ui.Element) ui.Element {
	return EditorViewWithMenu(st, ref, nil)
}

// EditorViewWithMenu 挂载代码编辑器并绑定可选句柄；当编辑器为只读且未自定义原生 ContextMenu 时，
// 统一改用 Plume Satin overlay.Popover 精简菜单（复制/全选/查找，并支持在底部追加业务项）。
func EditorViewWithMenu(st *editor.State, ref *ui.Element, extraMenu func(m locales.Messages, closeMenu func())) ui.Element {
	usePlumeMenu := st != nil && st.ReadOnly && st.ContextMenu == nil
	var menuSig *ui.Signal[*readOnlyEditorMenuState]
	var menuSeq uint64
	host := localizedEditor(st != nil && st.FitContent, func() {
		if !usePlumeMenu {
			return
		}
		menuSig = ui.NewSignal[*readOnlyEditorMenuState](nil)
		mountReadOnlyEditorMenuHost(st, menuSig, extraMenu)
	}, func() ui.Element {
		focused := st != nil && st.Focused()
		ed := editor.View(st)
		if ref != nil {
			ed.Ref(ref)
		}
		if usePlumeMenu && menuSig != nil {
			ed = overlay.BindRightClick(ed, func(pt ui.Point) {
				// 捕获右键瞬间的选区文本，避免菜单接管焦点后丢失待复制内容。
				menuSeq++
				menuSig.Set(&readOnlyEditorMenuState{
					seq:      menuSeq,
					point:    pt,
					label:    st.Label,
					selected: ui.Untrack(st.SelectedText),
					editorEl: ed,
				})
			})
		}
		if focused {
			ed.Focus()
		}
		return ed
	})
	attachEditorHorizontalClaim(host, func() (float32, float32) {
		if st == nil {
			return 0, 0
		}
		return ui.Untrack(st.ScrollX), ui.Untrack(st.MaxScrollX)
	})
	return host
}

func mountReadOnlyEditorMenuHost(
	st *editor.State,
	menuSig *ui.Signal[*readOnlyEditorMenuState],
	extraMenu func(m locales.Messages, closeMenu func()),
) {
	c := ui.Current()
	baseKey := fmt.Sprintf("ed-ro-ctx-%p", st)
	overlay.PopoverHostKeyed(func() string {
		cur := menuSig.Get()
		if cur == nil {
			return ""
		}
		return fmt.Sprintf("%s-%d", baseKey, cur.seq)
	}, overlay.PopoverHostOptions{}, func(activeKey string) {
		p := menuSig.Peek()
		if p == nil {
			return
		}
		closeMenu := func() {
			if menuSig.Peek() != nil {
				menuSig.Set(nil)
			}
		}
		refocus := func() {
			if c == nil || !p.editorEl.Valid() {
				return
			}
			// 等浮层卸载完成后归还焦点，确保选区高亮与后续键盘快捷键立即生效。
			c.Post(func() {
				if p.editorEl.Valid() {
					p.editorEl.Focus()
				}
			})
		}
		lbl := p.label
		overlay.Popover(overlay.PopoverSpec{
			Key:          activeKey,
			FromPoint:    true,
			Point:        p.point,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignStart,
			Width:        overlay.PopoverWidthCompact,
			MaxHeight:    overlay.PopoverMaxHeight,
			Surface:      overlay.SurfaceMenu,
			Role:         ui.RoleMenu,
			Label:        func() string { return lbl },
			HandleEscape: true,
			OnClose:      closeMenu,
			OnCard: func(card ui.Element) {
				// 因为编辑器聚焦且有选区时会优先消费 KeyEscape 去清空选区，
				// 所以菜单展开时由无焦点环的浮层卡片接管焦点，按 Esc 直接关闭菜单并保留选区。
				card.Focusable().FocusRing(false).Focus()
				card.OverlayShortcut(0, ui.KeyEscape, func() {
					closeMenu()
					refocus()
				})
			},
			Body: func(ui.Element) {
				ui.DynamicOn(c.Locale, func(loc string) {
					m := locales.In(loc)
					hasSel := p.selected != ""
					ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:          "ed-ctx-copy",
							Icon:         icons.Copy,
							Title:        m.CommonCopy,
							TrailingText: func() string { return ShortcutLabel("C") },
							Disabled:     !hasSel,
							OnClick: func() {
								closeMenu()
								txt := ui.Untrack(st.SelectedText)
								if txt == "" {
									txt = p.selected
								}
								if txt != "" && c != nil {
									c.WriteClipboard(txt)
								}
								refocus()
							},
						})
						overlay.MenuItem(overlay.MenuItemSpec{
							Key:          "ed-ctx-select-all",
							Icon:         icons.CheckSquare,
							Title:        m.CommonSelectAll,
							TrailingText: func() string { return ShortcutLabel("A") },
							OnClick: func() {
								closeMenu()
								st.Run(editor.SelectAll)
								refocus()
							},
						})
						if !st.FitContent {
							overlay.MenuItem(overlay.MenuItemSpec{
								Key:          "ed-ctx-find",
								Icon:         icons.Search,
								Title:        m.ToolVerbFind,
								TrailingText: func() string { return ShortcutLabel("F") },
								OnClick: func() {
									closeMenu()
									st.Run(editor.Find)
								},
							})
						}
						if extraMenu != nil {
							extraMenu(m, closeMenu)
						}
					})
				})
			},
		})
	})
}

// DiffView 隔离差异视图在初次挂载及布局期挂载默认部件（分隔条、行号槽按钮、变更块操作）时的语言读取，
// 同时监听布局切换信号以按需原地重建：因为 MyGo 的 DiffView 既会在布局期默认部件与 Children 回调中读取 Locale()，
// 又仅在挂载期按 Layout 创建或卸载分栏旧侧编辑器与中缝，外层 ui.Dynamic 统一追踪语言与布局信号，
// 既可防止置位整窗 langInBody 触发重载，又能在切语言或切分栏/统一布局时原地重建（其余变更仍零重建）。
func DiffView(st *editor.DiffState) ui.Element {
	if st != nil {
		if st.RenderSeparator == nil {
			// 因为 DefaultSeparator 在布局期经 Children(EnterBody) 调用 c.Locale()，所以用 ui.Untrack 隔离，改由外层 ui.Dynamic 统一响应语言变化。
			st.RenderSeparator = func(el ui.Element, sep *editor.DiffSeparator) {
				ui.Untrack(func() struct{} {
					editor.DefaultSeparator(el, sep)
					return struct{}{}
				})
			}
		}
		if st.RenderGutterButton == nil {
			// 因为 DefaultGutterButton 在悬停行号槽布局期调用 ui.Current().Locale()，不隔离会置位整窗 langInBody 导致切语言重载。
			st.RenderGutterButton = func(el ui.Element, r editor.DiffLineRange) {
				ui.Untrack(func() struct{} {
					editor.DefaultGutterButton(el, r)
					return struct{}{}
				})
			}
		}
		if st.RenderHunkActions == nil {
			// 因为 DefaultHunkActions 在布局期调用 ui.Current().Locale()，同样需要隔离以免污染整窗语言订阅。
			st.RenderHunkActions = func(el ui.Element, a *editor.DiffHunkActions) {
				ui.Untrack(func() struct{} {
					editor.DefaultHunkActions(el, a)
					return struct{}{}
				})
			}
		}
	}
	var slot *diffLayoutSlot
	host := localizedEditor(st != nil && st.FitContent, func() {
		slot = bindDiffLayoutSlot(st)
	}, func() ui.Element {
		if slot != nil {
			_ = slot.rev.Get()
			slot.layout = st.Layout
		}
		return editor.DiffView(st)
	})
	attachDiffHorizontalClaim(host, st)
	return host
}

func attachEditorHorizontalClaim(host ui.Element, readX func() (curX, maxX float32)) {
	if readX == nil {
		return
	}
	c := ui.Current()
	host.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DX == 0 || !ev.Precise || ev.Momentum {
			return false
		}
		if curX, maxX := readX(); canEditorScrollX(ev.DX, curX, maxX) {
			layout.MarkHorizontalScrollClaim(c, c.Now(), ev)
		}
		return false
	})
}

func attachDiffHorizontalClaim(host ui.Element, st *editor.DiffState) {
	if st == nil {
		return
	}
	c := ui.Current()
	host.OnScroll(func(ev ui.ScrollEvent) bool {
		if ev.DX == 0 || !ev.Precise || ev.Momentum {
			return false
		}
		can := ui.Untrack(func() bool {
			if canEditorScrollX(ev.DX, st.ScrollX(editor.DiffNew), st.MaxScrollX(editor.DiffNew)) {
				return true
			}
			return st.Layout != editor.DiffUnified &&
				canEditorScrollX(ev.DX, st.ScrollX(editor.DiffOld), st.MaxScrollX(editor.DiffOld))
		})
		if can {
			layout.MarkHorizontalScrollClaim(c, c.Now(), ev)
		}
		return false
	})
}

func canEditorScrollX(dx, curX, maxX float32) bool {
	if maxX <= 0.5 {
		return false
	}
	return (dx > 0 && curX < maxX-0.5) || (dx < 0 && curX > 0.5)
}

func localizedEditor(fitContent bool, init func(), mount func() ui.Element) ui.Element {
	host := ui.Box()
	host.Children(func() {
		if init != nil {
			init()
		}
		ui.Dynamic(func() {
			attrs := []s.Attr{s.Width(s.Fill)}
			if !fitContent {
				attrs = append(attrs, s.Height(s.Fill))
			}
			mount().Style(attrs...)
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
		GutterPadding: src.GutterPadding, ReadOnly: src.ReadOnly, Whitespace: src.Whitespace, WrapGuides: src.WrapGuides,
		NoIndentGuides: src.NoIndentGuides, NoStickyScroll: src.NoStickyScroll, NoScrollPastEnd: src.NoScrollPastEnd,
		ScrollMargin: src.ScrollMargin, NoAutoClose: src.NoAutoClose, NoFolding: src.NoFolding,
		KeepFoldMarkers: src.KeepFoldMarkers, BracketColors: src.BracketColors, NoActiveLine: src.NoActiveLine,
		CursorShape: src.CursorShape, FitContent: src.FitContent, KeepScrollbars: src.KeepScrollbars,
		NoScrollbars: src.NoScrollbars, NoScrollbarCarets: src.NoScrollbarCarets, Scrollbar: src.Scrollbar,
		Placeholder: src.Placeholder, Label: src.Label, Theme: src.Theme, Bindings: src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier, DiffBase: src.DiffBase, OnCompletion: src.OnCompletion,
		OnHover: src.OnHover, HoverDelay: src.HoverDelay, NoPointerHover: src.NoPointerHover, OnDefinition: src.OnDefinition,
		NoDefinitionClick: src.NoDefinitionClick, NoDefinitionLink: src.NoDefinitionLink, OnGutterClick: src.OnGutterClick,
		ContextMenu: src.ContextMenu, GutterMarks: src.GutterMarks, LineBackgrounds: src.LineBackgrounds,
		TextBackgrounds: src.TextBackgrounds, OnInput: src.OnInput, NoInputMethod: src.NoInputMethod,
		RenderFindBar: src.RenderFindBar, RenderGoToLine: src.RenderGoToLine,
		RenderCompletions: src.RenderCompletions, RenderHover: src.RenderHover,
	}
	if sy := ui.Untrack(src.ScrollY); sy > 0 {
		dst.SetScrollY(sy)
	}
	if sx := ui.Untrack(src.ScrollX); sx > 0 {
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
	if sy := ui.Untrack(src.ScrollY); sy > 0 {
		dst.SetScrollY(sy)
	}
	return dst
}

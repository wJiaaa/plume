// chat_markdown_file_menu.go 渲染文件签悬停出口条、同名候选选单浮层与首选编辑器打开方式菜单。
package filelink

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// applyTooltipLook 给 markdown Preview 浮层套上 Satin 实体卡片外观（p.Float + 1px 边框 + 浮层轻影），
// 确保浅/深色下文字对比清晰且不与反色 Tooltip 底色冲突。
func applyTooltipLook(tip ui.Element) {
	r := theme.Reader()
	t := ui.Untrack(ui.Current().Theme)
	tip.Style(
		s.MaxWidth(t.Space(80)), s.Padding(6, 10), s.BorderWidth(1), s.FontSize(t.FontSize-1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.Float), s.BorderColor(cur.LineFloat), s.TextColor(cur.Ink), theme.PopoverShadowAttr(cur.DarkMix))
		}),
	)
}

func (a *view) openFilePreviewFromContext(target string, line int, fromPopout bool) {
	if a.host.OpenFilePreviewAtLine != nil {
		a.host.OpenFilePreviewAtLine(target, line)
	}
	if fromPopout {
		if a.app.RT != nil && a.app.RT.HasDispatch() {
			a.app.RT.Dispatch(func() {})
		}
		if a.app.Host.FocusMainWindow != nil {
			a.app.Host.FocusMainWindow()
		}
	}
}

// buildFileRefPreviewTooltipFor 渲染文件签悬停出口条：展示完整相对路径（含行号）与直达操作提示。
func (a *view) buildFileRefPreviewTooltipFor(dest, cwd, sessionID string) func(tip ui.Element) {
	c := ui.Current()
	r := theme.Reader()
	m := locales.In(c.Locale())
	makeTip := func(shown, hint string) func(tip ui.Element) {
		return func(tip ui.Element) {
			applyTooltipLook(tip)
			tip.Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(shown).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(s.Palette.Text))
					ui.Text(hint).Style(s.FontSize(11), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			})
		}
	}
	// 悬停预览处于渲染热路径：必须走快表缓存 resolveWorkspaceFileRefFor 与非阻塞 PreferredEditorCachedFor，严禁同步磁盘 I/O。
	ref := a.resolveWorkspaceFileRefFor(cwd, sessionID, dest, c)
	if !ref.Ok {
		return nil
	}
	shown := MarkdownFileRefTooltip(ref)
	if shown == "" {
		shown = markdown.FormatPathWithLine(ref.RelPath, ref.Line, ref.EndLine)
	}
	hint := locales.MdFileHoverOpenHint()
	prefEditor := a.app.Prefs.PreferredEditor()
	if ref.IsDir || strings.TrimSpace(prefEditor) == kit.PreferredEditorReveal {
		hint = kit.PreferredEditorRevealLabel(m)
	} else if ed, ok := kit.PreferredEditorCachedFor(prefEditor); ok {
		hint = hint + " · " + ed.Name
	}
	return makeTip(shown, hint)
}

// BuildEditorMenu 为已校验的普通文件添加首选编辑器与打开方式；无编辑器时由调用方决定默认项位置。
func BuildEditorMenu(
	menu *ui.Menu, ref pane.WorkspaceFileRef, msgs locales.Messages,
	preferred string, notify func(ui.Toast), addDefault func(*ui.Menu),
) bool {
	editors := kit.DetectInstalledEditors()
	if len(editors) == 0 {
		return false
	}
	addEditor := func(parent *ui.Menu, label string, editor kit.DetectedEditor) {
		item := parent.Item(label)
		if editor.MenuIcon != nil {
			item.Icon(editor.MenuIcon)
		}
		item.OnClick(func() {
			if err := kit.OpenPathInEditor(editor, ref.AbsPath, ref.Line); err != nil {
				notify(ui.Toast{Title: err.Error(), Type: "error"})
			}
		})
	}
	if editor, ok := kit.SelectPreferredEditor(editors, preferred); ok {
		addEditor(menu, msgs.MdContextOpenInEditor(editor.Name), editor)
	}
	menu.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
		for _, editor := range editors {
			addEditor(sub, editor.Name, editor)
		}
		sub.Separator()
		addDefault(sub)
	})
	return true
}

func (a *view) filterSafeCandidatePaths(cands []string) []string {
	out := make([]string, 0, len(cands))
	for _, cand := range cands {
		canon := workspace.Canonical(cand)
		if workspace.IsSecretPath(canon) || workspace.IsDataDirPath(a.app.DataDir, canon) {
			continue
		}
		if err := workspace.IsSafeLocalPreviewPath(cand, nil); err != nil {
			continue
		}
		out = append(out, cand)
	}
	return out
}

// buildFileCandidatesPopoverFor 在指定窗口作用域内弹出同名模糊文件签的候选路径列表，供用户直达目标文件。
func (a *view) buildFileCandidatesPopoverFor(win *state.WindowScope) {
	if win == nil {
		win = a.app.CurrentWindow()
	}
	if win == nil {
		return
	}
	menuMemo := ui.NewMemoFunc(func() *pane.FileCandidatesMenuState {
		st := win.WatchFileCandidates()
		if st == nil || len(st.Candidates) == 0 {
			return nil
		}
		return st
	}, func(x, y *pane.FileCandidatesMenuState) bool {
		return x == y
	})

	ui.DynamicOn(menuMemo.Get, func(st *pane.FileCandidatesMenuState) {
		if st == nil || len(st.Candidates) == 0 {
			return
		}
		a.renderFileCandidatesPopoverFor(win, st)
	})
}

func (a *view) renderFileCandidatesPopoverFor(win *state.WindowScope, st *pane.FileCandidatesMenuState) {
	c := ui.Current()
	r := theme.Reader()
	winSize := c.Size()
	titleFn := locales.MdFileCandidatesTitle
	closeMenu := func() {
		win.SetFileCandidates(nil)
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "fcand-backdrop",
		DialogKey:   "fcand-card",
		Label:       titleFn,
		Width:       460,
		MinWidth:    280,
		OnClose:     closeMenu,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(6)).Children(func() {
				ui.Text(titleFn).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(s.Palette.Text))
				ui.Text(markdown.FormatPathWithLine(st.Raw, st.Line, 0)).Style(s.FontSize(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				listMaxH := min(float32(320), max(float32(140), winSize.Peek().Height-200))
				layout.NativeScroll("fcand-scroll", nil, layout.NativeScrollOptions{
					MaxHeight: listMaxH, TopInset: 4, BottomInset: func() float32 { return 4 },
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(4, 0, 0, 0)).Children(func() {
						for _, cand := range st.Candidates {
							target := cand
							rel := target
							if a.host.PreviewRelPath != nil {
								rel = a.host.PreviewRelPath(target)
							}
							overlay.MenuItemShell(overlay.MenuItemShellSpec{
								Key:     "fcand-item-" + target,
								Label:   func() string { return rel },
								Height:  30,
								Padding: []float32{0, 8},
								OnClick: func() {
									line := st.Line
									fromPopout := a.app.WindowPopout() != nil || a.app.IsPopoutPaneID(st.PaneID)
									closeMenu()
									a.openFilePreviewFromContext(target, line, fromPopout)
								},
							}, func() {
								ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									look := icons.FileLookFor(target, false, false)
									ui.Icon(look.Icon).Style(
										s.Width(13.5), s.Height(13.5), s.NoShrink(true),
										s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
											return look.Color(cur.DarkMix)
										})),
									)
									ui.Text(rel).Style(
										s.FontSize(12.5),
										s.TextColor(s.Palette.Text),
										s.SingleLine(true), s.Grow(1), s.MinWidth(0),
									).TruncateMiddle()
								})
							})
						}
					})
				})
			})
		},
	})
}

// BindMarkdownFileChoiceMenu 为同名模糊文件签绑定自研 overlay.Popover 候选菜单，
// 替代原生 Element.Menu，支持防重开、长列表滚动与 Esc/外部点击关闭。
func BindMarkdownFileChoiceMenu(link ui.Element, getChoices func() []markdown.FileLinkChoice) {
	link.HasPopup(ui.PopupMenu)
	openSig := ui.NewSignal(false)
	var pressedWhileOpen bool
	closeMenu := func() {
		if openSig.Peek() {
			openSig.Set(false)
		}
	}
	link.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 {
			pressedWhileOpen = openSig.Peek()
		}
	})
	link.OnClick(func() {
		if pressedWhileOpen {
			pressedWhileOpen = false
			closeMenu()
			return
		}
		if getChoices != nil && len(getChoices()) > 0 {
			openSig.Set(true)
		}
	})
	overlay.Popover(overlay.PopoverSpec{
		Key:       "md-file-choice-pop",
		Open:      openSig.Get,
		Anchor:    link,
		Placement: overlay.PlacementBottom,
		Align:     overlay.AlignStart,
		WidthMode: overlay.WidthClamp,
		MinWidth:  overlay.PopoverWidthCompact,
		MaxWidth:  360,
		MaxHeight: overlay.PopoverMaxHeight,
		Surface:   overlay.SurfaceMenu,
		Role:      ui.RoleMenu,
		Label:     locales.MdFileCandidatesTitle,
		OnClose:   closeMenu,
		Body: func(ui.Element) {
			if getChoices == nil {
				return
			}
			choices := getChoices()
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				for i, ch := range choices {
					choice := ch
					path := choice.Path
					if path == "" {
						path = choice.Label
					}
					look := icons.FileLookFor(path, false, false)
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:       fmt.Sprintf("md-fc-%d", i),
						Title:     func() string { return choice.Label },
						Icon:      look.Icon,
						IconColor: func(cur theme.Palette) s.Color { return look.Color(cur.DarkMix) },
						OnClick: func() {
							closeMenu()
							if choice.OnClick != nil {
								choice.OnClick()
							}
						},
					})
				}
			})
		},
	})
}

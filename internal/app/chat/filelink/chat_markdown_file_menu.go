// chat_markdown_file_menu.go 渲染文件签悬停出口条、同名候选选单浮层与完整右键上下文菜单（含编辑器打开方式、默认浏览器探测与零吞错反馈）。
package filelink

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func FileKindSVGAndColor(ext string, p theme.Palette) (*ui.SVG, s.Color) {
	lower := strings.ToLower(ext)
	col := theme.FileExtColor(lower, p)
	switch lower {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".css", ".scss", ".less", ".html", ".htm", ".xml":
		return icons.FileCode, col
	case ".json", ".jsonc", ".yaml", ".yml", ".toml":
		return icons.FileJson, col
	case ".sh", ".bash", ".zsh":
		return icons.Terminal, col
	case ".md", ".mdx", ".txt":
		return icons.FileText, col
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return icons.Image, col
	default:
		return icons.File, col
	}
}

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

func (a *view) openLocalPathChecked(p string) {
	if err := mygo.Shell.OpenPath(p); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) openFilePreviewFromContext(target string, line int, fromPopout bool) {
	if a.host.OpenFilePreviewAtLine != nil {
		a.host.OpenFilePreviewAtLine(target, line)
	}
	if fromPopout {
		if a.RT != nil && a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

// buildFileRefPreviewTooltip 渲染文件签悬停出口条：展示完整相对路径（含行号）与直达操作提示。
func (a *view) buildFileRefPreviewTooltip(dest, cwd string) func(tip ui.Element) {
	return a.buildFileRefPreviewTooltipFor(dest, cwd, a.ActiveSessionID())
}

func (a *view) buildFileRefPreviewTooltipFor(dest, cwd, sessionID string) func(tip ui.Element) {
	c := ui.Current()
	r := theme.Reader()
	m := locales.In(c.Locale())
	makeTip := func(shown, hint string) func(tip ui.Element) {
		return func(tip ui.Element) {
			applyTooltipLook(tip)
			tip.Children(func() {
				ui.Column().Style(s.Gap(2)).Children(func() {
					ui.Text(shown).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
					ui.Text(hint).Style(s.FontSize(11), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
				})
			})
		}
	}
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		return makeTip(markdown.FormatPathWithLine(raw, line, 0), m.MdFileHoverMultipleHint(len(cands)))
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
	hint := m.MdFileHoverOpenHint()
	if ref.IsDir || strings.TrimSpace(a.Prefs.PreferredEditor) == kit.PreferredEditorReveal {
		hint = kit.PreferredEditorRevealLabel(m)
	} else if ed, ok := kit.PreferredEditorCachedFor(a.Prefs.PreferredEditor); ok {
		hint = hint + " · " + ed.Name
	}
	return makeTip(shown, hint)
}

// handleMarkdownLinkClick 处理对话内文件签、同名候选签与外链点击，所有系统调用均检查错误。
func (a *view) handleMarkdownLinkClick(dest, cwd string) {
	a.handleMarkdownLinkClickFor(dest, cwd, a.ActiveSessionID())
}

func (a *view) handleMarkdownLinkClickFor(dest, cwd, sessionID string) {
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		safe := a.filterSafeCandidatePaths(cands)
		if len(safe) == 0 {
			return
		}
		a.CloseTransientPopovers()
		paneID := a.WindowPopoutPaneID()
		a.Overlays.FileCandidatesMenu = &state.FileCandidatesMenuState{
			PaneID:     paneID,
			Raw:        raw,
			Line:       line,
			Candidates: safe,
		}
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	if ref := a.parseWorkspaceFileRefForSession(cwd, sessionID, dest, true); ref.Ok {
		if IsAppBundlePath(ref.AbsPath) {
			mygo.Shell.ShowItemInFolder(ref.AbsPath)
			return
		}
		if ref.IsDir {
			a.openLocalPathChecked(ref.AbsPath)
			return
		}
		a.openFilePreviewFromContext(ref.AbsPath, ref.Line, a.WindowPopout() != nil)
		return
	}
	if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
		if a.host.OpenURL != nil && !strings.HasPrefix(dest, "mailto:") && !a.Overlays.ShiftHeld &&
			((a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.IsEnabled("plume.browser")) || a.OpenExternalURL != nil) {
			targetSID := sessionID
			if targetSID == "" {
				targetSID = a.ActiveSessionID()
			}
			if err := a.host.OpenURL(dest, targetSID, a.Overlays.ShiftHeld); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		} else {
			ui.Current().OpenURL(dest)
		}
	}
}

// buildMarkdownLinkContextMenu 渲染文件签右键菜单（含「所选编辑器打开」「打开方式▸」与复制路径 Toast）及外链动态浏览器名菜单。
func (a *view) buildMarkdownLinkContextMenu(m *ui.Menu, dest, cwd string) {
	a.buildMarkdownLinkContextMenuFor(m, dest, cwd, a.ActiveSessionID())
}

func (a *view) buildMarkdownLinkContextMenuFor(m *ui.Menu, dest, cwd, sessionID string) {
	c := ui.Current()
	msgs := locales.In(c.Locale())
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		for _, cand := range a.filterSafeCandidatePaths(cands) {
			target := cand
			label := target
			if a.host.PreviewRelPath != nil {
				label = a.host.PreviewRelPath(target)
			}
			m.Item(label).OnClick(func() {
				a.openFilePreviewFromContext(target, line, a.WindowPopout() != nil)
			})
		}
		m.Separator()
		m.Item(msgs.MdContextCopyRelPath()).OnClick(func() {
			c.WriteClipboard(markdown.FormatPathWithLine(raw, line, 0))
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		})
		m.Separator()
		m.EditItems()
		return
	}
	if ref := a.parseWorkspaceFileRefForSession(cwd, sessionID, dest, true); ref.Ok {
		relText := markdown.FormatPathWithLine(ref.RelPath, ref.Line, ref.EndLine)
		absText := markdown.FormatPathWithLine(ref.AbsPath, ref.Line, ref.EndLine)
		isBundle := IsAppBundlePath(ref.AbsPath)
		if ref.IsDir {
			if !isBundle {
				m.Item(msgs.MdContextOpen()).OnClick(func() {
					a.openLocalPathChecked(ref.AbsPath)
				})
			}
		} else {
			m.Item(msgs.MdContextOpenInFiles()).OnClick(func() {
				a.openFilePreviewFromContext(ref.AbsPath, ref.Line, a.WindowPopout() != nil)
			})
			if !isBundle {
				if prefEd, ok := kit.PreferredEditorFor(a.Prefs.PreferredEditor); ok {
					ed := prefEd
					item := m.Item(msgs.MdContextOpenInEditor(ed.Name))
					if ed.MenuIcon != nil {
						item.Icon(ed.MenuIcon)
					}
					item.OnClick(func() {
						if err := kit.OpenPathInEditor(ed, ref.AbsPath, ref.Line); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					})
				}
				editors := kit.DetectInstalledEditors()
				m.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
					for _, ed := range editors {
						editorChoice := ed
						item := sub.Item(editorChoice.Name)
						if editorChoice.MenuIcon != nil {
							item.Icon(editorChoice.MenuIcon)
						}
						item.OnClick(func() {
							if err := kit.OpenPathInEditor(editorChoice, ref.AbsPath, ref.Line); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						})
					}
					if len(editors) > 0 {
						sub.Separator()
					}
					sub.Item(msgs.MdContextOpenDefault()).OnClick(func() {
						a.openLocalPathChecked(ref.AbsPath)
					})
				})
			}
		}
		m.Item(msgs.SettingsRevealInFinder()).OnClick(func() {
			mygo.Shell.ShowItemInFolder(ref.AbsPath)
		})
		m.Separator()
		m.Item(msgs.MdContextCopyRelPath()).OnClick(func() {
			c.WriteClipboard(relText)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		})
		m.Item(msgs.MdContextCopyAbsPath()).OnClick(func() {
			c.WriteClipboard(absText)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		})
		m.Separator()
		m.EditItems()
		return
	}
	if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
		browserLabel := msgs.MdContextOpenBrowser()
		if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
			browserLabel = msgs.MdContextOpenInBrowserName(bn)
		}
		m.Item(browserLabel).OnClick(func() {
			c.OpenURL(dest)
		})
		m.Item(msgs.MdContextCopyLink()).OnClick(func() {
			c.WriteClipboard(dest)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedLinkToast(), Type: "success"})
		})
		m.Separator()
	}
	m.EditItems()
}

func (a *view) filterSafeCandidatePaths(cands []string) []string {
	out := make([]string, 0, len(cands))
	for _, cand := range cands {
		canon := workspace.Canonical(cand)
		if workspace.IsSecretPath(canon) || workspace.IsDataDirPath(a.DataDir, canon) {
			continue
		}
		if err := workspace.IsSafeLocalPreviewPath(cand, nil); err != nil {
			continue
		}
		out = append(out, cand)
	}
	return out
}

// buildFileCandidatesPopover 当同名模糊文件签被点击时弹出可滚动候选路径列表，供用户直达目标文件。
func (a *view) buildFileCandidatesPopover() {
	menuMemo := ui.NewMemoFunc(func() *state.FileCandidatesMenuState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		st := a.Overlays.FileCandidatesMenu
		if st == nil || len(st.Candidates) == 0 {
			return nil
		}
		return st
	}, func(x, y *state.FileCandidatesMenuState) bool {
		return x == y
	})

	ui.DynamicOn(menuMemo.Get, func(st *state.FileCandidatesMenuState) {
		if st == nil || len(st.Candidates) == 0 {
			return
		}
		a.renderFileCandidatesPopover(st)
	})
}

func (a *view) renderFileCandidatesPopover(st *state.FileCandidatesMenuState) {
	c := ui.Current()
	r := theme.Reader()
	winSize := c.Size()
	readRed := func() bool { return a.ReduceMotion() || theme.ReducedOf(r)() }
	initRed := ui.Untrack(readRed)
	titleFn := func() string { return locales.In(c.Locale()).MdFileCandidatesTitle() }
	closeMenu := func() {
		a.Overlays.FileCandidatesMenu = nil
		a.Signals.Notify(kit.DomainOverlays)
	}

	ui.Overlay(func() {
		backdrop := ui.Box().Key("fcand-backdrop").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return s.RGBA(0, 0, 0, kit.LerpFloat32(0.22, 0.38, cur.DarkMix)) })),
		)
		theme.ApplyDialogBackdrop(backdrop, initRed)
		backdrop.OnPress(func(down bool) {
			if down {
				closeMenu()
			}
		})

		cardW := func() float32 { return min(float32(460), max(float32(280), winSize.Get().Width-40)) }
		card := ui.Column().Key("fcand-card").Style(
			s.Position(s.Absolute),
			s.Left(func() s.Length { return s.Px((winSize.Get().Width - cardW()) / 2) }),
			s.Top(func() s.Length { return s.Px(max(float32(64), winSize.Get().Height*0.20)) }),
			s.Width(func() s.Length { return s.Px(cardW()) }),
			s.BorderWidth(1), s.Padding(12), s.Gap(6),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RDialog), s.Background(cur.Float), s.BorderColor(cur.LineFloat), theme.DialogShadowAttr(cur.DarkMix))
			}),
		).Modal().Role(ui.RoleDialog).Label(titleFn)
		theme.ApplyDialogBackdrop(card, initRed)
		theme.AttachDialogEnterScale(card, initRed)
		card.OverlayShortcut(0, ui.KeyEscape, closeMenu)

		card.Children(func() {
			ui.Text(titleFn).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })))
			ui.Text(markdown.FormatPathWithLine(st.Raw, st.Line, 0)).Style(s.FontSize(12), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
			listMaxH := min(float32(320), max(float32(140), winSize.Peek().Height-200))
			layout.NativeScroll("fcand-scroll", nil, layout.NativeScrollOptions{
				MaxHeight: listMaxH, ReducedFn: readRed, TopInset: 4, BottomInset: 4,
			}, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(2), s.Padding(4, 0, 0, 0)).Children(func() {
					for _, cand := range st.Candidates {
						target := cand
						rel := target
						if a.host.PreviewRelPath != nil {
							rel = a.host.PreviewRelPath(target)
						}
						ext := strings.ToLower(filepath.Ext(target))
						btn := ui.ButtonBase().Key("fcand-item-"+target).Style(
							s.Width(s.Fill), s.Height(30), s.Padding(0, 8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(s.Radius(cur.RSM), s.Hover(s.Background(cur.CardHover)), theme.HoverAttr(cur.Animating))
							}),
						).Label(rel)
						btn.Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
								ic, _ := FileKindSVGAndColor(ext, r.Peek())
								ui.Icon(ic).Style(s.Width(13.5), s.Height(13.5), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return theme.FileExtColor(ext, cur) })), s.NoShrink(true))
								ui.Text(rel).Style(s.FontSize(12.5), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).TruncateMiddle()
							})
						})
						btn.OnClick(func() {
							line := st.Line
							fromPopout := a.WindowPopout() != nil || a.IsPopoutPaneID(st.PaneID)
							closeMenu()
							a.openFilePreviewFromContext(target, line, fromPopout)
						})
					}
				})
			})
		})
	})
}

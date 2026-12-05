// chat_markdown_file_menu.go 渲染文件签悬停出口条、同名候选选单浮层与完整右键上下文菜单（含编辑器打开方式、默认浏览器探测与零吞错反馈）。
package filelink

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func FileKindSVGAndColor(ext string, p theme.Palette) (*ui.SVG, ui.Color) {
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

// applyTooltipLook 给 markdown Preview 浮层套上 Satin 实体卡片外观（p.float + 1px 边框 + 浮层轻影），
// 确保浅/深色下文字对比清晰且不与反色 Tooltip 底色冲突。
func applyTooltipLook(c *ui.Context, tip ui.Element, p theme.Palette) {
	t := c.Theme()
	tip.MaxWidth(t.Space(80)).Padding(6, 10).Radius(p.RBtn).
		Background(p.Float).Border(1, p.LineFloat).TextColor(p.Ink).FontSize(t.FontSize - 1)
	p.ApplyPopoverShadow(tip)
}

func (a *view) openLocalPathChecked(p string) {
	if err := mygo.Shell.OpenPath(p); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

func (a *view) openFilePreviewFromContext(c *ui.Context, target string, line int, fromPopout bool) {
	a.host.OpenFilePreviewAtLine(c, target, line)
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
func (a *view) buildFileRefPreviewTooltip(c *ui.Context, p theme.Palette, dest, cwd string) func(tip ui.Element) {
	return a.buildFileRefPreviewTooltipFor(c, p, dest, cwd, a.ActiveSessionID())
}

func (a *view) buildFileRefPreviewTooltipFor(c *ui.Context, p theme.Palette, dest, cwd, sessionID string) func(tip ui.Element) {
	m := locales.In(c.Locale())
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		shown := markdown.FormatPathWithLine(raw, line, 0)
		hint := m.MdFileHoverMultipleHint(len(cands))
		return func(tip ui.Element) {
			applyTooltipLook(c, tip, p)
			tip.Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, shown).FontSize(12).FontWeight(500).TextColor(p.Ink)
					ui.Text(c, hint).FontSize(11).TextColor(p.InkFaint)
				})
			})
		}
	}
	// 悬停预览处于渲染热路径：必须走快表缓存 resolveWorkspaceFileRefFor 与非阻塞 preferredEditorCached，严禁同步磁盘 I/O。
	ref := a.resolveWorkspaceFileRefFor(cwd, sessionID, dest, c.Services())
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
	return func(tip ui.Element) {
		applyTooltipLook(c, tip, p)
		tip.Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, shown).FontSize(12).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, hint).FontSize(11).TextColor(p.InkFaint)
			})
		})
	}
}

// handleMarkdownLinkClick 处理对话内文件签、同名候选签与外链点击，所有系统调用均检查错误。
func (a *view) handleMarkdownLinkClick(c *ui.Context, dest, cwd string) {
	a.handleMarkdownLinkClickFor(c, dest, cwd, a.ActiveSessionID())
}

func (a *view) handleMarkdownLinkClickFor(c *ui.Context, dest, cwd, sessionID string) {
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		safe := a.filterSafeCandidatePaths(cands)
		if len(safe) == 0 {
			return
		}
		a.CloseTransientPopovers()
		paneID := state.WindowPopoutPaneID(c)
		a.Overlays.FileCandidatesMenu = &state.FileCandidatesMenuState{
			PaneID:     paneID,
			Raw:        raw,
			Line:       line,
			Candidates: safe,
		}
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
		a.openFilePreviewFromContext(c, ref.AbsPath, ref.Line, state.WindowPopout(c) != nil)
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
			c.Services().OpenURL(dest)
		}
	}
}

// buildMarkdownLinkContextMenu 渲染文件签右键菜单（含「所选编辑器打开」「打开方式▸」与复制路径 Toast）及外链动态浏览器名菜单。
func (a *view) buildMarkdownLinkContextMenu(c *ui.Context, m *ui.Menu, dest, cwd string) {
	a.buildMarkdownLinkContextMenuFor(c, m, dest, cwd, a.ActiveSessionID())
}

func (a *view) buildMarkdownLinkContextMenuFor(c *ui.Context, m *ui.Menu, dest, cwd, sessionID string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	if raw, line, cands, ok := DecodeCandidatesLinkDest(dest); ok {
		for _, cand := range a.filterSafeCandidatePaths(cands) {
			target := cand
			label := a.host.PreviewRelPath(target)
			if m.Item(label).Chosen() {
				a.openFilePreviewFromContext(c, target, line, state.WindowPopout(c) != nil)
			}
		}
		m.Separator()
		if m.Item(msgs.MdContextCopyRelPath()).Chosen() {
			svc.WriteClipboard(markdown.FormatPathWithLine(raw, line, 0))
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		m.Separator()
		m.EditItems()
		return
	}
	if ref := a.parseWorkspaceFileRefForSession(cwd, sessionID, dest, true); ref.Ok {
		relText := markdown.FormatPathWithLine(ref.RelPath, ref.Line, ref.EndLine)
		absText := markdown.FormatPathWithLine(ref.AbsPath, ref.Line, ref.EndLine)
		isBundle := IsAppBundlePath(ref.AbsPath)
		if ref.IsDir {
			if !isBundle && m.Item(msgs.MdContextOpen()).Chosen() {
				a.openLocalPathChecked(ref.AbsPath)
			}
		} else {
			if m.Item(msgs.MdContextOpenInFiles()).Chosen() {
				a.openFilePreviewFromContext(c, ref.AbsPath, ref.Line, state.WindowPopout(c) != nil)
			}
			if !isBundle {
				if prefEd, ok := kit.PreferredEditorFor(a.Prefs.PreferredEditor); ok {
					item := m.Item(msgs.MdContextOpenInEditor(prefEd.Name))
					if prefEd.MenuIcon != nil {
						item.Icon(prefEd.MenuIcon)
					}
					if item.Chosen() {
						if err := kit.OpenPathInEditor(prefEd, ref.AbsPath, ref.Line); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					}
				}
				editors := kit.DetectInstalledEditors()
				m.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
					for _, ed := range editors {
						editorChoice := ed
						item := sub.Item(editorChoice.Name)
						if editorChoice.MenuIcon != nil {
							item.Icon(editorChoice.MenuIcon)
						}
						if item.Chosen() {
							if err := kit.OpenPathInEditor(editorChoice, ref.AbsPath, ref.Line); err != nil {
								a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						}
					}
					if len(editors) > 0 {
						sub.Separator()
					}
					if sub.Item(msgs.MdContextOpenDefault()).Chosen() {
						a.openLocalPathChecked(ref.AbsPath)
					}
				})
			}
		}
		if m.Item(msgs.SettingsRevealInFinder()).Chosen() {
			mygo.Shell.ShowItemInFolder(ref.AbsPath)
		}
		m.Separator()
		if m.Item(msgs.MdContextCopyRelPath()).Chosen() {
			svc.WriteClipboard(relText)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		if m.Item(msgs.MdContextCopyAbsPath()).Chosen() {
			svc.WriteClipboard(absText)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		m.Separator()
		m.EditItems()
		return
	}
	if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
		browserLabel := msgs.MdContextOpenBrowser()
		if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
			browserLabel = msgs.MdContextOpenInBrowserName(bn)
		}
		if m.Item(browserLabel).Chosen() {
			svc.OpenURL(dest)
		}
		if m.Item(msgs.MdContextCopyLink()).Chosen() {
			svc.WriteClipboard(dest)
			a.PushToast(ui.Toast{Title: msgs.MdContextCopiedLinkToast(), Type: "success"})
		}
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
func (a *view) buildFileCandidatesPopover(c *ui.Context, p theme.Palette) {
	st := a.Overlays.FileCandidatesMenu
	if st == nil || len(st.Candidates) == 0 {
		return
	}
	m := locales.In(c.Locale())
	winW, winH := c.Size()
	cardW := min(float32(460), max(float32(280), winW-40))
	listMaxH := min(float32(320), max(float32(140), winH-200))
	scrimAlpha := kit.LerpFloat32(0.22, 0.38, p.DarkMix)

	ui.Overlay(c, func() {
		backdrop := p.Motion(
			ui.Box(c.Key("fcand-backdrop")).Absolute().Fill().Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		backdropPressed := backdrop.Pressed()
		card := ui.Column(c.Key("fcand-card")).Absolute().Left((winW-cardW)/2).Top(max(float32(64), winH*0.20)).
			Width(cardW).Radius(p.RDialog).Background(p.Float).Border(1, p.LineFloat).Padding(12).Gap(6).
			Modal().Role(ui.RoleDialog).Label(m.MdFileCandidatesTitle())
		p.Motion(card, motion.Dialog())
		p.CacheLayer(card)
		kit.ApplyDialogShadow(card, p)

		if backdropPressed || card.OverlayShortcut(0, ui.KeyEscape) {
			a.Overlays.FileCandidatesMenu = nil
		}
		card.Children(func() {
			ui.Text(c, m.MdFileCandidatesTitle()).FontSize(13.5).FontWeight(600).TextColor(p.Ink)
			ui.Text(c, markdown.FormatPathWithLine(st.Raw, st.Line, 0)).FontSize(12).TextColor(p.InkFaint)
			layout.NativeScroll(c, p, "fcand-scroll", nil, layout.NativeScrollOptions{
				MaxHeight:   listMaxH,
				Reduced:     a.ReduceMotion(c),
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column(c).FillWidth().Gap(2).Padding(4, 0, 0, 0).Children(func() {
					for _, cand := range st.Candidates {
						target := cand
						rel := a.host.PreviewRelPath(target)
						btn := ui.ButtonBase(c.Key("fcand-item-"+target)).FillWidth().Height(30).Padding(0, 8).
							Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(rel)
						if btn.Hovered() {
							btn.Background(p.CardHover)
						}
						p.Hover(btn).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ic, col := FileKindSVGAndColor(filepath.Ext(target), p)
								ui.Icon(c, ic).Size(13.5, 13.5).TextColor(col).Shrink(0)
								ui.Text(c, rel).FontSize(12.5).TextColor(p.Ink).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
							})
						})
						btn.OnClick(func() {
							line := st.Line
							fromPopout := state.WindowPopout(c) != nil || a.IsPopoutPaneID(st.PaneID)
							a.Overlays.FileCandidatesMenu = nil
							a.openFilePreviewFromContext(c, target, line, fromPopout)
						})
					}
				})
			})
		})
	})
}

// chat_markdown_file_menu.go 渲染文件签悬停出口条、同名候选选单浮层与完整右键上下文菜单（含编辑器打开方式、默认浏览器探测与零吞错反馈）。
package app

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/ui/theme"
	"plume/internal/workspace"
)

type fileCandidatesMenuState struct {
	raw        string
	line       int
	candidates []string
}

func fileKindSVGAndColor(ext string, p palette) (*ui.SVG, ui.Color) {
	lower := strings.ToLower(ext)
	col := theme.FileExtColor(lower, p.core)
	switch lower {
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".py", ".rs", ".css", ".scss", ".less", ".html", ".htm", ".xml":
		return iconFileCode, col
	case ".json", ".jsonc", ".yaml", ".yml", ".toml":
		return iconFileJson, col
	case ".sh", ".bash", ".zsh":
		return iconTerminal, col
	case ".md", ".mdx", ".txt":
		return iconFileText, col
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return iconImage, col
	default:
		return iconFile, col
	}
}

// applyTooltipLook 给 markdown Preview 浮层套上 Satin 实体卡片外观（p.float + 1px 边框 + 浮层轻影），
// 确保浅/深色下文字对比清晰且不与反色 Tooltip 底色冲突。
func applyTooltipLook(c *ui.Context, tip ui.Element, p palette) {
	t := c.Theme()
	tip.MaxWidth(t.Space(80)).Padding(6, 10).Radius(p.rBtn).
		Background(p.float).Border(1, p.lineFloat).TextColor(p.ink).FontSize(t.FontSize - 1)
	p.core.ApplyPopoverShadow(tip)
}

func (a *app) openLocalPathChecked(p string) {
	if err := mygo.Shell.OpenPath(p); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
	}
}

// buildFileRefPreviewTooltip 渲染文件签悬停出口条：展示完整相对路径（含行号）与直达操作提示。
func (a *app) buildFileRefPreviewTooltip(c *ui.Context, p palette, dest, cwd string) func(tip ui.Element) {
	m := locales.In(c.Locale())
	if raw, line, cands, ok := decodeCandidatesLinkDest(dest); ok {
		shown := markdown.FormatPathWithLine(raw, line, 0)
		hint := m.MdFileHoverMultipleHint(len(cands))
		return func(tip ui.Element) {
			applyTooltipLook(c, tip, p)
			tip.Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, shown).FontSize(12).FontWeight(500).TextColor(p.ink)
					ui.Text(c, hint).FontSize(11).TextColor(p.inkFaint)
				})
			})
		}
	}
	// 悬停预览处于渲染热路径：必须走快表缓存 resolveWorkspaceFileRef 与非阻塞 preferredEditorCached，严禁同步磁盘 I/O。
	ref := a.resolveWorkspaceFileRef(cwd, dest, c.Services())
	if !ref.ok {
		return nil
	}
	shown := markdownFileRefTooltip(ref)
	if shown == "" {
		shown = markdown.FormatPathWithLine(ref.relPath, ref.line, ref.endLine)
	}
	hint := m.MdFileHoverOpenHint()
	if ref.isDir || strings.TrimSpace(a.prefs.PreferredEditor) == preferredEditorReveal {
		hint = preferredEditorRevealLabel(m)
	} else if ed, ok := a.preferredEditorCached(); ok {
		hint = hint + " · " + ed.Name
	}
	return func(tip ui.Element) {
		applyTooltipLook(c, tip, p)
		tip.Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, shown).FontSize(12).FontWeight(500).TextColor(p.ink)
				ui.Text(c, hint).FontSize(11).TextColor(p.inkFaint)
			})
		})
	}
}

// handleMarkdownLinkClick 处理对话内文件签、同名候选签与外链点击，所有系统调用均检查错误。
func (a *app) handleMarkdownLinkClick(c *ui.Context, dest, cwd string) {
	if raw, line, cands, ok := decodeCandidatesLinkDest(dest); ok {
		safe := a.filterSafeCandidatePaths(cands)
		if len(safe) == 0 {
			return
		}
		a.closeTransientPopovers()
		a.fileCandidatesMenu = &fileCandidatesMenuState{
			raw:        raw,
			line:       line,
			candidates: safe,
		}
		return
	}
	if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
		if isAppBundlePath(ref.absPath) {
			mygo.Shell.ShowItemInFolder(ref.absPath)
			return
		}
		if ref.isDir {
			a.openLocalPathChecked(ref.absPath)
			return
		}
		a.openFilePreviewAtLine(c, ref.absPath, ref.line)
		return
	}
	if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
		c.Services().OpenURL(dest)
	}
}

// buildMarkdownLinkContextMenu 渲染文件签右键菜单（含「所选编辑器打开」「打开方式▸」与复制路径 Toast）及外链动态浏览器名菜单。
func (a *app) buildMarkdownLinkContextMenu(c *ui.Context, m *ui.Menu, dest, cwd string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	if raw, line, cands, ok := decodeCandidatesLinkDest(dest); ok {
		for _, cand := range a.filterSafeCandidatePaths(cands) {
			target := cand
			label := a.previewRelPath(target)
			if m.Item(label).Chosen() {
				a.openFilePreviewAtLine(c, target, line)
			}
		}
		m.Separator()
		if m.Item(msgs.MdContextCopyRelPath()).Chosen() {
			svc.WriteClipboard(markdown.FormatPathWithLine(raw, line, 0))
			a.pushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		m.Separator()
		m.EditItems()
		return
	}
	if ref := a.parseWorkspaceFileRef(cwd, dest); ref.ok {
		relText := markdown.FormatPathWithLine(ref.relPath, ref.line, ref.endLine)
		absText := markdown.FormatPathWithLine(ref.absPath, ref.line, ref.endLine)
		isBundle := isAppBundlePath(ref.absPath)
		if ref.isDir {
			if !isBundle && m.Item(msgs.MdContextOpen()).Chosen() {
				a.openLocalPathChecked(ref.absPath)
			}
		} else {
			if m.Item(msgs.MdContextOpenInFiles()).Chosen() {
				a.openFilePreviewAtLine(c, ref.absPath, ref.line)
			}
			if !isBundle {
				if prefEd, ok := a.preferredEditor(); ok {
					item := m.Item(msgs.MdContextOpenInEditor(prefEd.Name))
					if prefEd.MenuIcon != nil {
						item.Icon(prefEd.MenuIcon)
					}
					if item.Chosen() {
						if err := openPathInEditor(prefEd, ref.absPath, ref.line); err != nil {
							a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					}
				}
				editors := detectInstalledEditors()
				m.Submenu(msgs.MdContextOpenWith(), func(sub *ui.Menu) {
					for _, ed := range editors {
						editorChoice := ed
						item := sub.Item(editorChoice.Name)
						if editorChoice.MenuIcon != nil {
							item.Icon(editorChoice.MenuIcon)
						}
						if item.Chosen() {
							if err := openPathInEditor(editorChoice, ref.absPath, ref.line); err != nil {
								a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
							}
						}
					}
					if len(editors) > 0 {
						sub.Separator()
					}
					if sub.Item(msgs.MdContextOpenDefault()).Chosen() {
						a.openLocalPathChecked(ref.absPath)
					}
				})
			}
		}
		if m.Item(msgs.SettingsRevealInFinder()).Chosen() {
			mygo.Shell.ShowItemInFolder(ref.absPath)
		}
		m.Separator()
		if m.Item(msgs.MdContextCopyRelPath()).Chosen() {
			svc.WriteClipboard(relText)
			a.pushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		if m.Item(msgs.MdContextCopyAbsPath()).Chosen() {
			svc.WriteClipboard(absText)
			a.pushToast(ui.Toast{Title: msgs.MdContextCopiedPathToast(), Type: "success"})
		}
		m.Separator()
		m.EditItems()
		return
	}
	if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
		browserLabel := msgs.MdContextOpenBrowser()
		if bn := detectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
			browserLabel = msgs.MdContextOpenInBrowserName(bn)
		}
		if m.Item(browserLabel).Chosen() {
			svc.OpenURL(dest)
		}
		if m.Item(msgs.MdContextCopyLink()).Chosen() {
			svc.WriteClipboard(dest)
			a.pushToast(ui.Toast{Title: msgs.MdContextCopiedLinkToast(), Type: "success"})
		}
		m.Separator()
	}
	m.EditItems()
}

func (a *app) filterSafeCandidatePaths(cands []string) []string {
	out := make([]string, 0, len(cands))
	for _, cand := range cands {
		canon := workspace.Canonical(cand)
		if workspace.IsSecretPath(canon) || workspace.IsDataDirPath(a.dataDir, canon) {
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
func (a *app) buildFileCandidatesPopover(c *ui.Context, p palette) {
	st := a.fileCandidatesMenu
	if st == nil || len(st.candidates) == 0 {
		return
	}
	m := locales.In(c.Locale())
	winW, winH := c.Size()
	cardW := min(float32(460), max(float32(280), winW-40))
	listMaxH := min(float32(320), max(float32(140), winH-200))
	scrimAlpha := lerpFloat32(0.22, 0.38, p.darkMix)

	ui.Overlay(c, func() {
		backdrop := p.motion(
			ui.Box(c.Key("fcand-backdrop")).Absolute().Fill().Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)
		backdropPressed := backdrop.Pressed()
		card := ui.Column(c.Key("fcand-card")).Absolute().Left((winW-cardW)/2).Top(max(float32(64), winH*0.20)).
			Width(cardW).Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Padding(12).Gap(6).
			Modal().Role(ui.RoleDialog).Label(m.MdFileCandidatesTitle())
		p.motion(card, motion.Dialog())
		p.cacheLayer(card)
		a.applyDialogShadow(card, p)

		if backdropPressed || card.OverlayShortcut(0, ui.KeyEscape) {
			a.fileCandidatesMenu = nil
		}
		card.Children(func() {
			ui.Text(c, m.MdFileCandidatesTitle()).FontSize(13.5).FontWeight(600).TextColor(p.ink)
			ui.Text(c, markdown.FormatPathWithLine(st.raw, st.line, 0)).FontSize(12).TextColor(p.inkFaint)
			ui.Scroll(c.Key("fcand-scroll")).FillWidth().MaxHeight(listMaxH).Children(func() {
				ui.Column(c).FillWidth().Gap(2).Padding(4, 0, 0, 0).Children(func() {
					for _, cand := range st.candidates {
						target := cand
						rel := a.previewRelPath(target)
						btn := ui.ButtonBase(c.Key("fcand-item-"+target)).FillWidth().Height(30).Padding(0, 8).
							Radius(p.rSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(rel)
						if btn.Hovered() {
							btn.Background(p.cardHover)
						}
						p.hover(btn).Children(func() {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ic, col := fileKindSVGAndColor(filepath.Ext(target), p)
								ui.Icon(c, ic).Size(13.5, 13.5).TextColor(col).Shrink(0)
								ui.Text(c, rel).FontSize(12.5).TextColor(p.ink).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
							})
						})
						btn.OnClick(func() {
							line := st.line
							a.fileCandidatesMenu = nil
							a.openFilePreviewAtLine(c, target, line)
						})
					}
				})
			})
		})
	})
}

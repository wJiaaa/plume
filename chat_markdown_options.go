// chat_markdown_options.go 装配本地 Markdown 渲染选项并解析渲染可折叠 HTML <details> 卡片。
package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/ui/theme"
)

// isAppBundlePath 识别 macOS 应用包或可执行脚本包，避免通过普通目录/链接点击直接启动外部程序。
func isAppBundlePath(p string) bool {
	switch strings.ToLower(filepath.Ext(strings.TrimRight(p, `/\`))) {
	case ".app", ".pkg", ".dmg", ".command", ".workflow", ".prefpane", ".action":
		return true
	default:
		return false
	}
}

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, cwd string, msgID int) {
	allowFuzzy, fuzzyWait := a.fuzzyFileRefWindow(msgID, c.Now())
	fuzzyWakeScheduled := false
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.FileActionBar = func(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
		return markdownFileActionBar(c, link, actions, start, lineH, p, a.reduceMotion(c))
	}
	opts.StripEmoji = opts == &a.md || opts == &a.thinkingMD
	anim := hoverFadeAnimation(a.reduceMotion(c))
	opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
		return p.animateColor(el, key, target, anim)
	}
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, msgID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !isPlausibleFileCode(code) {
			return "", false
		}
		if ref := a.resolveWorkspaceFileRef(cwd, code, svc); ref.ok {
			return encodeWorkspaceFileQuery(code), true
		}
		// 工作区外本机绝对路径（含 ~/）通过随机 Nonce 令牌安全放行，严禁直接注入裸路径。
		pathPart, line, endLine := splitFilePathAndLine(strings.TrimSpace(code))
		if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
			if extRef := a.resolveAbsoluteLocalFileRef(pathPart, line, endLine); extRef.ok {
				return encodeLocalFileLinkDest(extRef), true
			}
		}
		if !allowFuzzy && !fuzzyWakeScheduled && fuzzyWait > 0 {
			fuzzyWakeScheduled = true
			c.After(fuzzyWait)
		}
		return "", false
	}
	opts.LinkIconRevision = markdownWorkspaceIndexes.revision.Load()
	opts.ResolveRevision = a.workspaceResolveRevision()
	opts.ResolveScope = cwd
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		var ic *ui.SVG
		var col ui.Color
		if _, _, cands, ok := decodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
			ic, col = fileKindSVGAndColor(filepath.Ext(cands[0]), p)
		} else {
			ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
			if !ref.ok {
				return markdown.InlineObject{}, false
			}
			iconPath := ref.absPath
			if iconPath == "" {
				iconPath, _, _ = splitFilePathAndLine(ref.written)
			}
			ic, col = fileKindSVGAndColor(filepath.Ext(iconPath), p)
			if ref.isDir {
				ic, col = iconFolder, theme.FolderIconColor(p.darkMix)
			}
		}
		iconDim := max(float32(11), size*0.92)
		return markdown.InlineObject{
			Width:  iconDim + 3,
			Height: iconDim * 0.84,
			Depth:  iconDim * 0.16,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				box := ui.Rect{
					X: r.X,
					Y: r.Y + (r.H-iconDim)/2,
					W: iconDim,
					H: iconDim,
				}
				painter.Icon(ic, box, col)
			},
		}, true
	}
	opts.FileLink = func(c *ui.Context, dest, label string) (markdown.FileLink, bool) {
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			return markdown.FileLink{}, false
		}
		caption, line := markdownFileLinkCaption(ref, label)
		file := markdown.FileLink{Label: caption, Line: line, Tooltip: markdownFileRefTooltip(ref)}
		if len(ref.choices) > 1 {
			file.Choices = make([]markdown.FileLinkChoice, 0, len(ref.choices))
			for _, choice := range ref.choices {
				choice := choice
				file.Choices = append(file.Choices, markdown.FileLinkChoice{
					Label:   markdownChoiceLabel(ref, choice),
					OnClick: func() { a.openMarkdownFile(c, ref.withChoice(choice)) },
				})
			}
			return file, true
		}
		file.OnClick = func() { a.openMarkdownFile(c, ref) }
		if isAppBundlePath(ref.absPath) {
			file.Actions = []markdown.FileLinkAction{
				{Label: msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
			}
		} else {
			file.Actions = []markdown.FileLinkAction{
				{Label: msgs.MdContextOpenDefault(), Icon: iconExternalLink, OnClick: func() { a.openMarkdownPathDefault(ref.absPath) }},
				{Label: msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
			}
		}
		return file, true
	}
	opts.OnLink = func(dest string) {
		if _, _, _, ok := decodeCandidatesLinkDest(dest); ok {
			a.handleMarkdownLinkClick(c, dest, cwd)
			return
		}
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			// 点击为低频交互：若后台工作区索引尚未扫完，回落到同步安全路径校验，避免点击落空。
			ref = a.parseWorkspaceFileRefFor(cwd, dest, false)
		}
		if ref.ok {
			if len(ref.choices) > 1 {
				cands := make([]string, 0, len(ref.choices))
				for _, ch := range ref.choices {
					cands = append(cands, ch.absPath)
				}
				if safe := a.filterSafeCandidatePaths(cands); len(safe) > 0 {
					a.closeTransientPopovers()
					a.fileCandidatesMenu = &fileCandidatesMenuState{
						raw:        ref.written,
						line:       ref.line,
						candidates: safe,
					}
					return
				}
				a.pushToast(ui.Toast{Title: fmt.Sprintf("%s（%d）", msgs.MdContextOpenInFiles(), len(ref.choices)), Type: "warning"})
				return
			}
			a.openMarkdownFile(c, ref)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			svc.OpenURL(dest)
		}
	}
	opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
		if tipFn := a.buildFileRefPreviewTooltip(c, p, dest, cwd); tipFn != nil {
			return tipFn
		}
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			return nil
		}
		shown := markdownFileRefTooltip(ref)
		return func(tip ui.Element) {
			applyTooltipLook(c, tip, p)
			tip.Children(func() { ui.Text(c, shown).FontSize(12).TextColor(p.ink) })
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if _, _, _, ok := decodeCandidatesLinkDest(dest); ok {
			a.buildMarkdownLinkContextMenu(c, m, dest, cwd)
			return
		}
		ref := a.resolveWorkspaceFileRef(cwd, dest, svc)
		if !ref.ok {
			ref = a.parseWorkspaceFileRefFor(cwd, dest, false)
		}
		if ref.ok {
			a.buildMarkdownFileMenu(c, m, ref, msgs, svc)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := msgs.MdContextOpenBrowser()
			if name := markdownDefaultAppName(dest, svc); name != "" {
				browserLabel = msgs.MdContextOpenInBrowserName(name)
			} else if bn := detectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = msgs.MdContextOpenInBrowserName(bn)
			}
			if m.Item(browserLabel).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(svc, dest, msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}
	opts.ImageScope = ""
	// 统一复用加固后的 markdown.FileImages：禁止绝对路径/file://穿越与越界软链，且受常规文件与 20 MiB 上限保护。
	if cwd != "" {
		opts.ImageScope = filepath.Clean(cwd)
		opts.LoadImage = markdown.FileImages(cwd)
		opts.OpenImage = func(info markdown.ImageInfo) {
			title := info.Alt
			if title == "" {
				title = info.Title
			}
			a.openMarkdownImageLightbox(cwd, msgID, info.URL, title)
		}
		opts.OnImageClick = func(dest, alt string) {
			a.openMarkdownImageLightbox(cwd, msgID, dest, alt)
		}
	} else {
		opts.LoadImage = nil
		opts.OpenImage = nil
		opts.OnImageClick = nil
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, msgID)
			return true
		case parser.HTMLBlock:
			if a.buildMarkdownDetails(c, d, i, opts, p, msgID) {
				return true
			}
			return a.buildMarkdownHTMLContainer(c, d, i, opts)
		default:
			return false
		}
	}
}

// configureDocumentMarkdownOptions 专供文件面板 Markdown 预览使用：保留代码块、表格、折叠块与相对图片，
// 但刻意不注册 CodeLink / LinkIcon / FileLink（避免把对话行内代码文件签画进普通 Markdown 文件里）。
func (a *app) configureDocumentMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, docDir string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.StripEmoji = false
	opts.FileActionBar = nil
	opts.FileLink = nil
	opts.CodeLink = nil
	opts.LinkIcon = nil
	opts.Preview = nil
	anim := hoverFadeAnimation(a.reduceMotion(c))
	opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
		return p.animateColor(el, key, target, anim)
	}
	opts.CodeBlock = func(c *ui.Context, b *markdown.CodeBlockView) {
		a.buildCodeBlock(c, b, p, 0)
	}
	opts.OnLink = func(dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			svc.OpenURL(dest)
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := msgs.MdContextOpenBrowser()
			if name := markdownDefaultAppName(dest, svc); name != "" {
				browserLabel = msgs.MdContextOpenInBrowserName(name)
			} else if bn := detectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = msgs.MdContextOpenInBrowserName(bn)
			}
			if m.Item(browserLabel).Chosen() {
				svc.OpenURL(dest)
			}
			if m.Item(msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(svc, dest, msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}
	opts.ImageScope = ""
	if docDir != "" {
		opts.ImageScope = filepath.Clean(docDir)
		opts.LoadImage = markdown.FileImages(docDir)
		opts.OpenImage = func(info markdown.ImageInfo) {
			resolved, err := markdown.FileImagePath(docDir, info.URL)
			if err != nil {
				return
			}
			title := info.Title
			if title == "" {
				title = info.Alt
			}
			a.openSingleMarkdownImageLightbox(docDir, resolved, title)
		}
		opts.OnImageClick = func(dest, alt string) {
			resolved, err := markdown.FileImagePath(docDir, dest)
			if err != nil {
				return
			}
			a.openSingleMarkdownImageLightbox(docDir, resolved, alt)
		}
	} else {
		opts.LoadImage = nil
		opts.OpenImage = nil
		opts.OnImageClick = nil
	}
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, 0)
			return true
		case parser.HTMLBlock:
			if a.buildMarkdownDetails(c, d, i, opts, p, 0) {
				return true
			}
			return a.buildMarkdownHTMLContainer(c, d, i, opts)
		default:
			return false
		}
	}
}

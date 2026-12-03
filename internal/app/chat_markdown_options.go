// chat_markdown_options.go 装配本地 Markdown 渲染选项并解析渲染可折叠 HTML <details> 卡片。
package app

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

// mdOptionBinding 复用挂载在固定 markdown.Options 上的回调闭包，
// 避免每帧每条消息重复分配 10 个堆闭包及逃逸 1.2KB 的 palette 值。
type mdOptionBinding struct {
	bound        bool
	p            palette
	cwd          string
	msgID        int
	msgs         locales.Messages
	svc          ui.Services
	opts         *markdown.Options
	openImageFn  func(markdown.ImageInfo)
	loadImageDir string
	loadImageFn  func(url string) (ui.ImageSource, error)
}

func (a *app) mdBindingFor(opts *markdown.Options) *mdOptionBinding {
	switch opts {
	case &a.md:
		return &a.mdBind
	case &a.bubbleMD:
		return &a.bubbleMDBind
	case &a.thinkingMD:
		return &a.thinkingMDBind
	default:
		return &mdOptionBinding{}
	}
}

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *app) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p palette, cwd string, msgID int) {
	b := a.mdBindingFor(opts)
	b.p = p
	b.cwd = cwd
	b.msgID = msgID
	b.msgs = locales.In(c.Locale())
	b.svc = c.Services()
	b.opts = opts

	opts.StripEmoji = opts == &a.md || opts == &a.thinkingMD
	opts.LinkIconRevision = markdownWorkspaceIndexes.revision.Load()
	opts.ResolveRevision = a.workspaceResolveRevision()
	opts.ResolveScope = cwd
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)

	if !b.bound {
		b.bound = true
		anim := hoverFadeAnimation()
		opts.FileActionBar = func(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
			return markdownFileActionBar(c, link, actions, start, lineH, b.p, a.reduceMotion(c))
		}
		opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
			return b.p.animateColor(el, key, target, anim)
		}
		opts.CodeBlock = func(c *ui.Context, cb *markdown.CodeBlockView) {
			a.buildCodeBlock(c, cb, b.p, b.msgID)
		}
		opts.CodeLink = func(code string) (string, bool) {
			if !markdown.IsPlausibleFileCode(code) {
				return "", false
			}
			if ref := a.resolveWorkspaceFileRef(b.cwd, code, b.svc); ref.ok {
				return encodeWorkspaceFileQuery(code), true
			}
			// 工作区外本机绝对路径（含 ~/）复用与当前会话一致的 touched 维度，避免与工作区解析交替清空 fileRefCache。
			pathPart, line, endLine := markdown.SplitFilePathAndLine(strings.TrimSpace(code))
			if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
				cacheKey := "ext:" + code
				rev := markdownWorkspaceIndexes.revision.Load()
				touched := 0
				if view := a.currentView(); view != nil {
					touched = len(view.touchedFiles)
				}
				if cached, ok := a.fileRefCache.lookup(b.cwd, rev, a.currentID, touched, cacheKey); ok {
					if cached.ok {
						return encodeLocalFileLinkDest(cached), true
					}
					return "", false
				}
				extRef := a.resolveAbsoluteLocalFileRef(pathPart, line, endLine)
				a.fileRefCache.store(b.cwd, rev, a.currentID, touched, cacheKey, extRef)
				if extRef.ok {
					return encodeLocalFileLinkDest(extRef), true
				}
			}
			return "", false
		}
		opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			var ic *ui.SVG
			var col ui.Color
			if _, _, cands, ok := decodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
				ic, col = fileKindSVGAndColor(filepath.Ext(cands[0]), b.p)
			} else {
				ref := a.resolveWorkspaceFileRef(b.cwd, dest, b.svc)
				if !ref.ok {
					return markdown.InlineObject{}, false
				}
				iconPath := ref.absPath
				if iconPath == "" {
					iconPath, _, _ = markdown.SplitFilePathAndLine(ref.written)
				}
				ic, col = fileKindSVGAndColor(filepath.Ext(iconPath), b.p)
				if ref.isDir {
					ic, col = iconFolder, theme.FolderIconColor(b.p.darkMix)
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
			ref := a.resolveWorkspaceFileRef(b.cwd, dest, b.svc)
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
					{Label: b.msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
				}
			} else {
				file.Actions = []markdown.FileLinkAction{
					{Label: b.msgs.MdContextOpenDefault(), Icon: iconExternalLink, OnClick: func() { a.openMarkdownPathDefault(ref.absPath) }},
					{Label: b.msgs.SettingsRevealInFinder(), Icon: iconCornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.absPath) }},
				}
			}
			return file, true
		}
		opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
			return a.buildFileRefPreviewTooltip(c, b.p, dest, b.cwd)
		}
		b.openImageFn = func(info markdown.ImageInfo) {
			title := info.Alt
			if title == "" {
				title = info.Title
			}
			a.openMarkdownImageLightbox(b.cwd, b.msgID, info.URL, title)
		}
		opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
			switch d.Block(i).Kind {
			case parser.Table:
				a.buildMarkdownTable(c, d, i, b.p, b.msgID, b.cwd, b.opts.ImageRevision())
				return true
			case parser.HTMLBlock:
				if a.buildMarkdownDetails(c, d, i, b.opts, b.p, b.msgID) {
					return true
				}
				return a.buildMarkdownHTMLContainer(c, d, i, b.opts)
			default:
				return false
			}
		}
	}

	// OnLink 与 LinkMenu 需要当前帧的 *ui.Context，不在结构体中持久化它以符合 MyGo 生命周期约束（且不捕获 palette）。
	opts.OnLink = func(dest string) {
		if _, _, _, ok := decodeCandidatesLinkDest(dest); ok {
			a.handleMarkdownLinkClick(c, dest, b.cwd)
			return
		}
		ref := a.resolveWorkspaceFileRef(b.cwd, dest, b.svc)
		if !ref.ok {
			// 点击为低频交互：若后台工作区索引尚未扫完，回落到同步安全路径校验，避免点击落空。
			ref = a.parseWorkspaceFileRefFor(b.cwd, dest, false)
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
				a.pushToast(ui.Toast{Title: fmt.Sprintf("%s（%d）", b.msgs.MdContextOpenInFiles(), len(ref.choices)), Type: "warning"})
				return
			}
			a.openMarkdownFile(c, ref)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			b.svc.OpenURL(dest)
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if _, _, _, ok := decodeCandidatesLinkDest(dest); ok {
			a.buildMarkdownLinkContextMenu(c, m, dest, b.cwd)
			return
		}
		ref := a.resolveWorkspaceFileRef(b.cwd, dest, b.svc)
		if !ref.ok {
			ref = a.parseWorkspaceFileRefFor(b.cwd, dest, false)
		}
		if ref.ok {
			a.buildMarkdownFileMenu(c, m, ref, b.msgs, b.svc)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := b.msgs.MdContextOpenBrowser()
			if name := markdownDefaultAppName(dest, b.svc); name != "" {
				browserLabel = b.msgs.MdContextOpenInBrowserName(name)
			} else if bn := detectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = b.msgs.MdContextOpenInBrowserName(bn)
			}
			if m.Item(browserLabel).Chosen() {
				b.svc.OpenURL(dest)
			}
			if m.Item(b.msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(b.svc, dest, b.msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}

	opts.ImageScope = ""
	// 统一复用加固后的 markdown.FileImages：禁止绝对路径/file://穿越与越界软链，且受常规文件与 20 MiB 上限保护。
	if cwd != "" {
		if b.loadImageFn == nil || b.loadImageDir != cwd {
			b.loadImageDir = cwd
			b.loadImageFn = markdown.FileImages(cwd)
		}
		opts.ImageScope = filepath.Clean(cwd)
		opts.LoadImage = b.loadImageFn
		opts.OpenImage = b.openImageFn
		opts.OnImageClick = nil
	} else {
		opts.LoadImage = nil
		opts.OpenImage = nil
		opts.OnImageClick = nil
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
	anim := hoverFadeAnimation()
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
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)
	opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(c, d, i, p, 0, docDir, opts.ImageRevision())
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

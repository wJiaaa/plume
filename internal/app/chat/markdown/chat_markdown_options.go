// chat_markdown_options.go 装配本地 Markdown 渲染选项并解析渲染可折叠 HTML <details> 卡片。
package markdown

import (
	"fmt"
	"path/filepath"
	"plume/internal/app/state/kit"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) mdBindingFor(opts *markdown.Options) *state.MdOptionBinding {
	switch opts {
	case &a.Md:
		return &a.MdBind
	case &a.BubbleMD:
		return &a.BubbleMDBind
	case &a.ThinkingMD:
		return &a.ThinkingMDBind
	default:
		return &state.MdOptionBinding{}
	}
}

// configureMarkdownOptions 为回复/气泡 Markdown 接通文件芯片、内嵌图片、右键菜单、悬停预览与极简表格钩子。
func (a *view) configureMarkdownOptions(c *ui.Context, opts *markdown.Options, p theme.Palette, cwd string, msgID int) {
	b := a.mdBindingFor(opts)
	b.P = p
	b.Cwd = cwd
	b.MsgID = msgID
	b.Msgs = locales.In(c.Locale())
	b.Svc = c.Services()
	b.Opts = opts

	opts.StripEmoji = opts == &a.Md || opts == &a.ThinkingMD
	opts.LinkIconRevision = filelink.MarkdownWorkspaceIndexes.Revision.Load()
	opts.ResolveRevision = filelink.WorkspaceResolveRevision(a.App)
	opts.ResolveScope = cwd
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)

	if !b.Bound {
		b.Bound = true
		anim := anim.HoverFadeAnimation()
		opts.FileActionBar = func(c *ui.Context, link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
			return filelink.MarkdownFileActionBar(c, link, actions, start, lineH, b.P, a.ReduceMotion(c))
		}
		opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
			return b.P.AnimateColor(el, key, target, anim)
		}
		isReplyBody := opts == &a.Md
		opts.CodeBlock = func(c *ui.Context, cb *markdown.CodeBlockView) {
			// 仅顶层助手主正文允许渲染 ```choices 交互选择卡，思考过程块（&a.ThinkingMD）按普通代码块展示防幽灵卡与键碰撞。
			blockMsgID := 0
			if isReplyBody {
				blockMsgID = b.MsgID
			}
			a.buildCodeBlock(c, cb, b.P, blockMsgID)
		}
		opts.CodeLink = func(code string) (string, bool) {
			if !markdown.IsPlausibleFileCode(code) {
				return "", false
			}
			if ref := filelink.ResolveWorkspaceFileRef(a.App, b.Cwd, code, b.Svc); ref.Ok {
				return filelink.EncodeWorkspaceFileQuery(code), true
			}
			// 工作区外本机绝对路径（含 ~/）复用与当前会话一致的 touched 维度，避免与工作区解析交替清空 fileRefCache。
			pathPart, line, endLine := markdown.SplitFilePathAndLine(strings.TrimSpace(code))
			if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
				cacheKey := "ext:" + code
				rev := filelink.MarkdownWorkspaceIndexes.Revision.Load()
				touched := 0
				if view := a.CurrentView(); view != nil {
					touched = len(view.TouchedFiles)
				}
				if cached, ok := a.FileRefCache.Lookup(b.Cwd, rev, a.CurrentID, touched, cacheKey); ok {
					if cached.Ok {
						return filelink.EncodeLocalFileLinkDest(cached), true
					}
					return "", false
				}
				extRef := filelink.ResolveAbsoluteLocalFileRef(a.App, pathPart, line, endLine)
				a.FileRefCache.Store(b.Cwd, rev, a.CurrentID, touched, cacheKey, extRef)
				if extRef.Ok {
					return filelink.EncodeLocalFileLinkDest(extRef), true
				}
			}
			return "", false
		}
		opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			var ic *ui.SVG
			var col ui.Color
			if _, _, cands, ok := filelink.DecodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
				ic, col = filelink.FileKindSVGAndColor(filepath.Ext(cands[0]), b.P)
			} else {
				ref := filelink.ResolveWorkspaceFileRef(a.App, b.Cwd, dest, b.Svc)
				if !ref.Ok {
					return markdown.InlineObject{}, false
				}
				iconPath := ref.AbsPath
				if iconPath == "" {
					iconPath, _, _ = markdown.SplitFilePathAndLine(ref.Written)
				}
				ic, col = filelink.FileKindSVGAndColor(filepath.Ext(iconPath), b.P)
				if ref.IsDir {
					ic, col = icons.Folder, theme.FolderIconColor(b.P.DarkMix)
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
			ref := filelink.ResolveWorkspaceFileRef(a.App, b.Cwd, dest, b.Svc)
			if !ref.Ok {
				return markdown.FileLink{}, false
			}
			caption, line := filelink.MarkdownFileLinkCaption(ref, label)
			file := markdown.FileLink{Label: caption, Line: line, Tooltip: filelink.MarkdownFileRefTooltip(ref)}
			if len(ref.Choices) > 1 {
				file.Choices = make([]markdown.FileLinkChoice, 0, len(ref.Choices))
				for _, choice := range ref.Choices {
					choice := choice
					file.Choices = append(file.Choices, markdown.FileLinkChoice{
						Label:   markdownChoiceLabel(ref, choice),
						OnClick: func() { a.openMarkdownFile(c, ref.WithChoice(choice)) },
					})
				}
				return file, true
			}
			file.OnClick = func() { a.openMarkdownFile(c, ref) }
			if filelink.IsAppBundlePath(ref.AbsPath) {
				file.Actions = []markdown.FileLinkAction{
					{Label: b.Msgs.SettingsRevealInFinder(), Icon: icons.CornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.AbsPath) }},
				}
			} else {
				file.Actions = []markdown.FileLinkAction{
					{Label: b.Msgs.MdContextOpenDefault(), Icon: icons.ExternalLink, OnClick: func() { a.openMarkdownPathDefault(ref.AbsPath) }},
					{Label: b.Msgs.SettingsRevealInFinder(), Icon: icons.CornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.AbsPath) }},
				}
			}
			return file, true
		}
		opts.Preview = func(c *ui.Context, dest string) func(tip ui.Element) {
			return filelink.BuildFileRefPreviewTooltip(a.App, c, b.P, dest, b.Cwd)
		}
		b.OpenImageFn = func(info markdown.ImageInfo) {
			title := info.Alt
			if title == "" {
				title = info.Title
			}
			a.Bus.OpenMarkdownImageLightbox(b.Cwd, b.MsgID, info.URL, title)
		}
		opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
			switch d.Block(i).Kind {
			case parser.Table:
				a.buildMarkdownTable(c, d, i, b.P, b.MsgID, b.Cwd, b.Opts.ImageRevision())
				return true
			case parser.HTMLBlock:
				if a.buildMarkdownDetails(c, d, i, b.Opts, b.P, b.MsgID) {
					return true
				}
				return a.buildMarkdownHTMLContainer(c, d, i, b.Opts)
			default:
				return false
			}
		}
	}

	// OnLink 与 LinkMenu 需要当前帧的 *ui.Context，不在结构体中持久化它以符合 MyGo 生命周期约束（且不捕获 palette）。
	opts.OnLink = func(dest string) {
		if _, _, _, ok := filelink.DecodeCandidatesLinkDest(dest); ok {
			filelink.HandleMarkdownLinkClick(a.App, c, dest, b.Cwd)
			return
		}
		ref := filelink.ResolveWorkspaceFileRef(a.App, b.Cwd, dest, b.Svc)
		if !ref.Ok {
			// 点击为低频交互：若后台工作区索引尚未扫完，回落到同步安全路径校验，避免点击落空。
			ref = filelink.ParseWorkspaceFileRefFor(a.App, b.Cwd, dest, false)
		}
		if ref.Ok {
			if len(ref.Choices) > 1 {
				cands := make([]string, 0, len(ref.Choices))
				for _, ch := range ref.Choices {
					cands = append(cands, ch.AbsPath)
				}
				if safe := filelink.FilterSafeCandidatePaths(a.App, cands); len(safe) > 0 {
					a.CloseTransientPopovers()
					a.FileCandidatesMenu = &state.FileCandidatesMenuState{
						Raw:        ref.Written,
						Line:       ref.Line,
						Candidates: safe,
					}
					return
				}
				a.PushToast(ui.Toast{Title: fmt.Sprintf("%s（%d）", b.Msgs.MdContextOpenInFiles(), len(ref.Choices)), Type: "warning"})
				return
			}
			a.openMarkdownFile(c, ref)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			b.Svc.OpenURL(dest)
		}
	}
	opts.LinkMenu = func(m *ui.Menu, dest string) {
		if _, _, _, ok := filelink.DecodeCandidatesLinkDest(dest); ok {
			filelink.BuildMarkdownLinkContextMenu(a.App, c, m, dest, b.Cwd)
			return
		}
		ref := filelink.ResolveWorkspaceFileRef(a.App, b.Cwd, dest, b.Svc)
		if !ref.Ok {
			ref = filelink.ParseWorkspaceFileRefFor(a.App, b.Cwd, dest, false)
		}
		if ref.Ok {
			a.buildMarkdownFileMenu(c, m, ref, b.Msgs, b.Svc)
			return
		}
		if strings.HasPrefix(dest, "http://") || strings.HasPrefix(dest, "https://") || strings.HasPrefix(dest, "mailto:") {
			browserLabel := b.Msgs.MdContextOpenBrowser()
			if name := filelink.MarkdownDefaultAppName(dest, b.Svc); name != "" {
				browserLabel = b.Msgs.MdContextOpenInBrowserName(name)
			} else if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
				browserLabel = b.Msgs.MdContextOpenInBrowserName(bn)
			}
			if m.Item(browserLabel).Chosen() {
				b.Svc.OpenURL(dest)
			}
			if m.Item(b.Msgs.MdContextCopyLink()).Chosen() {
				a.copyMarkdownText(b.Svc, dest, b.Msgs)
			}
			m.Separator()
		}
		m.EditItems()
	}

	opts.ImageScope = ""
	// 统一复用加固后的 markdown.FileImages：禁止绝对路径/file://穿越与越界软链，且受常规文件与 20 MiB 上限保护。
	if cwd != "" {
		if b.LoadImageFn == nil || b.LoadImageDir != cwd {
			b.LoadImageDir = cwd
			b.LoadImageFn = markdown.FileImages(cwd)
		}
		opts.ImageScope = filepath.Clean(cwd)
		opts.LoadImage = b.LoadImageFn
		opts.OpenImage = b.OpenImageFn
		opts.OnImageClick = nil
	} else {
		opts.LoadImage = nil
		opts.OpenImage = nil
		opts.OnImageClick = nil
	}
}

// configureDocumentMarkdownOptions 专供文件面板 Markdown 预览使用：保留代码块、表格、折叠块与相对图片，
// 但刻意不注册 CodeLink / LinkIcon / FileLink（避免把对话行内代码文件签画进普通 Markdown 文件里）。
func (a *view) configureDocumentMarkdownOptions(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir string) {
	msgs := locales.In(c.Locale())
	svc := c.Services()
	opts.StripEmoji = false
	opts.FileActionBar = nil
	opts.FileLink = nil
	opts.CodeLink = nil
	opts.LinkIcon = nil
	opts.Preview = nil
	anim := anim.HoverFadeAnimation()
	opts.AnimateColor = func(el ui.Element, key any, target ui.Color) ui.Color {
		return p.AnimateColor(el, key, target, anim)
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
			if name := filelink.MarkdownDefaultAppName(dest, svc); name != "" {
				browserLabel = msgs.MdContextOpenInBrowserName(name)
			} else if bn := kit.DetectDefaultBrowserName(); bn != "" && !strings.HasPrefix(dest, "mailto:") {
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
			a.Bus.OpenSingleMarkdownImageLightbox(docDir, resolved, title)
		}
		opts.OnImageClick = func(dest, alt string) {
			resolved, err := markdown.FileImagePath(docDir, dest)
			if err != nil {
				return
			}
			a.Bus.OpenSingleMarkdownImageLightbox(docDir, resolved, alt)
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

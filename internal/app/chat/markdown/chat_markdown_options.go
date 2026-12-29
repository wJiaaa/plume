// chat_markdown_options.go 按窗格或显式 (cwd, sessionID, msgID) 装配隔离的 Markdown 渲染选项，杜绝双分屏同帧回调串位。
package markdown

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/chat/filelink"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

// OptionKind 标识对话区 Markdown 渲染场景（助手正文、用户气泡、思考过程）。
type OptionKind uint8

const (
	// KindReply 表示顶层助手回复正文（允许渲染 ```choices 选择卡、启用 StripEmoji）。
	KindReply OptionKind = iota
	// KindBubble 表示用户消息气泡（不渲染 ```choices、不启用 StripEmoji）。
	KindBubble
	// KindThinking 表示模型思考过程块（不渲染 ```choices、启用 StripEmoji）。
	KindThinking
)

var mdLinkHoverTransition = ui.Transition{
	Animation: theme.HoverFadeAnimation(),
	Colors:    true,
}

func (a *view) resolveSessionView(sessionID string) *state.SessionView {
	if sessionID != "" {
		// 显式指定了 sessionID 时只查目标视图，缺失时不回落到 CurrentView，防止非激活分屏串读激活会话。
		return a.app.Views[sessionID]
	}
	return a.app.CurrentView()
}

func (a *view) themeForKind(p theme.Palette, kind OptionKind) *markdown.Theme {
	switch kind {
	case KindBubble:
		return a.bubbleMarkdownTheme(p)
	case KindThinking:
		return a.thinkingMarkdownTheme(p)
	default:
		return a.replyMarkdownTheme(p)
	}
}

func (a *view) sharedImageCacheFor(target *pane.ChatPane, kind OptionKind) *markdown.ImageCache {
	if target == nil {
		target = a.app.PrimaryPane()
	}
	comp := &a.app.Composer.ComposerUIState
	if target != nil {
		comp = target.EnsureComposer()
	}
	// 同步绑定窗格槽位 Options.Images，保证外部按窗格调用 ClearImages 时精准清空对应共享缓存。
	switch kind {
	case KindBubble:
		comp.BubbleMD.Images = &comp.BubbleMDCache
		return &comp.BubbleMDCache
	case KindThinking:
		comp.ThinkingMD.Images = &comp.ThinkingMDCache
		return &comp.ThinkingMDCache
	default:
		comp.Md.Images = &comp.MdCache
		return &comp.MdCache
	}
}

// optionsForPane 为每条消息分配独立不可变的 *markdown.Options，按值捕获 (msgID, paneID, sessionID, cwd)，
// 并与所属窗格槽位共享解码图片缓存，既根除跨消息串号又避免虚拟列表滚动重复解码高清图。
func (a *view) optionsForPane(target *pane.ChatPane, p theme.Palette, cwd string, msgID int, kind OptionKind) *markdown.Options {
	if target == nil {
		target = a.app.ActivePane()
	}
	if target == nil {
		return a.optionsForSession(p, cwd, a.app.ActiveSessionID(), msgID, kind)
	}
	initTheme := ui.Untrack(func() *markdown.Theme { return a.themeForKind(p, kind) })
	opts := &markdown.Options{
		Theme:          func() *markdown.Theme { return initTheme },
		WrapCode:       a.resolvedMarkdownProfile().Params.CodeWrap,
		ShareSelection: true,
		Images:         a.sharedImageCacheFor(target, kind),
	}
	a.bindMarkdownOptions(opts, cwd, target.SessionID, target.ID, target.IsChild(), msgID, kind)
	attachPaneSearchHighlight(opts, target, msgID, kind, theme.Reader())
	return opts
}

// optionsForSession 按显式 (cwd, sessionID, msgID, kind) 分配完全独立的 *markdown.Options 与回调绑定，
// 保证同帧交替渲染多会话时各回调目标 100% 隔离、永不串位。
func (a *view) optionsForSession(p theme.Palette, cwd, sessionID string, msgID int, kind OptionKind) *markdown.Options {
	initTheme := ui.Untrack(func() *markdown.Theme { return a.themeForKind(p, kind) })
	opts := &markdown.Options{
		Theme:          func() *markdown.Theme { return initTheme },
		WrapCode:       a.resolvedMarkdownProfile().Params.CodeWrap,
		ShareSelection: true,
		Images:         a.sharedImageCacheFor(nil, kind),
	}
	a.bindMarkdownOptions(opts, cwd, sessionID, "", false, msgID, kind)
	return opts
}

func (a *view) bindMarkdownOptions(opts *markdown.Options, cwd, sessionID, paneID string, childMode bool, msgID int, kind OptionKind) {
	c := ui.Current()
	pal := theme.Reader()
	readMsgs := func() locales.Messages {
		if c != nil {
			return locales.In(c.Locale())
		}
		return locales.In("")
	}

	opts.StripEmoji = kind == KindReply || kind == KindThinking
	opts.HardBreaks = true
	if theme.IsBound() || markdownstyle.IsBound() {
		opts.Theme = func() *markdown.Theme {
			_ = a.watchMarkdownProfile()
			return a.themeForKind(pal.Get(), kind)
		}
	}
	opts.LinkTransition = &mdLinkHoverTransition
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)

	a.bindRichMarkdownOptions(opts, pal, cwd, sessionID, paneID, childMode, msgID, kind, true)
	// 在视图挂载期仅订阅一次窗口级修订号信号，避免流式每帧重复加锁与堆积 OnCleanup 回调。
	revSig := filelink.MarkdownWorkspaceIndexes.RevisionSignalFor(c)
	readIndexRev := func() uint64 {
		if revSig != nil {
			return revSig.Get()
		}
		return filelink.MarkdownWorkspaceIndexes.PeekRevision()
	}
	opts.LinkIconRevision = func() uint64 { return a.combineSessionRevision(readIndexRev()) }
	opts.ResolveRevision = func() uint64 {
		return a.combineSessionRevision(filelink.CombineResolveRevision(a.app, sessionID, readIndexRev()))
	}
	opts.ResolveScope = func() string {
		if sessionID != "" {
			return cwd + "\x00" + sessionID
		}
		return cwd
	}
	opts.FileChoiceMenu = filelink.BindMarkdownFileChoiceMenu
	opts.FileActionBar = func(link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
		return filelink.MarkdownFileActionBar(link, actions, start, lineH, a.app.ReduceMotion())
	}
	isReplyBody := kind == KindReply
	opts.CodeBlock = func(cb *markdown.CodeBlockView) {
		// 仅顶层助手主正文允许渲染 ```choices 交互选择卡，气泡、思考过程块与子会话窗格按普通代码块展示。
		blockMsgID := 0
		if isReplyBody && !childMode {
			blockMsgID = msgID
		}
		a.buildCodeBlock(cb, blockMsgID, sessionID, paneID)
	}
	opts.CodeLink = func(code string) (string, bool) {
		if !markdown.IsPlausibleFileCode(code) {
			return "", false
		}
		if ref := filelink.ResolveWorkspaceFileRefFor(a.app, cwd, sessionID, code, c); ref.Ok {
			return filelink.EncodeWorkspaceFileQuery(code), true
		}
		// 工作区外本机绝对路径（含 ~/）按绑定会话的 (cwd, sessionID, touched) 维度走多槽缓存，避免跨分屏互相驱逐。
		pathPart, line, endLine := markdown.SplitFilePathAndLine(strings.TrimSpace(code))
		if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
			cacheKey := "ext:" + code
			rev := filelink.MarkdownWorkspaceIndexes.Revision.Load()
			touched := 0
			if view := a.resolveSessionView(sessionID); view != nil {
				touched = len(view.TouchedFiles)
			}
			if cached, ok := a.app.Composer.FileRefCache.Lookup(cwd, rev, sessionID, touched, cacheKey); ok {
				if cached.Ok {
					return filelink.EncodeLocalFileLinkDest(cached), true
				}
				return "", false
			}
			extRef := filelink.ResolveAbsoluteLocalFileRef(a.app, pathPart, line, endLine)
			a.app.Composer.FileRefCache.Store(cwd, rev, sessionID, touched, cacheKey, extRef)
			if extRef.Ok {
				return filelink.EncodeLocalFileLinkDest(extRef), true
			}
		}
		return "", false
	}
	opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
		if obj, ok, handled := a.sessionLinkIconFor(dest, pal, size); handled {
			return obj, ok
		}
		var iconPath string
		var isDir bool
		if _, _, cands, ok := filelink.DecodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
			iconPath = cands[0]
		} else if clean := strings.TrimSpace(dest); strings.HasPrefix(clean, "media://") && !strings.Contains(clean, "..") && a.host.OpenMediaRef != nil {
			iconPath = strings.TrimPrefix(clean, "media://")
		} else {
			ref := filelink.ResolveWorkspaceFileRefFor(a.app, cwd, sessionID, dest, c)
			if !ref.Ok {
				return markdown.InlineObject{}, false
			}
			iconPath = ref.AbsPath
			if iconPath == "" {
				iconPath, _, _ = markdown.SplitFilePathAndLine(ref.Written)
			}
			isDir = ref.IsDir
		}
		look := icons.FileLookFor(iconPath, isDir, false)
		iconDim := max(float32(10.5), size*0.84)
		const leftGap float32 = 2
		const rightGap float32 = 3.5
		// 正文中英文混排与小写文件名（含下划线/下伸笔画）的光学中线位于基线上方约 0.29*size；
		// 按此拆解 Height/Depth 兼顾全大写标题、汉字与常规小写文件名，避免按 0.35*size 导致图标在常见文件名旁偏高。
		opticalMid := size * 0.29
		objHeight := min(iconDim, iconDim/2+opticalMid)
		objDepth := max(float32(0), iconDim-objHeight)
		return markdown.InlineObject{
			Width:  leftGap + iconDim + rightGap,
			Height: objHeight,
			Depth:  objDepth,
			Draw: func(painter *ui.Painter, r ui.Rect) {
				cur := pal.Peek()
				box := ui.Rect{X: r.X + leftGap, Y: r.Y + (r.H-iconDim)/2, W: iconDim, H: iconDim}
				// 正文文件签图标与链接文字采用同色系（略降一档透明度），避免多色图标在段落里抢眼。
				painter.Icon(look.Icon, box, markdownstyle.LinkColor(cur).Alpha(0.88))
			},
		}, true
	}
	opts.FileLink = func(dest, label string) (markdown.FileLink, bool) {
		popoutPaneID := a.app.WindowPopoutPaneID()
		if a.app.IsPopoutPaneID(paneID) {
			popoutPaneID = paneID
		}
		fromPopout := popoutPaneID != ""
		if fl, ok, handled := a.sessionFileLinkFor(dest, label, c, fromPopout); handled {
			return fl, ok
		}
		ref := filelink.ResolveWorkspaceFileRefFor(a.app, cwd, sessionID, dest, c)
		if !ref.Ok {
			return markdown.FileLink{}, false
		}
		caption, line := filelink.MarkdownFileLinkCaption(ref, label)
		file := markdown.FileLink{Label: caption, Line: line, Tooltip: filelink.MarkdownFileRefTooltip(ref)}
		if len(ref.Choices) > 1 {
			file.Choices = make([]markdown.FileLinkChoice, 0, len(ref.Choices))
			for _, choice := range ref.Choices {
				choice := choice
				choicePath := choice.RelPath
				if choicePath == "" {
					choicePath = choice.AbsPath
				}
				file.Choices = append(file.Choices, markdown.FileLinkChoice{
					Label:   markdownChoiceLabel(ref, choice),
					Path:    choicePath,
					OnClick: func() { a.openMarkdownFileFor(ref.WithChoice(choice), fromPopout) },
				})
			}
			return file, true
		}
		curMsgs := ui.Untrack(readMsgs)
		file.OnClick = func() { a.openMarkdownFileFor(ref, fromPopout) }
		if filelink.IsAppBundlePath(ref.AbsPath) {
			file.Actions = []markdown.FileLinkAction{
				{Label: curMsgs.SettingsRevealInFinder(), Icon: icons.CornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.AbsPath) }},
			}
		} else {
			file.Actions = []markdown.FileLinkAction{
				{Label: curMsgs.MdContextOpenDefault(), Icon: icons.ExternalLink, OnClick: func() { a.app.OpenLocalPath(ref.AbsPath) }},
				{Label: curMsgs.SettingsRevealInFinder(), Icon: icons.CornerUpRight, OnClick: func() { mygo.Shell.ShowItemInFolder(ref.AbsPath) }},
			}
		}
		return file, true
	}
	opts.Preview = func(dest string) func(tip ui.Element) {
		return filelink.BuildFileRefPreviewTooltipFor(a.app, dest, cwd, sessionID)
	}
	opts.OpenImage = func(info markdown.ImageInfo) {
		title := info.Alt
		if title == "" {
			title = info.Title
		}
		if a.host.OpenMarkdownImageLightbox != nil {
			a.host.OpenMarkdownImageLightbox(sessionID, paneID, cwd, msgID, info.URL, title)
		}
	}
	opts.Block = func(d *parser.Document, i int) bool {
		switch d.Block(i).Kind {
		case parser.Table:
			a.buildMarkdownTable(d, i, opts, msgID, cwd, sessionID, paneID, pal, isReplyBody)
			return true
		case parser.HTMLBlock:
			if a.buildMarkdownDetails(d, i, opts, msgID, sessionID, paneID) {
				return true
			}
			return a.buildMarkdownHTMLContainer(d, i, opts)
		default:
			return false
		}
	}

	a.bindMarkdownLinkHandlers(opts, cwd, sessionID, paneID, readMsgs)

	opts.SetAllowRemoteImages(false)
	opts.ImageScope = "local"
	if cwd != "" {
		opts.ImageScope = filepath.Clean(cwd)
	}
	// 对话回复支持相对路径、本机绝对路径与本机软链（统一受 workspace.IsSafeLocalPreviewPath 校验），远程图维持链接胶囊。
	if a.app.Composer.LoadImageFn == nil || a.app.Composer.LoadImageDir != cwd {
		a.app.Composer.LoadImageDir = cwd
		a.app.Composer.LoadImageFn = a.replyImageLoader(cwd)
	}
	opts.LoadImage = a.app.Composer.LoadImageFn
	opts.OnImageClick = nil
	if kind != KindBubble {
		opts.RenderVideo = func(info markdown.VideoBlockInfo) bool {
			return a.renderMarkdownInlineVideo(info, paneID, cwd, sessionID, msgID)
		}
	} else {
		opts.RenderVideo = nil
	}
}

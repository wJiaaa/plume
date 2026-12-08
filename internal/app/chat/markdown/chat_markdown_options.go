// chat_markdown_options.go 按窗格或显式 (cwd, sessionID, msgID) 装配隔离的 Markdown 渲染选项，杜绝双分屏同帧回调串位。
package markdown

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	Animation: anim.HoverFadeAnimation(),
	Colors:    true,
}

func linkHoverTransitionFor(p theme.Palette) *ui.Transition {
	if p.Animating || p.Reduced {
		return nil
	}
	return &mdLinkHoverTransition
}

func (a *view) resolveSessionView(sessionID string) *state.SessionView {
	if sessionID != "" {
		// 显式指定了 sessionID 时只查目标视图，缺失时不回落到 CurrentView，防止非激活分屏串读激活会话。
		return a.Views[sessionID]
	}
	return a.CurrentView()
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

func paneSlotForKind(target *state.ChatPane, kind OptionKind) (*markdown.Options, *state.MdOptionBinding) {
	switch kind {
	case KindBubble:
		return &target.Composer.BubbleMD, &target.Composer.BubbleMDBind
	case KindThinking:
		return &target.Composer.ThinkingMD, &target.Composer.ThinkingMDBind
	default:
		return &target.Composer.Md, &target.Composer.MdBind
	}
}

func (a *view) mdBindingFor(opts *markdown.Options) (*state.MdOptionBinding, OptionKind, string, string, bool) {
	switch opts {
	case &a.Composer.Md:
		return &a.Composer.MdBind, KindReply, a.ActiveSessionID(), "", false
	case &a.Composer.BubbleMD:
		return &a.Composer.BubbleMDBind, KindBubble, a.ActiveSessionID(), "", false
	case &a.Composer.ThinkingMD:
		return &a.Composer.ThinkingMDBind, KindThinking, a.ActiveSessionID(), "", false
	}
	for _, p := range []*state.ChatPane{a.Composer.Panes.Primary, a.Composer.Panes.Secondary} {
		if p == nil {
			continue
		}
		switch opts {
		case &p.Composer.Md:
			return &p.Composer.MdBind, KindReply, p.SessionID, p.ID, p.IsChild()
		case &p.Composer.BubbleMD:
			return &p.Composer.BubbleMDBind, KindBubble, p.SessionID, p.ID, p.IsChild()
		case &p.Composer.ThinkingMD:
			return &p.Composer.ThinkingMDBind, KindThinking, p.SessionID, p.ID, p.IsChild()
		}
	}
	return &state.MdOptionBinding{}, KindBubble, a.ActiveSessionID(), "", false
}

// configureMarkdownOptions 为既有单屏/激活窗格调用装配 Markdown 选项，保持 Wave 1 编译与行为零回归。
func (a *view) configureMarkdownOptions(opts *markdown.Options, p theme.Palette, cwd string, msgID int) {
	b, kind, sessionID, paneID, childMode := a.mdBindingFor(opts)
	a.bindMarkdownOptions(opts, b, p, cwd, sessionID, paneID, childMode, msgID, kind)
}

// optionsForPane 返回绑定到指定 ChatPane 独占槽位的 *markdown.Options，双分屏同帧互不覆写。
func (a *view) optionsForPane(target *state.ChatPane, p theme.Palette, cwd string, msgID int, kind OptionKind) *markdown.Options {
	if target == nil {
		target = a.ActivePane()
	}
	if target == nil {
		return a.optionsForSession(p, cwd, a.ActiveSessionID(), msgID, kind)
	}
	opts, bind := paneSlotForKind(target, kind)
	opts.Theme = a.themeForKind(p, kind)
	opts.WrapCode = true
	opts.ShareSelection = true
	a.bindMarkdownOptions(opts, bind, p, cwd, target.SessionID, target.ID, target.IsChild(), msgID, kind)
	return opts
}

// configureMarkdownOptionsForPane 将指定 ChatPane 的会话与窗格上下文绑定到给定 opts。
func (a *view) configureMarkdownOptionsForPane(target *state.ChatPane, opts *markdown.Options, p theme.Palette, cwd string, msgID int, kind OptionKind) {
	if target == nil {
		target = a.ActivePane()
	}
	if opts == nil {
		a.optionsForPane(target, p, cwd, msgID, kind)
		return
	}
	sessionID, paneID, childMode := a.ActiveSessionID(), "", false
	var bind *state.MdOptionBinding
	if target != nil {
		sessionID, paneID, childMode = target.SessionID, target.ID, target.IsChild()
		slotOpts, slotBind := paneSlotForKind(target, kind)
		if opts == slotOpts {
			bind = slotBind
		}
	}
	if bind == nil {
		bind = &state.MdOptionBinding{}
	}
	a.bindMarkdownOptions(opts, bind, p, cwd, sessionID, paneID, childMode, msgID, kind)
}

// optionsForSession 按显式 (cwd, sessionID, msgID, kind) 分配完全独立的 *markdown.Options 与回调绑定，
// 保证同帧交替渲染多会话时各回调目标 100% 隔离、永不串位。
func (a *view) optionsForSession(p theme.Palette, cwd, sessionID string, msgID int, kind OptionKind) *markdown.Options {
	opts := &markdown.Options{
		Theme:          a.themeForKind(p, kind),
		WrapCode:       true,
		ShareSelection: true,
	}
	a.bindMarkdownOptions(opts, &state.MdOptionBinding{}, p, cwd, sessionID, "", false, msgID, kind)
	return opts
}

// configureMarkdownOptionsForSession 使用独立绑定上下文把显式 (cwd, sessionID, msgID, kind) 装配到指定 opts。
func (a *view) configureMarkdownOptionsForSession(opts *markdown.Options, p theme.Palette, cwd, sessionID string, msgID int, kind OptionKind) {
	if opts == nil {
		return
	}
	a.bindMarkdownOptions(opts, &state.MdOptionBinding{}, p, cwd, sessionID, "", false, msgID, kind)
}

func (a *view) bindMarkdownOptions(opts *markdown.Options, b *state.MdOptionBinding, p theme.Palette, cwd, sessionID, paneID string, childMode bool, msgID int, kind OptionKind) {
	c := ui.Current()
	b.P = p
	b.Cwd = cwd
	b.SessionID = sessionID
	b.PaneID = paneID
	b.ChildMode = childMode
	b.MsgID = msgID
	b.Ctx = c
	if c != nil {
		b.Msgs = locales.In(c.Locale())
	} else {
		b.Msgs = locales.In("")
	}
	b.Opts = opts

	opts.StripEmoji = kind == KindReply || kind == KindThinking
	opts.LinkTransition = linkHoverTransitionFor(p)
	opts.BlockKinds = markdown.BlockKindMask(parser.Table, parser.HTMLBlock)

	if !b.Bound {
		b.Bound = true
		a.bindRichMarkdownOptions(opts, b, kind, true)
		opts.LinkIconRevision = func() uint64 {
			return filelink.MarkdownWorkspaceIndexes.RevisionFor(b.Ctx)
		}
		opts.ResolveRevision = func() uint64 {
			return filelink.WorkspaceResolveRevisionForCtx(a.App, b.SessionID, b.Ctx)
		}
		opts.ResolveScope = func() string {
			if b.SessionID != "" {
				return b.Cwd + "\x00" + b.SessionID
			}
			return b.Cwd
		}
		opts.FileActionBar = func(link ui.Element, actions []markdown.FileLinkAction, start int, lineH float32) markdown.FileActionPlacement {
			return filelink.MarkdownFileActionBar(link, actions, start, lineH, b.P, a.ReduceMotion())
		}
		isReplyBody := kind == KindReply
		opts.CodeBlock = func(cb *markdown.CodeBlockView) {
			// 仅顶层助手主正文允许渲染 ```choices 交互选择卡，气泡、思考过程块与子会话窗格按普通代码块展示。
			blockMsgID := 0
			if isReplyBody && !b.ChildMode {
				blockMsgID = b.MsgID
			}
			a.buildCodeBlock(cb, b.P, blockMsgID, b.SessionID, b.PaneID)
		}
		opts.CodeLink = func(code string) (string, bool) {
			if !markdown.IsPlausibleFileCode(code) {
				return "", false
			}
			if ref := filelink.ResolveWorkspaceFileRefFor(a.App, b.Cwd, b.SessionID, code, b.Ctx); ref.Ok {
				return filelink.EncodeWorkspaceFileQuery(code), true
			}
			// 工作区外本机绝对路径（含 ~/）按绑定会话的 (cwd, sessionID, touched) 维度走多槽缓存，避免跨分屏互相驱逐。
			pathPart, line, endLine := markdown.SplitFilePathAndLine(strings.TrimSpace(code))
			if filepath.IsAbs(pathPart) || strings.HasPrefix(pathPart, "~/") || strings.HasPrefix(pathPart, `~\`) {
				cacheKey := "ext:" + code
				rev := filelink.MarkdownWorkspaceIndexes.Revision.Load()
				touched := 0
				if view := a.resolveSessionView(b.SessionID); view != nil {
					touched = len(view.TouchedFiles)
				}
				if cached, ok := a.Composer.FileRefCache.Lookup(b.Cwd, rev, b.SessionID, touched, cacheKey); ok {
					if cached.Ok {
						return filelink.EncodeLocalFileLinkDest(cached), true
					}
					return "", false
				}
				extRef := filelink.ResolveAbsoluteLocalFileRef(a.App, pathPart, line, endLine)
				a.Composer.FileRefCache.Store(b.Cwd, rev, b.SessionID, touched, cacheKey, extRef)
				if extRef.Ok {
					return filelink.EncodeLocalFileLinkDest(extRef), true
				}
			}
			return "", false
		}
		opts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			var ic *ui.SVG
			var col s.Color
			if _, _, cands, ok := filelink.DecodeCandidatesLinkDest(dest); ok && len(cands) > 0 {
				ic, col = filelink.FileKindSVGAndColor(filepath.Ext(cands[0]), b.P)
			} else {
				ref := filelink.ResolveWorkspaceFileRefFor(a.App, b.Cwd, b.SessionID, dest, b.Ctx)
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
					box := ui.Rect{X: r.X, Y: r.Y + (r.H-iconDim)/2, W: iconDim, H: iconDim}
					painter.Icon(ic, box, col)
				},
			}, true
		}
		opts.FileLink = func(dest, label string) (markdown.FileLink, bool) {
			ref := filelink.ResolveWorkspaceFileRefFor(a.App, b.Cwd, b.SessionID, dest, b.Ctx)
			if !ref.Ok {
				return markdown.FileLink{}, false
			}
			caption, line := filelink.MarkdownFileLinkCaption(ref, label)
			file := markdown.FileLink{Label: caption, Line: line, Tooltip: filelink.MarkdownFileRefTooltip(ref)}
			popoutPaneID := ""
			if a.IsPopoutPaneID(b.PaneID) {
				popoutPaneID = b.PaneID
			} else {
				popoutPaneID = a.WindowPopoutPaneID()
			}
			fromPopout := popoutPaneID != ""
			if len(ref.Choices) > 1 {
				file.Choices = make([]markdown.FileLinkChoice, 0, len(ref.Choices))
				for _, choice := range ref.Choices {
					choice := choice
					file.Choices = append(file.Choices, markdown.FileLinkChoice{
						Label:   markdownChoiceLabel(ref, choice),
						OnClick: func() { a.openMarkdownFileFor(ref.WithChoice(choice), fromPopout) },
					})
				}
				return file, true
			}
			file.OnClick = func() { a.openMarkdownFileFor(ref, fromPopout) }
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
		opts.Preview = func(dest string) func(tip ui.Element) {
			return filelink.BuildFileRefPreviewTooltipFor(a.App, b.P, dest, b.Cwd, b.SessionID)
		}
		b.OpenImageFn = func(info markdown.ImageInfo) {
			title := info.Alt
			if title == "" {
				title = info.Title
			}
			if a.host.OpenMarkdownImageLightbox != nil {
				a.host.OpenMarkdownImageLightbox(b.SessionID, b.PaneID, b.Cwd, b.MsgID, info.URL, title)
			}
		}
		opts.Block = func(d *parser.Document, i int) bool {
			switch d.Block(i).Kind {
			case parser.Table:
				a.buildMarkdownTable(d, i, b.Opts, b.P, b.MsgID, b.Cwd, b.SessionID, b.PaneID, b.Opts.ImageRevision())
				return true
			case parser.HTMLBlock:
				if a.buildMarkdownDetails(d, i, b.Opts, b.P, b.MsgID, b.SessionID, b.PaneID) {
					return true
				}
				return a.buildMarkdownHTMLContainer(d, i, b.Opts)
			default:
				return false
			}
		}
	}

	a.bindMarkdownLinkHandlers(opts, cwd, sessionID, b.PaneID, b.Msgs, b.Ctx)

	opts.SetAllowRemoteImages(false)
	opts.ImageScope = "local"
	if cwd != "" {
		opts.ImageScope = filepath.Clean(cwd)
	}
	// 对话回复支持相对路径、本机绝对路径与本机软链（统一受 workspace.IsSafeLocalPreviewPath 校验），远程图维持链接胶囊。
	if b.LoadImageFn == nil || b.LoadImageDir != cwd {
		b.LoadImageDir = cwd
		b.LoadImageFn = a.replyImageLoader(cwd)
	}
	opts.LoadImage = b.LoadImageFn
	opts.OpenImage = b.OpenImageFn
	opts.OnImageClick = nil
}

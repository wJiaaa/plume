// attachment_tile.go 是输入框附件条里的一格：首页输入框与拍档群输入框共用同一格的样子和交互，并提供按本机路径画附件条的入口。
package composer

import (
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// attThumbSnap 是一格附件的显示快照。
type attThumbSnap struct {
	name, mediaPath string
	loading         bool
}

// thumbKey 是缩略图区的渲染状态，只在真的变化时重画。
type thumbKey struct {
	loading, imgLoad bool
	bmp              *ui.Bitmap
}

// attTileSpec 描述附件条里的一格。key 由片段（"att-wrap-"、"att-tile-"、"att-rm-"）拼出节点键，首页原有的节点键因此不变。
type attTileSpec struct {
	key            func(part string) string
	snap           func() attThumbSnap
	isImage        bool
	staggerIdx     int
	label, tooltip func() string
	onOpen         func()
	onRemove       func()
	onMenu         func(pt ui.Point)
}

// tileBatchTracker 追踪附件条内同批新增芯片的错峰序号：首帧已有附件返回 -1 直接静默落位，
// 后续同批新增按在当前列表中的先后顺序分配 0, 1, 2... 错峰序号，已移除 ID 再次加入时可重新弹入。
type tileBatchTracker struct {
	seen    map[string]bool
	pending map[string]int
}

func newTileBatchTracker(initialIDs []string) *tileBatchTracker {
	seen := make(map[string]bool, len(initialIDs))
	for _, id := range initialIDs {
		seen[id] = true
	}
	return &tileBatchTracker{seen: seen, pending: map[string]int{}}
}

func (t *tileBatchTracker) syncAlive(currentIDs []string) {
	if len(t.seen) == 0 {
		return
	}
	alive := make(map[string]bool, len(currentIDs))
	for _, id := range currentIDs {
		alive[id] = true
	}
	for id := range t.seen {
		if !alive[id] {
			delete(t.seen, id)
			delete(t.pending, id)
		}
	}
}

func (t *tileBatchTracker) takeStaggerIdx(id string, currentIDs []string) int {
	if idx, ok := t.pending[id]; ok {
		delete(t.pending, id)
		return idx
	}
	if t.seen[id] {
		return -1
	}
	order := 0
	for _, cur := range currentIDs {
		if !t.seen[cur] {
			t.seen[cur] = true
			t.pending[cur] = order
			order++
		}
	}
	if idx, ok := t.pending[id]; ok {
		delete(t.pending, id)
		return idx
	}
	t.seen[id] = true
	return 0
}

// buildAttachmentTile 画一格附件：图片是 56×56 缩略图，其他文件是类型图标加文件名的卡片；悬停露出右上角的移除钮，右键出菜单。
func (a *view) buildAttachmentTile(spec attTileSpec) {
	c, pal := ui.Current(), theme.Reader()
	readRed, readMsgs := a.reducedReader(pal), func() locales.Messages { return locales.In(c.Locale()) }
	wrapHovered := ui.NewSignal(false)
	ui.Box().Key(spec.key("att-wrap-")).Style(s.NoShrink(true), theme.MotionAttr(motion.AttachmentTileWrapSpec())).OnHover(wrapHovered.Set).Children(func() {
		inner := ui.Box().Style(s.NoShrink(true))
		anim.AnimateTileStaggerEnter(inner, spec.staggerIdx, ui.Untrack(readRed))
		inner.Children(func() {
			tile := primitive.ClickableBox(a.attachmentTileBox(spec, pal, readRed))
			if spec.onMenu != nil {
				overlay.BindRightClick(tile, spec.onMenu)
			}
			rmAlpha := theme.AnimateToOrJump(func() float32 { return anim.FadeRevealOpacity(wrapHovered.Get()) }, theme.HoverFadeAnimation(), readRed)
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key: spec.key("att-rm-"), Tone: primitive.ToneBare,
				Width: 18, Height: 18, CustomRadius: 9, Justify: s.Center,
				Label:   func() string { return readMsgs().ChatRemoveAttachmentLabel(spec.snap().name) },
				Tooltip: func() string { return readMsgs().ChatRemoveAttachmentTooltip(spec.snap().name) },
				ExtraStyle: []s.Attr{
					s.Position(s.Absolute), s.Top(s.Offset(-6)), s.Right(s.Offset(-6)), s.BorderWidth(1), ui.LiveOpacity(rmAlpha),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Background(cur.Float), s.BorderColor(cur.Line), s.Hover(s.Background(cur.CardHover)))
					}),
				},
				OnClick: spec.onRemove,
				Children: func(st primitive.InteractiveState) {
					ui.Icon(icons.Close).Style(s.Width(10), s.Height(10), s.TextColor(func() s.Color {
						cur := pal.Get()
						if st.Hovered() {
							return cur.Ink
						}
						return cur.InkMuted
					}))
				},
			})
		})
	})
}

// attachmentTileBox 是一格的可点主体：图片画缩略图，其他文件画类型图标加文件名。
func (a *view) attachmentTileBox(spec attTileSpec, pal ui.Reader[theme.Palette], readRed func() bool) primitive.ClickableBoxSpec {
	box := primitive.ClickableBoxSpec{
		Key: spec.key("att-tile-"), Tone: primitive.ToneBare,
		Radius: primitive.RadiusBtn, Width: 56, Height: 56, Justify: s.Center,
		Label: spec.label, Tooltip: spec.tooltip,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1), s.Overflow(s.Clip), theme.HoverOf(pal),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.BorderColor(cur.Line), s.Background(cur.Card), s.Hover(s.BorderColor(cur.LineFloat), s.Opacity(0.92)))
			}),
		},
		OnClick:  spec.onOpen,
		Children: func(_ primitive.InteractiveState) { a.buildAttachmentThumb(spec.snap, pal, readRed) },
	}
	if !spec.isImage {
		box.Width, box.MaxWidth, box.Padding = 0, 200, s.Padding(0, 12)
		box.Children = func(_ primitive.InteractiveState) { buildAttachmentFileFace(spec.snap().name, pal) }
	}
	return box
}

// buildAttachmentThumb 画图片附件的缩略图：还在读取时转圈，解出来显示图片，解不出来显示图片图标。
func (a *view) buildAttachmentThumb(snap func() attThumbSnap, pal ui.Reader[theme.Palette], readRed func() bool) {
	inkFaintCol := palFaint(pal)
	thumbMemo := ui.NewMemo(func() thumbKey {
		_ = a.app.Composer.MediaBitmaps.EnsureVersion().Get()
		sn := snap()
		if sn.loading {
			return thumbKey{loading: true}
		}
		var bmp *ui.Bitmap
		var imgLoad bool
		if a.host.MediaThumbBitmapState != nil && sn.mediaPath != "" {
			bmp, imgLoad = a.host.MediaThumbBitmapState(sn.mediaPath, state.MediaThumbSmallMax)
		}
		return thumbKey{imgLoad: imgLoad, bmp: bmp}
	})
	ui.DynamicOn(thumbMemo.Get, func(tk thumbKey) {
		switch {
		case tk.loading:
			anim.DrawStatusSpinner(15, inkFaintCol, ui.Untrack(readRed))
		case tk.bmp != nil:
			ui.Image(tk.bmp).Fit(ui.Cover).Style(s.Width(s.Fill), s.Height(s.Fill))
		case tk.imgLoad:
			ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(inkFaintCol))
		default:
			ui.Icon(icons.Image).Style(s.Width(16), s.Height(16), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// buildAttachmentFileFace 画非图片附件的卡面：按文件类型着色的图标加文件名，名字过长时截断。
func buildAttachmentFileFace(name string, pal ui.Reader[theme.Palette]) {
	look := icons.FileLookFor(name, false, false)
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinWidth(0)).Children(func() {
		ui.Icon(look.Icon).Style(s.Width(16), s.Height(16), s.NoShrink(true), s.TextColor(func() s.Color { return look.Color(pal.Get().DarkMix) }))
		ui.Text(name).Style(
			s.FontSize(13), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.TextColor(cur.Ink) }),
		)
	})
}

// BuildPathAttachmentStrip 按首页附件条画一排用本机绝对路径表示的待发送附件，给不走会话草稿的输入框（拍档群输入框）用：
// 图片出缩略图、点开看大图；其他文件点开照首页已发附件的规则打开；悬停露出移除钮，右键出同一套菜单。
func BuildPathAttachmentStrip(a *state.App, h *Host, key string, paths func() []string, onRemove func(path string)) {
	newView(a, h).buildPathAttachmentStrip(key, paths, onRemove)
}

func (a *view) buildPathAttachmentStrip(key string, paths func() []string, onRemove func(path string)) {
	c := ui.Current()
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	menu := overlay.NewPointMenuController[string]()
	preview := func(path string) func() {
		return func() { a.previewPathImages(ui.Untrack(paths), path) }
	}
	batchTracker := newTileBatchTracker(ui.Untrack(paths))
	firstWatch := true
	ui.WatchFunc(paths, func(cur, _ []string) {
		if firstWatch {
			firstWatch = false
			return
		}
		batchTracker.syncAlive(cur)
	}, nil)
	layout.NativeScrollHorizontal(key+"-scroll", ui.NewScrollState(), layout.NativeScrollHorizontalOptions{},
		func(sc ui.Element) { sc.Style(s.Width(s.Fill)) },
		func() {
			// 移除钮探出格子右上角 6px，留出同样的边距免得被横向滚动裁掉。
			ui.Row().Key(key).Style(s.Padding(6, 6, 0, 0), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.For(paths, func(p string) string { return p }, func(path string) {
					target := pathAsSentAttachment(path)
					staggerIdx := batchTracker.takeStaggerIdx(path, ui.Untrack(paths))
					a.buildAttachmentTile(attTileSpec{
						key:        func(part string) string { return key + "-" + part + path },
						snap:       func() attThumbSnap { return attThumbSnap{name: target.Name, mediaPath: target.MediaPath} },
						isImage:    target.IsImage,
						staggerIdx: staggerIdx,
						label:      func() string { return pathTileLabel(readMsgs(), target) },
						tooltip:    func() string { return pathTileTooltip(readMsgs(), target) },
						onOpen:     func() { a.openSentAttachmentTargetFor("", target, preview(path)) },
						onRemove:   func() { onRemove(path) },
						onMenu:     func(pt ui.Point) { menu.Open(pt, target.Name, path) },
					})
				})
			})
		})
	menu.Host(key+"-ctx", overlay.PopoverWidthCompact, func(path string, closeMenu func()) {
		a.renderSentAttachmentMenu(pathAsSentAttachment(path), preview(path), func() { onRemove(path) }, closeMenu)
	})
}

// pathAsSentAttachment 把本机文件路径包成首页已发附件的描述，从而复用首页的打开规则与右键菜单。
func pathAsSentAttachment(path string) kit.SentAttachment {
	name := filepath.Base(path)
	t := kit.SentAttachment{Key: path, Name: name, Label: name, Path: path, Kind: kit.DetectAttachmentKind(name, "")}
	if kit.IsPreviewImageExt(filepath.Ext(path)) {
		t.IsImage, t.MediaPath, t.Kind = true, path, kit.AttachmentKindImage
	}
	return t
}

func pathTileLabel(m locales.Messages, t kit.SentAttachment) string {
	if t.IsImage {
		return m.ChatPreviewImageLabel(t.Name)
	}
	return t.Name
}

// pathTileTooltip 图片照首页显示文件名，其他文件显示完整路径，方便认出是哪个文件。
func pathTileTooltip(m locales.Messages, t kit.SentAttachment) string {
	head := t.Path
	if t.IsImage {
		head = t.Name
	}
	return head + "\n" + kit.AttachmentKindLabel(m, t.Kind)
}

// previewPathImages 把这一排里的图片依次放进大图预览，从点中的那张开始。
func (a *view) previewPathImages(paths []string, clicked string) {
	var lb []stateoverlay.LightboxImage
	idx := -1
	for _, p := range paths {
		if !kit.IsPreviewImageExt(filepath.Ext(p)) {
			continue
		}
		if p == clicked {
			idx = len(lb)
		}
		lb = append(lb, stateoverlay.LightboxImage{Title: filepath.Base(p), Path: p, FromBubble: true})
	}
	if idx >= 0 {
		a.app.OpenImageLightboxFor("", lb, idx)
	}
}

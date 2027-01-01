// image.go 负责 Markdown 图片的文件加载器工厂、视图订阅绑定与块级/行内图片渲染。
package markdown

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/tokens/theme"
)

// VideoBlockInfo 描述 Markdown 块级视频引用（来自 ![alt](dest) 或独立行 [label](dest)）。
type VideoBlockInfo struct {
	URL      string
	Alt      string
	Title    string
	Pending  bool
	FromLink bool
}

type imageRef struct {
	dest, alt, title string
	pending          bool
	fromLink         bool
	generation       uint64
}

func isVideoMediaDest(dest string) bool {
	trimmed := strings.TrimSpace(dest)
	if trimmed == "" {
		return false
	}
	if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
		trimmed = trimmed[:i]
	}
	switch strings.ToLower(path.Ext(trimmed)) {
	case ".mp4", ".mov", ".m4v", ".webm", ".mkv", ".avi", ".flv", ".wmv", ".mpeg", ".mpg", ".3gp", ".m2ts":
		return true
	default:
		return false
	}
}

func standaloneVideoLinkOnly(in []parser.Inline) bool {
	found := false
	for k := 0; k < len(in); k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Text:
			if strings.TrimSpace(n.Text) != "" {
				return false
			}
		case parser.SoftBreak, parser.LineBreak:
		case parser.Link:
			if found || !isVideoMediaDest(n.Dest) {
				return false
			}
			found = true
		default:
			return false
		}
	}
	return found
}

func imageLoaderFromPath(resolveFn func(string) (string, error)) func(context.Context, string) (ui.ImageSource, error) {
	return func(ctx context.Context, rawURL string) (ui.ImageSource, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		resolved, err := resolveFn(rawURL)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return decodeLocalImageFile(resolved)
	}
}

// LocalFileImages 返回支持本机绝对路径与本机软链（受 validate 安全校验）的图片加载器。
func LocalFileImages(dir string, validate func(path string) error) func(ctx context.Context, url string) (ui.ImageSource, error) {
	return imageLoaderFromPath(func(rawURL string) (string, error) { return LocalFileImagePath(dir, rawURL, validate) })
}

func (st *viewState) syncImages(r *blockRow, j int) {
	in := st.doc.Inlines(j)
	// 显式清空才更换 ui.For 的图片键，普通 LRU 淘汰保留已显示的图片，避免相互驱逐重载。
	generation := st.o.Images.generation.Load()
	var refs []imageRef
	for k := 0; k < len(in); k = in[k].Next {
		if n := &in[k]; n.Kind == parser.Image {
			refs = append(refs, imageRef{
				dest: n.Dest, alt: parser.PlainText(in[k+1 : n.Next]), title: n.Title,
				pending: n.Pending, generation: generation,
			})
		} else if n.Kind == parser.Link && st.o.RenderVideo != nil && isVideoMediaDest(n.Dest) {
			refs = append(refs, imageRef{
				dest: n.Dest, alt: parser.PlainText(in[k+1 : n.Next]), title: n.Title,
				pending: n.Pending, fromLink: true, generation: generation,
			})
		}
	}
	if r.imgs == nil {
		r.imgs = ui.NewSignalFunc(refs, slices.Equal)
		return
	}
	r.imgs.Set(refs)
}

func (st *viewState) hasSetImage(rawURL string) bool {
	ic := st.o.Images
	ic.mu.Lock()
	defer ic.mu.Unlock()
	e := ic.images[st.o.imageCacheKey(rawURL)]
	return e != nil && e.set
}

func (st *viewState) acquireImage(rawURL string, watch bool) *imageEntry {
	o := st.o
	ic := o.imageCache(true)
	key := o.imageCacheKey(rawURL)
	load := o.LoadImage
	var staleCancel context.CancelFunc
	var loadCtx context.Context
	ic.mu.Lock()
	if !watch && load == nil && ic.images[key] == nil {
		ic.mu.Unlock()
		return nil
	}
	e, evictCancels := ic.entryLocked(key)
	if watch {
		e.views++
	} else if st.hasLifecycle {
		staleCancel = st.registerInlineLeaseLocked(ic, key, e)
	} else {
		// 无视图生命周期的直接查询（如单测调用 imageInfo）不被其他视图卸载误取消，仍响应 Clear/SetImage/淘汰。
		e.pinned = true
	}
	start := e.state == ImageUnavailable && load != nil
	if start {
		var cancel context.CancelFunc
		loadCtx, cancel = context.WithCancel(context.Background())
		e.state = ImageLoading
		e.cancel = cancel
	}
	ic.mu.Unlock()
	cancelFuncs(evictCancels)
	if staleCancel != nil {
		staleCancel()
	}
	if start {
		go ic.loadImage(loadCtx, key, rawURL, e, load)
	}
	return e
}

func (st *viewState) registerInlineLeaseLocked(ic *ImageCache, key string, e *imageEntry) context.CancelFunc {
	if st.inlineImgs == nil {
		st.inlineImgs = make(map[string]*imageEntry)
	}
	prev := st.inlineImgs[key]
	if prev == e {
		return nil
	}
	var staleCancel context.CancelFunc
	if prev != nil {
		staleCancel = releaseImageLeaseLocked(ic, key, prev)
	}
	st.inlineImgs[key] = e
	e.views++
	return staleCancel
}

func releaseImageLeaseLocked(ic *ImageCache, key string, e *imageEntry) context.CancelFunc {
	e.views--
	if e.views > 0 || e.pinned || e.set || ic.images[key] != e {
		return nil
	}
	if e.state != ImageUnavailable && e.state != ImageLoading {
		return nil
	}
	cancel := e.cancel
	e.cancel = nil
	delete(ic.images, key)
	return cancel
}

func (st *viewState) releaseImageLease(key string, e *imageEntry) {
	if e == nil {
		return
	}
	ic := st.o.Images
	ic.mu.Lock()
	cancel := releaseImageLeaseLocked(ic, key, e)
	ic.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (st *viewState) releaseAllInlineImages() {
	if len(st.inlineImgs) == 0 {
		return
	}
	ic := st.o.Images
	entries := st.inlineImgs
	st.inlineImgs = nil
	if ic == nil {
		return
	}
	var cancels []context.CancelFunc
	ic.mu.Lock()
	for key, e := range entries {
		if cancel := releaseImageLeaseLocked(ic, key, e); cancel != nil {
			cancels = append(cancels, cancel)
		}
	}
	ic.mu.Unlock()
	cancelFuncs(cancels)
}

func (st *viewState) watchImage(ref imageRef) ui.Reader[ImageInfo] {
	ic := st.o.Images
	key := st.o.imageCacheKey(ref.dest)
	e := st.acquireImage(ref.dest, true)
	ui.OnCleanup(func() {
		st.releaseImageLease(key, e)
	})

	// 复用视图的 imgTick 通知。淘汰和 SetImage(nil) 后保留屏幕上的源，新注入的图片仍能原地替换。
	current := e
	return ui.NewMemoFunc(func() ImageInfo {
		_ = st.imgTick.Get()
		ic.mu.Lock()
		defer ic.mu.Unlock()
		if latest := ic.images[key]; latest != nil && latest.set {
			current = latest
		}
		return ImageInfo{URL: ref.dest, Alt: ref.alt, Title: ref.title, Source: current.src, Err: current.err, State: current.state}
	}, func(a, b ImageInfo) bool { return a.State == b.State && a.Source == b.Source })
}

func (st *viewState) imageInfo(rawURL, alt, title string, pending bool) ImageInfo {
	info := ImageInfo{URL: rawURL, Alt: alt, Title: title}
	if pending || rawURL == "" {
		return info
	}
	if e := st.acquireImage(rawURL, false); e != nil {
		ic := st.o.Images
		ic.mu.Lock()
		info.Source, info.Err, info.State = e.src, e.err, e.state
		ic.mu.Unlock()
	}
	return info
}

func (st *viewState) inlineImage(n *parser.Inline, _ float32) (InlineObject, bool) {
	info := st.imageInfo(n.Dest, "", n.Title, n.Pending)
	if info.State != ImageReady {
		return InlineObject{}, false
	}
	width, height := ui.ImageSize(info.Source)
	if width <= 0 || height <= 0 {
		return InlineObject{}, false
	}
	src := info.Source
	return InlineObject{Width: width, Height: height, Draw: func(p *ui.Painter, r ui.Rect) { p.Image(src, r, ui.Contain) }}, true
}

func (st *viewState) imagePendingSkeleton(alt string) ui.Element {
	th := &st.th
	label := func() string {
		if alt != "" {
			return alt
		}
		return stringsForLocale(st.c.Locale()).Image()
	}
	return ui.Box().Style(
		style.Width(240),
		style.MaxWidth(style.Percent(100)),
		style.AspectRatio(4.0/3.0),
		style.Radius(th.ImageRadius),
		style.Overflow(style.Clip),
		style.Background(st.themeColor(func(t *Theme) style.Color { return t.Text.Alpha(0.05) })),
	).Role(ui.RoleImage).Label(label)
}

func (st *viewState) imageFallbackLink(dest, alt string) ui.Element {
	label := func() string {
		if alt != "" {
			return alt
		}
		if dest != "" {
			return dest
		}
		return stringsForLocale(st.c.Locale()).Image()
	}
	var onLink func()
	if st.o.OnLink != nil && dest != "" {
		target := dest
		onLink = func() { st.o.OnLink(target) }
	}
	btn := ui.ButtonBase().Style(style.Cursor(style.CursorPointer), style.Padding(0)).Label(label)
	if dest != "" {
		btn.Tooltip(dest)
	}
	if onLink != nil {
		btn.OnClick(onLink)
	}
	return btn.Children(func() {
		ui.Text(label).Style(
			style.TextColor(st.themeColor(func(t *Theme) style.Color { return t.Link })),
			style.Underline(true),
			style.DecorationThickness(1),
			style.UnderlineOffset(3),
			style.DecorationColor(st.themeColor(func(t *Theme) style.Color { return t.Link.Alpha(0.4) })),
		)
	})
}

func isRemoteImageURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isHTTPSImageURL(dest string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(dest)), "https://")
}

// newMarkdownImageActionButton 统一封装 Markdown 图片块内交互按钮（被拦截外链按钮与灯箱预览触发区）。
// 按需求 #015 D7 列入 U1 独立排版引擎白名单；外链交互传入固定手型，图片预览传入宿主指针偏好。
func newMarkdownImageActionButton(role ui.AccessRole, label, tip string, cursorAttr style.Attr, onClick func(), children func(), attrs ...style.Attr) ui.Element {
	styleAttrs := make([]style.Attr, 0, len(attrs)+1)
	styleAttrs = append(styleAttrs, cursorAttr)
	styleAttrs = append(styleAttrs, attrs...)
	btn := ui.ButtonBase().Style(styleAttrs...).Label(label)
	if role != 0 {
		btn.Role(role)
	}
	if tip != "" {
		btn.Tooltip(tip)
	}
	if onClick != nil {
		btn.OnClick(onClick)
	}
	if children != nil {
		btn.Children(children)
	}
	return btn
}

func (st *viewState) images(r *blockRow) {
	th := &st.th
	ui.Row().Style(style.Wrap(true), style.Gap(th.Em(0.5)), style.Margin(6, 0), style.AlignSelf(style.Stretch)).Children(func() {
		ui.For(r.imgs, func(ref imageRef) imageRef { return ref }, func(ref imageRef) {
			isBlockedRemote := func() bool {
				_ = st.imgTick.Get()
				if ref.pending || !isRemoteImageURL(ref.dest) {
					return false
				}
				if st.o.AllowsRemoteImages() && isHTTPSImageURL(ref.dest) {
					return false
				}
				return !st.hasSetImage(ref.dest)
			}
			ui.Show(isBlockedRemote, func() {
				st.imageFallbackLink(ref.dest, ref.alt)
			}, func() {
				st.renderImageRef(th, ref)
			})
		})
	})
}

func (st *viewState) renderImageRef(th *Theme, ref imageRef) {
	if ref.pending || ref.dest == "" {
		st.imagePendingSkeleton(ref.alt)
		return
	}
	if st.o.RenderVideo != nil && (ref.fromLink || isVideoMediaDest(ref.dest)) {
		if st.o.RenderVideo(VideoBlockInfo{
			URL:      ref.dest,
			Alt:      ref.alt,
			Title:    ref.title,
			Pending:  ref.pending,
			FromLink: ref.fromLink,
		}) {
			return
		}
		st.imageFallbackLink(ref.dest, ref.alt)
		return
	}
	watched := st.watchImage(ref)
	ui.DynamicOn(func() ImageState { return watched.Get().State }, func(state ImageState) {
		if state != ImageReady {
			if state == ImageFailed {
				st.imageFallbackLink(ref.dest, ref.alt)
			} else {
				st.imagePendingSkeleton(ref.alt)
			}
			return
		}
		shown := func() ui.ImageSource { return watched.Get().Source }
		renderImg := func() ui.Element {
			im := ui.Image(shown).Fit(ui.Contain).Style(
				style.MaxWidth(style.Percent(100)),
				style.Radius(th.ImageRadius),
			)
			if ref.title != "" {
				im.Tooltip(ref.title)
			}
			return im
		}
		if st.o.OpenImage != nil {
			newMarkdownImageActionButton(
				ui.RoleImage,
				ref.alt,
				"",
				style.Cursor(theme.ControlCursor()),
				func() { st.o.OpenImage(watched.Peek()) },
				func() { renderImg() },
				style.Padding(0),
				style.MaxWidth(style.Percent(100)),
			)
			return
		}
		img := renderImg().Label(ref.alt)
		if st.o.OnImageClick != nil {
			img.Style(style.Cursor(theme.ControlCursor())).OnClick(func() { st.o.OnImageClick(ref.dest, ref.alt) })
		}
	})
}

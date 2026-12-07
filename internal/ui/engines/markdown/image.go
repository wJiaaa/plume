// image.go 负责 Markdown 图片的安全源读取、异步去重缓存（LRU 淘汰 + 信号通知）与块级/行内图片渲染。
package markdown

import (
	"cmp"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// ImageState 是图片源在异步缓存中的状态。
type ImageState uint8

const (
	ImageUnavailable ImageState = iota
	ImageLoading
	ImageReady
	ImageFailed
)

// ImageInfo 是图片渲染回调需要的只读信息（Source 仅在 ImageReady 时有效）。
type ImageInfo struct {
	URL, Alt, Title string
	Source          ui.ImageSource
	State           ImageState
	Err             error
}

type imageEntry struct {
	mu       sync.Mutex
	src      ui.ImageSource
	err      error
	done     bool
	lastUsed atomic.Int64
}

type imageRef struct {
	dest, alt, title string
	pending          bool
}

const (
	maxMarkdownImageBytes   = 20 << 20
	maxCachedMarkdownImages = 64
)

type allowRemoteImagesKey struct{}

// SetAllowRemoteImages 控制是否在文档预览场景自动拉取 HTTPS 远程图片（默认关闭）。
func (o *Options) SetAllowRemoteImages(allow bool) {
	if o == nil {
		return
	}
	if allow {
		o.images.Store(allowRemoteImagesKey{}, true)
		return
	}
	o.images.Delete(allowRemoteImagesKey{})
}

// AllowsRemoteImages 报告是否允许在文档预览模式安全拉取 HTTPS 远程图片。
func (o *Options) AllowsRemoteImages() bool {
	if o == nil {
		return false
	}
	v, ok := o.images.Load(allowRemoteImagesKey{})
	b, _ := v.(bool)
	return ok && b
}

// ImageRevision 返回当前 Options 的图片就绪缓存版本号。
func (o *Options) ImageRevision() uint64 {
	if o == nil {
		return 0
	}
	return o.imageRevision.Load()
}

func checkRegularImageFile(resolved string) (string, error) {
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxMarkdownImageBytes {
		return "", os.ErrPermission
	}
	return resolved, nil
}

// FileImagePath 解析 dir 内的相对图片路径并执行防穿越、软链逃逸与常规文件/大小校验。
func FileImagePath(dir, rawURL string) (string, error) {
	if dir == "" || strings.Contains(rawURL, "://") || strings.HasPrefix(rawURL, "data:") {
		return "", os.ErrNotExist
	}
	baseAbs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(baseAbs); evalErr == nil {
		baseAbs = resolved
	}
	raw := filepath.FromSlash(strings.TrimPrefix(rawURL, "file:"))
	if filepath.IsAbs(raw) {
		return "", os.ErrPermission
	}
	resolved, err := filepath.EvalSymlinks(filepath.Clean(filepath.Join(baseAbs, raw)))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(baseAbs, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", os.ErrPermission
	}
	return checkRegularImageFile(resolved)
}

func imageLoaderFromPath(resolveFn func(string) (string, error)) func(string) (ui.ImageSource, error) {
	return func(rawURL string) (ui.ImageSource, error) {
		resolved, err := resolveFn(rawURL)
		if err != nil {
			return nil, err
		}
		return decodeLocalImageFile(resolved)
	}
}

// FileImages 返回仅允许读取 dir 内相对路径图片的 LoadImage 加载器。
func FileImages(dir string) func(url string) (ui.ImageSource, error) {
	return imageLoaderFromPath(func(rawURL string) (string, error) { return FileImagePath(dir, rawURL) })
}

// LocalFileImages 返回支持本机绝对路径与本机软链（受 validate 安全校验）的图片加载器。
func LocalFileImages(dir string, validate func(path string) error) func(url string) (ui.ImageSource, error) {
	return imageLoaderFromPath(func(rawURL string) (string, error) { return LocalFileImagePath(dir, rawURL, validate) })
}

// LocalFileImagePath 解析本机图片路径（相对路径、绝对路径、~/、file:// 与本机软链），
// 经 validate 安全校验后确认其为 ≤20 MiB 常规文件。
func LocalFileImagePath(dir, rawURL string, validate func(path string) error) (string, error) {
	cand := strings.TrimSpace(rawURL)
	if cand == "" || strings.HasPrefix(cand, "data:") || isRemoteImageURL(cand) {
		return "", os.ErrNotExist
	}
	if strings.HasPrefix(strings.ToLower(cand), "file:") {
		if u, err := url.Parse(cand); err == nil && u.Scheme == "file" {
			cand = u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				cand = "//" + u.Host + u.Path
			}
		} else {
			cand = strings.TrimPrefix(cand, "file:")
		}
	} else if strings.Contains(cand, "://") {
		return "", os.ErrNotExist
	}
	if strings.HasPrefix(cand, "~/") || strings.HasPrefix(cand, `~\`) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cand = filepath.Join(home, cand[2:])
		}
	}
	cand = filepath.FromSlash(cand)
	if !filepath.IsAbs(cand) {
		if dir == "" {
			return "", os.ErrNotExist
		}
		baseAbs, err := filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		cand = filepath.Join(baseAbs, cand)
	}
	cand = filepath.Clean(cand)
	if validate != nil && validate(cand) != nil {
		return "", os.ErrPermission
	}
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", err
	}
	if validate != nil && validate(resolved) != nil {
		return "", os.ErrPermission
	}
	return checkRegularImageFile(resolved)
}

func decodeLocalImageFile(resolved string) (ui.ImageSource, error) {
	f, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxMarkdownImageBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxMarkdownImageBytes {
		return nil, os.ErrPermission
	}
	if strings.EqualFold(filepath.Ext(resolved), ".svg") {
		return ui.ParseSVG(data)
	}
	return ui.DecodeBitmap(data)
}

func (st *viewState) syncImages(r *blockRow, j int) {
	in := st.doc.Inlines(j)
	var refs []imageRef
	for k := 0; k < len(in); k = in[k].Next {
		if n := &in[k]; n.Kind == parser.Image {
			refs = append(refs, imageRef{dest: n.Dest, alt: parser.PlainText(in[k+1 : n.Next]), title: n.Title, pending: n.Pending})
		}
	}
	if r.imgs == nil {
		r.imgs = ui.NewSignalFunc(refs, slices.Equal)
		return
	}
	r.imgs.Set(refs)
}

func (st *viewState) imageInfo(rawURL, alt, title string, pending bool) ImageInfo {
	info := ImageInfo{URL: rawURL, Alt: alt, Title: title}
	if pending || rawURL == "" || st.o.LoadImage == nil {
		return info
	}
	o := st.o
	cacheKey := o.ImageScope + "\x00" + rawURL
	value, loaded := o.images.Load(cacheKey)
	if !loaded {
		if o.imageCount.Load() >= maxCachedMarkdownImages {
			o.evictOldestImages(maxCachedMarkdownImages / 4)
		}
		entry := &imageEntry{}
		entry.lastUsed.Store(o.imageClock.Add(1))
		if value, loaded = o.images.LoadOrStore(cacheKey, entry); !loaded {
			o.imageCount.Add(1)
		}
	}
	entry := value.(*imageEntry)
	entry.lastUsed.Store(o.imageClock.Add(1))
	if !loaded {
		load := o.LoadImage
		go func() {
			src, err := load(rawURL)
			entry.mu.Lock()
			entry.src, entry.err, entry.done = src, err, true
			entry.mu.Unlock()
			o.imageRevision.Add(1)
			o.notifyImageChange()
		}()
	}
	entry.mu.Lock()
	info.Source, info.Err = entry.src, entry.err
	done := entry.done
	entry.mu.Unlock()
	switch {
	case info.Source != nil:
		info.State = ImageReady
	case done:
		info.State = ImageFailed
	default:
		info.State = ImageLoading
	}
	return info
}

func (o *Options) evictOldestImages(count int) {
	if count <= 0 {
		return
	}
	type agedKey struct {
		key  any
		used int64
	}
	items := make([]agedKey, 0, maxCachedMarkdownImages)
	o.images.Range(func(k, v any) bool {
		if e, ok := v.(*imageEntry); ok {
			items = append(items, agedKey{key: k, used: e.lastUsed.Load()})
		}
		return true
	})
	if len(items) == 0 {
		return
	}
	slices.SortFunc(items, func(a, b agedKey) int { return cmp.Compare(a.used, b.used) })
	evicted := int32(0)
	for _, it := range items[:min(count, len(items))] {
		if _, existed := o.images.LoadAndDelete(it.key); existed {
			evicted++
		}
	}
	if evicted > 0 {
		if o.imageCount.Add(-evicted) < 0 {
			o.imageCount.Store(0)
		}
		o.imageRevision.Add(1)
	}
}

func (st *viewState) inlineImage(n *parser.Inline, size float32) (InlineObject, bool) {
	info := st.imageInfo(n.Dest, "", n.Title, n.Pending)
	if info.State != ImageReady {
		return InlineObject{}, false
	}
	width, height := ui.ImageSize(info.Source)
	if width <= 0 || height <= 0 {
		return InlineObject{}, false
	}
	if maxH := max(size*4, 1); height > maxH {
		width *= maxH / height
		height = maxH
	}
	src := info.Source
	return InlineObject{Width: width, Height: height, Draw: func(p *ui.Painter, r ui.Rect) { p.Image(src, r, ui.Contain) }}, true
}

func (st *viewState) imagePlaceholder(c *ui.Context, alt string) ui.Element {
	th, label := &st.th, alt
	if label == "" {
		label = stringsForLocale(c.Locale()).Image()
	}
	return ui.Row().Style(style.Padding(th.Em(0.5), th.Em(0.75)), style.Radius(th.Em(0.3)), style.Background(th.CodeBackground)).
		Role(ui.RoleImage).Label(alt).Children(func() { ui.Text(label).Style(style.TextColor(th.Muted), style.FontSize(th.Em(0.875))) })
}

func isRemoteImageURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isHTTPSImageURL(dest string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(dest)), "https://")
}

func (st *viewState) images(c *ui.Context, r *blockRow) {
	th := &st.th
	ui.Row().Style(style.Wrap(true), style.Gap(th.Em(0.5)), style.AlignSelf(style.Stretch)).Children(func() {
		ui.For(r.imgs, func(ref imageRef) imageRef { return ref }, func(ref imageRef) {
			if !ref.pending && isRemoteImageURL(ref.dest) && !(st.o.AllowsRemoteImages() && isHTTPSImageURL(ref.dest)) {
				label := ref.alt
				if label == "" {
					label = ref.dest
				}
				btn := ui.ButtonBase().Style(style.Padding(th.Em(0.35), th.Em(0.65)), style.Radius(th.Em(0.3)), style.Background(th.CodeBackground), style.Cursor(style.CursorPointer)).Label(label).Tooltip(ref.dest)
				if st.o.OnLink != nil {
					btn.OnClick(func() { st.o.OnLink(ref.dest) })
				}
				btn.Children(func() { ui.Text(label).Style(style.TextColor(th.Link), style.FontSize(th.Em(0.875))) })
				return
			}
			ui.DynamicOn(func() ImageState {
				_ = st.imgTick.Get()
				return st.imageInfo(ref.dest, ref.alt, ref.title, ref.pending).State
			}, func(state ImageState) {
				info := st.imageInfo(ref.dest, ref.alt, ref.title, ref.pending)
				if state != ImageReady || info.Source == nil {
					st.imagePlaceholder(c, ref.alt)
					return
				}
				w, h := ui.ImageSize(info.Source)
				renderImg := func() ui.Element {
					is := style.Of(style.MaxWidth(style.Percent(100)), style.Radius(th.Em(0.3)))
					if w > 0 && h > 0 {
						is = style.Of(is, style.Height(style.Auto), style.AspectRatio(w/h))
					}
					im := ui.Image(func() ui.ImageSource { return info.Source }).Fit(ui.Contain).Style(is)
					if ref.title != "" {
						im.Tooltip(ref.title)
					}
					return im
				}
				if st.o.OpenImage != nil {
					ui.ButtonBase().Style(style.Padding(0), style.Cursor(style.CursorPointer), style.MaxWidth(style.Percent(100))).
						Role(ui.RoleImage).Label(ref.alt).OnClick(func() { st.o.OpenImage(info) }).Children(func() { renderImg() })
					return
				}
				img := renderImg().Label(ref.alt)
				if st.o.OnImageClick != nil {
					img.Style(style.Cursor(style.CursorPointer)).OnClick(func() { st.o.OnImageClick(ref.dest, ref.alt) })
				}
			})
		})
	})
}

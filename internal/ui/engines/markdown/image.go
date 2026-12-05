// image.go 负责 Markdown 图片的安全源读取、异步去重缓存和块级图片占位渲染。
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

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// ImageState 是图片源在异步缓存中的状态。
type ImageState uint8

const (
	ImageUnavailable ImageState = iota // 未配置图片加载器
	ImageLoading                       // 异步加载中
	ImageReady                         // 解码完成
	ImageFailed                        // 加载失败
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

const (
	// maxMarkdownImageBytes 限制本地图片单次读盘上限（20 MiB），防止畸形大文件耗尽内存。
	maxMarkdownImageBytes = 20 << 20
	// maxCachedMarkdownImages 限制单个 Options 缓存的本地图片条目数，防止长会话内存无限增长。
	maxCachedMarkdownImages = 64
)

// allowRemoteImagesKey 作为 Options.images 中的私有策略键，避免改动 view.go 即可按渲染场景区分远程图片策略。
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

// FileImagePath resolves a Markdown image URL inside dir and returns its
// real path. It applies the same traversal, symlink, regular-file and size checks
// as FileImages, so a lightbox can reuse the already-validated path.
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

func imageLoaderFromPath(resolve func(string) (string, error)) func(string) (ui.ImageSource, error) {
	return func(rawURL string) (ui.ImageSource, error) {
		resolved, err := resolve(rawURL)
		if err != nil {
			return nil, err
		}
		return decodeLocalImageFile(resolved)
	}
}

// FileImages returns a LoadImage for the files of directory dir.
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

func (st *viewState) imageInfo(c *ui.Context, url, alt, title string, pending bool) ImageInfo {
	return st.imageInfoWithServices(c.Services(), url, alt, title, pending)
}

func (st *viewState) imageInfoWithServices(services ui.Services, url, alt, title string, pending bool) ImageInfo {
	info := ImageInfo{URL: url, Alt: alt, Title: title}
	if pending || url == "" || st.o.LoadImage == nil {
		info.State = ImageUnavailable
		return info
	}
	o := st.o
	cacheKey := o.ImageScope + "\x00" + url
	value, loaded := o.images.Load(cacheKey)
	if !loaded {
		if o.imageCount.Load() >= maxCachedMarkdownImages {
			o.evictOldestImages(maxCachedMarkdownImages / 4)
		}
		entry := &imageEntry{}
		entry.lastUsed.Store(o.imageClock.Add(1))
		value, loaded = o.images.LoadOrStore(cacheKey, entry)
		if !loaded {
			o.imageCount.Add(1)
		}
	}
	entry := value.(*imageEntry)
	entry.lastUsed.Store(o.imageClock.Add(1))
	if !loaded {
		load := st.o.LoadImage
		revision := &st.o.imageRevision // 加载结果只更新发起请求时的缓存，不读取下一帧的视图状态。
		go func() {
			src, err := load(url)
			entry.mu.Lock()
			entry.src, entry.err, entry.done = src, err, true
			entry.mu.Unlock()
			revision.Add(1)
			services.Invalidate()
		}()
	}
	entry.mu.Lock()
	info.Source, info.Err = entry.src, entry.err
	done := entry.done
	entry.mu.Unlock()
	if info.Source != nil {
		info.State = ImageReady
	} else if done {
		info.State = ImageFailed
	} else {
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
	info := st.imageInfoWithServices(st.services, n.Dest, "", n.Title, n.Pending)
	if info.State != ImageReady {
		return InlineObject{}, false
	}
	width, height := ui.ImageSize(info.Source)
	if width <= 0 || height <= 0 {
		return InlineObject{}, false
	}
	maxHeight := max(size*4, 1)
	if height > maxHeight {
		width *= maxHeight / height
		height = maxHeight
	}
	return InlineObject{Width: width, Height: height, Draw: func(p *ui.Painter, r ui.Rect) {
		p.Image(info.Source, r, ui.Contain)
	}}, true
}

func (st *viewState) imagePlaceholder(c *ui.Context, info ImageInfo) ui.Element {
	th := &st.th
	label := info.Alt
	if label == "" {
		label = stringsForLocale(c.Locale()).Image()
	}
	ph := ui.Row(c).Padding(th.Em(0.5), th.Em(0.75)).Radius(th.Em(0.3)).Background(th.CodeBackground)
	ph.Role(ui.RoleImage).Label(info.Alt)
	ph.Children(func() { ui.Text(c, label).TextColor(th.Muted).FontSize(th.Em(0.875)) })
	return ph
}

func isRemoteImageURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

func isHTTPSImageURL(dest string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(dest)), "https://")
}

// images builds a paragraph of images alone: each as large as it is, at
// most as wide as the view, its description showing until it loads.
func (st *viewState) images(c *ui.Context, i int) ui.Element {
	th := &st.th
	in := st.doc.Inlines(i)
	row := ui.Row(c).Wrap().Gap(th.Em(0.5)).AlignSelf(ui.Stretch)
	return row.Children(func() {
		for k := 0; k < len(in); k = in[k].Next {
			n := &in[k]
			if n.Kind != parser.Image {
				continue
			}
			alt, dest := parser.PlainText(in[k+1:n.Next]), n.Dest
			// 对话回复中的远程图（及文档预览中的非 HTTPS 远程图）不自动发外网请求，保留可点击链接胶囊。
			if !n.Pending && isRemoteImageURL(dest) && !(st.o.AllowsRemoteImages() && isHTTPSImageURL(dest)) {
				label := alt
				if label == "" {
					label = dest
				}
				linkBtn := ui.ButtonBase(c.Key("md-remote-img-"+itoa(i)+"-"+itoa(k))).Padding(th.Em(0.35), th.Em(0.65)).Radius(th.Em(0.3)).
					Background(th.CodeBackground).Cursor(ui.CursorPointer).Label(label).Tooltip(dest)
				linkBtn.Children(func() { ui.Text(c, label).TextColor(th.Link).FontSize(th.Em(0.875)) })
				if st.o.OnLink != nil && linkBtn.Clicked() {
					st.o.OnLink(dest)
				}
				continue
			}
			info := st.imageInfo(c, dest, alt, n.Title, n.Pending)
			if info.State != ImageReady {
				st.imagePlaceholder(c, info)
				continue
			}
			w, h := ui.ImageSize(info.Source)
			renderImg := func() ui.Element {
				im := ui.Image(c, info.Source).Radius(th.Em(0.3)).MaxWidthPercent(100)
				if w > 0 && h > 0 {
					im.AspectRatio(w / h)
				}
				if n.Title != "" {
					im.Tooltip(n.Title)
				}
				return im
			}
			if st.o.OpenImage != nil {
				button := ui.ButtonBase(c.Key("md-image-" + itoa(i) + "-" + itoa(k))).Padding(0).Cursor(ui.CursorPointer).Role(ui.RoleImage).Label(alt).MaxWidthPercent(100)
				button.Children(func() { renderImg() })
				if button.Clicked() {
					st.o.OpenImage(info)
				}
				continue
			}
			img := renderImg().Label(alt)
			if st.o.OnImageClick != nil {
				img.Cursor(ui.CursorPointer)
				if img.Clicked() {
					st.o.OnImageClick(dest, alt)
				}
			}
		}
	})
}

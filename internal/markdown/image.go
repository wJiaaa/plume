// image.go 负责 Markdown 图片的安全源读取、异步去重缓存和块级图片占位渲染。
package markdown

import (
	"io"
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
	// ImageUnavailable 表示没有配置图片加载器。
	ImageUnavailable ImageState = iota
	// ImageLoading 表示加载已经开始但尚未完成。
	ImageLoading
	// ImageReady 表示图片源已经解码完成。
	ImageReady
	// ImageFailed 表示加载器返回错误或没有返回可显示的源。
	ImageFailed
)

// ImageInfo 是图片渲染回调需要的只读信息。
// Source 只在 State 为 ImageReady 时有效，Err 只用于诊断，不应直接展示给不可信内容。
type ImageInfo struct {
	URL    string
	Alt    string
	Title  string
	Source ui.ImageSource
	State  ImageState
	Err    error
}

type imageEntry struct {
	mu       sync.Mutex
	src      ui.ImageSource
	err      error
	done     bool
	lastUsed atomic.Int64
}

// maxMarkdownImageBytes 限制本地图片单次读盘上限（20 MiB），防止畸形大文件耗尽内存。
const maxMarkdownImageBytes = 20 << 20

// maxCachedMarkdownImages 限制单个 Options 缓存的本地图片条目数，防止长会话内存无限增长。
const maxCachedMarkdownImages = 64

// ImageRevision 返回当前 Options 的图片就绪缓存版本号，供外部表格测量缓存感知图片异步解码完成。
func (o *Options) ImageRevision() uint64 {
	if o == nil {
		return 0
	}
	return o.imageRevision.Load()
}

// FileImagePath resolves a Markdown image URL inside dir and returns its
// real path. It applies the same traversal, symlink, regular-file and size checks
// as FileImages, so a lightbox can reuse the already-validated path instead of
// opening a second unrestricted file-reading path.
func FileImagePath(dir, url string) (string, error) {
	if dir == "" || strings.Contains(url, "://") || strings.HasPrefix(url, "data:") {
		return "", os.ErrNotExist
	}
	baseAbs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, evalErr := filepath.EvalSymlinks(baseAbs); evalErr == nil {
		baseAbs = resolved
	}
	raw := filepath.FromSlash(strings.TrimPrefix(url, "file:"))
	if filepath.IsAbs(raw) {
		return "", os.ErrPermission
	}
	joined := filepath.Clean(filepath.Join(baseAbs, raw))
	resolved, err := filepath.EvalSymlinks(joined)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(baseAbs, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", os.ErrPermission
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxMarkdownImageBytes {
		return "", os.ErrPermission
	}
	return resolved, nil
}

// FileImages returns a LoadImage for the files of directory dir, which
// paths without a scheme are relative to: PNG, JPEG, GIF, WebP, BMP and
// SVG. Absolute paths, non-regular files, and paths escaping dir are rejected.
func FileImages(dir string) func(url string) (ui.ImageSource, error) {
	return func(url string) (ui.ImageSource, error) {
		resolved, err := FileImagePath(dir, url)
		if err != nil {
			return nil, err
		}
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
}

// imageInfo returns a stable snapshot and starts one asynchronous load for url.
// The loader and Services are captured before the goroutine starts; no frame element
// or Context is retained by the worker.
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

// evictOldestImages 按最近使用序号驱逐最久未用的若干图片条目，避免满容时全量清空正在显示的视口图片。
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
	slices.SortFunc(items, func(a, b agedKey) int {
		if a.used < b.used {
			return -1
		}
		if a.used > b.used {
			return 1
		}
		return 0
	})
	limit := min(count, len(items))
	evicted := int32(0)
	for i := 0; i < limit; i++ {
		if _, existed := o.images.LoadAndDelete(items[i].key); existed {
			evicted++
		}
	}
	if evicted > 0 {
		if next := o.imageCount.Add(-evicted); next < 0 {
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
	return InlineObject{Width: width, Height: height, Depth: 0, Draw: func(p *ui.Painter, r ui.Rect) {
		p.Image(info.Source, r, ui.Contain)
	}}, true
}

// imagePlaceholder builds the same accessible placeholder for pending and failed images.
// A failed image deliberately keeps its alt text rather than exposing an OS error.
func (st *viewState) imagePlaceholder(c *ui.Context, info ImageInfo) ui.Element {
	th := &st.th
	label := info.Alt
	if label == "" {
		label = stringsForLocale(c.Locale()).Image()
	}
	ph := ui.Row(c).Padding(th.em(0.5), th.em(0.75)).Radius(th.em(0.3)).Background(th.CodeBackground)
	ph.Role(ui.RoleImage).Label(info.Alt)
	ph.Children(func() {
		ui.Text(c, label).TextColor(th.Muted).FontSize(th.em(0.875))
	})
	return ph
}

func isRemoteImageURL(dest string) bool {
	lower := strings.ToLower(strings.TrimSpace(dest))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// images builds a paragraph of images alone: each as large as it is, at
// most as wide as the view, its description showing until it loads.
func (st *viewState) images(c *ui.Context, i int) ui.Element {
	th := &st.th
	in := st.doc.Inlines(i)
	row := ui.Row(c).Wrap().Gap(th.em(0.5)).AlignSelf(ui.Stretch)
	return row.Children(func() {
		for k := 0; k < len(in); k = in[k].Next {
			n := &in[k]
			if n.Kind != parser.Image {
				continue
			}
			alt := parser.PlainText(in[k+1 : n.Next])
			dest := n.Dest
			// 远程图默认不自动发外网请求，留可点击链接胶囊供用户主动在浏览器中查看。
			if !n.Pending && isRemoteImageURL(dest) {
				label := alt
				if label == "" {
					label = dest
				}
				linkBtn := ui.ButtonBase(c.Key("md-remote-img-"+itoa(i)+"-"+itoa(k))).Padding(th.em(0.35), th.em(0.65)).Radius(th.em(0.3)).
					Background(th.CodeBackground).Cursor(ui.CursorPointer).Label(label).Tooltip(dest)
				linkBtn.Children(func() { ui.Text(c, label).TextColor(th.Link).FontSize(th.em(0.875)) })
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
			if st.o.OpenImage != nil {
				button := ui.ButtonBase(c.Key("md-image-" + itoa(i) + "-" + itoa(k))).Padding(0).Cursor(ui.CursorPointer).Role(ui.RoleImage).Label(alt).MaxWidthPercent(100)
				button.Children(func() {
					image := ui.Image(c, info.Source).Radius(th.em(0.3)).MaxWidthPercent(100)
					if w > 0 && h > 0 {
						image.AspectRatio(w / h)
					}
					if n.Title != "" {
						image.Tooltip(n.Title)
					}
				})
				if button.Clicked() {
					st.o.OpenImage(info)
				}
				continue
			}
			img := ui.Image(c, info.Source).Radius(th.em(0.3)).MaxWidthPercent(100).Label(alt)
			if w > 0 && h > 0 {
				img.AspectRatio(w / h)
			}
			if n.Title != "" {
				img.Tooltip(n.Title)
			}
			if st.o.OnImageClick != nil {
				img.Cursor(ui.CursorPointer)
				if img.Clicked() {
					st.o.OnImageClick(dest, alt)
				}
			}
		}
	})
}

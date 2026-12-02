package markdown

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// imageEntry is an image loading or loaded.
type imageEntry struct {
	mu   sync.Mutex
	src  ui.ImageSource
	err  error
	done bool
}

// maxMarkdownImageBytes 限制本地图片单次读盘上限（20 MiB），防止畸形大文件耗尽内存。
const maxMarkdownImageBytes = 20 << 20

// maxCachedMarkdownImages 限制单个 Options 缓存的本地图片条目数，防止长会话内存无限增长。
const maxCachedMarkdownImages = 64

// FileImages returns a LoadImage for the files of directory dir, which
// paths without a scheme are relative to: PNG, JPEG, GIF, WebP, BMP and
// SVG. Absolute paths, non-regular files, and paths escaping dir are rejected.
func FileImages(dir string) func(url string) (ui.ImageSource, error) {
	return func(url string) (ui.ImageSource, error) {
		if dir == "" || strings.Contains(url, "://") || strings.HasPrefix(url, "data:") {
			return nil, os.ErrNotExist
		}
		baseAbs, err := filepath.Abs(dir)
		if err != nil {
			return nil, err
		}
		if resolvedBase, err := filepath.EvalSymlinks(baseAbs); err == nil {
			baseAbs = resolvedBase
		}
		raw := filepath.FromSlash(strings.TrimPrefix(url, "file:"))
		if filepath.IsAbs(raw) {
			return nil, os.ErrPermission
		}
		joined := filepath.Clean(filepath.Join(baseAbs, raw))
		resolved, err := filepath.EvalSymlinks(joined)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(baseAbs, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, os.ErrPermission
		}
		info, err := os.Stat(resolved)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxMarkdownImageBytes {
			return nil, os.ErrPermission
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

// image returns the image at url once loaded, starting to load it the
// first time.
func (st *viewState) image(c *ui.Context, url string) ui.ImageSource {
	o := st.o
	if o.LoadImage == nil || url == "" {
		return nil
	}
	v, loaded := o.images.Load(url)
	if !loaded {
		if o.imageCount.Load() >= maxCachedMarkdownImages {
			o.ClearImages()
		}
		v, loaded = o.images.LoadOrStore(url, &imageEntry{})
		if !loaded {
			o.imageCount.Add(1)
		}
	}
	e := v.(*imageEntry)
	if !loaded {
		load, services := o.LoadImage, c.Services()
		go func() {
			src, err := load(url)
			e.mu.Lock()
			e.src, e.err, e.done = src, err, true
			e.mu.Unlock()
			services.Invalidate()
		}()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.src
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
				linkBtn := ui.ButtonBase(c).Padding(th.em(0.35), th.em(0.65)).Radius(th.em(0.3)).
					Background(th.CodeBackground).Cursor(ui.CursorPointer).Label(label).Tooltip(dest)
				linkBtn.Children(func() { ui.Text(c, label).TextColor(th.Link).FontSize(th.em(0.875)) })
				if st.o.OnLink != nil {
					target := dest
					linkBtn.OnClick(func() { st.o.OnLink(target) })
				}
				continue
			}
			// 流式未闭合的图片语法（n.Pending）严禁提前发起读盘，避免每个中间 URL 前缀都派生协程并污染缓存。
			var src ui.ImageSource
			if !n.Pending {
				src = st.image(c, dest)
			}
			if src == nil || n.Pending {
				label := alt
				if label == "" {
					label = stringsForLocale(c.Locale()).Image()
				}
				ph := ui.Row(c).Padding(th.em(0.5), th.em(0.75)).Radius(th.em(0.3)).Background(th.CodeBackground)
				ph.Role(ui.RoleImage).Label(alt)
				ph.Children(func() { ui.Text(c, label).TextColor(th.Muted).FontSize(th.em(0.875)) })
				continue
			}
			img := ui.Image(c, src).Radius(th.em(0.3)).MaxWidthPercent(100).Label(alt)
			var w, h float32
			switch s := src.(type) {
			case *ui.Bitmap:
				iw, ih := s.Size()
				w, h = float32(iw), float32(ih)
			case *ui.SVG:
				w, h = s.Size()
			}
			if w > 0 && h > 0 {
				img.AspectRatio(w / h)
			}
			if n.Title != "" {
				img.Tooltip(n.Title)
			}
			if st.o.OnImageClick != nil {
				targetDest, targetAlt := dest, alt
				img.Cursor(ui.CursorPointer).OnClick(func() {
					st.o.OnImageClick(targetDest, targetAlt)
				})
			}
		}
	})
}

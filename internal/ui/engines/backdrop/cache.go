// cache.go 实现背景图与 7 滤镜离屏烘焙位图的线程安全 LRU 缓存及覆盖层绘制（含 Cover/Tile 与 GIF 动效保留）。
package backdrop

import (
	"fmt"
	"math"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	defaultMaxCacheEntries         = 12
	minTileSize            float32 = 32
	maxTileSize            float32 = 512
	maxTileDrawCount               = 4096
)

// LayerSpec 描述一次背景层渲染所需的完整参数。
type LayerSpec struct {
	Key      string
	RawBytes []byte // 仅在缓存未命中时按需提供；命中后可为 nil
	Fit      Fit
	Strength float32
	Effect   Effect
	Grain    bool
}

type cacheEntry struct {
	key    string
	source ui.ImageSource // 原图或动图（GIF）源，保留动画帧
	bitmap *ui.Bitmap     // 静态/已烘焙位图（用于 Tile 平铺与快速绘制）
	w, h   int
	usedAt uint64
}

// Cache 维护已解码/已烘焙的背景图资源，避免每帧重复解码或重跑滤镜像素运算。
type Cache struct {
	mu      sync.Mutex
	maxSize int
	clock   uint64
	entries map[string]*cacheEntry
}

// NewCache 构造指定容量上限的背景渲染缓存（<=0 时使用默认上限 12）。
func NewCache(maxSize int) *Cache {
	if maxSize <= 0 {
		maxSize = defaultMaxCacheEntries
	}
	return &Cache{
		maxSize: maxSize,
		entries: make(map[string]*cacheEntry, maxSize),
	}
}

// EntryKey 返回按图片标识与滤镜模式组合的缓存键（保动效滤镜复用原图缓存键，减少内存占用）。
func EntryKey(imageKey string, eff Effect) string {
	if PreservesAnimation(eff) {
		return imageKey + "|raw"
	}
	return fmt.Sprintf("%s|%s", imageKey, eff)
}

// Lookup 仅从内存缓存中读取已准备好的绘制资源，不触发任何解码或 I/O。
func (c *Cache) Lookup(imageKey string, eff Effect) (src ui.ImageSource, bmp *ui.Bitmap, w, h int, ok bool) {
	if c == nil || imageKey == "" {
		return nil, nil, 0, 0, false
	}
	k := EntryKey(imageKey, eff)
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, exists := c.entries[k]
	if !exists || ent == nil {
		return nil, nil, 0, 0, false
	}
	c.clock++
	ent.usedAt = c.clock
	return ent.source, ent.bitmap, ent.w, ent.h, true
}

// Prepare 同步解码并按滤镜需求烘焙离屏位图后存入缓存，供后台协程预热或无头测试调用。
func (c *Cache) Prepare(imageKey string, eff Effect, raw []byte) (ui.ImageSource, *ui.Bitmap, error) {
	if len(raw) == 0 {
		return nil, nil, fmt.Errorf("backdrop: empty image bytes")
	}
	if src, bmp, _, _, ok := c.Lookup(imageKey, eff); ok {
		return src, bmp, nil
	}
	var (
		src ui.ImageSource
		bmp *ui.Bitmap
		w   int
		h   int
	)
	if PreservesAnimation(eff) {
		// 优先走 ui.DecodeImage 以完整保留动态 GIF 帧；同时解码静态 Bitmap 供 Tile 平铺兜底。
		if decoded, err := ui.DecodeImage(raw); err == nil && decoded != nil {
			src = decoded
			if b, ok := decoded.(*ui.Bitmap); ok {
				bmp = b
				w, h = b.Size()
			}
		}
		if bmp == nil {
			if b, err := ui.DecodeBitmap(raw); err == nil && b != nil {
				bmp = b
				w, h = b.Size()
				if src == nil {
					src = b
				}
			}
		}
		if src == nil && bmp == nil {
			return nil, nil, fmt.Errorf("backdrop: decode image failed")
		}
	} else {
		img, _, err := DecodeStaticImage(raw)
		if err != nil {
			return nil, nil, err
		}
		baked := BakeEffect(img, eff)
		bmp = ui.NewBitmap(baked)
		src = bmp
		w, h = baked.Bounds().Dx(), baked.Bounds().Dy()
	}

	c.put(EntryKey(imageKey, eff), &cacheEntry{
		key:    EntryKey(imageKey, eff),
		source: src,
		bitmap: bmp,
		w:      w,
		h:      h,
	})
	return src, bmp, nil
}

// Clear 清空全部缓存条目（如重置外观或更换图片后释放显存）。
func (c *Cache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.entries)
	c.mu.Unlock()
}

// Len 返回当前缓存条目数。
func (c *Cache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

func (c *Cache) put(k string, ent *cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.clock++
	ent.usedAt = c.clock
	c.entries[k] = ent
	for len(c.entries) > c.maxSize {
		var oldestKey string
		var oldestTick uint64 = ^uint64(0)
		for ek, ev := range c.entries {
			if ev.usedAt < oldestTick {
				oldestTick = ev.usedAt
				oldestKey = ek
			}
		}
		if oldestKey == "" {
			break
		}
		delete(c.entries, oldestKey)
	}
}

// BuildBackdropOverlay 在当前父容器内挂载一个 IgnoreInput(true) 的绝对定位全铺背景与/或磨砂层，并返回该层元素供外部按主题变化调用 Repaint。
// 必须挂载在内容层之前（底层），绝不拦截鼠标与键盘事件；darkMixFn 仅在 DrawOver 绘制期读取，避免主题渐变期重建节点。
func BuildBackdropOverlay(key string, src ui.ImageSource, bmp *ui.Bitmap, spec LayerSpec, darkMixFn func() float32) ui.Element {
	hasImage := src != nil || bmp != nil
	if !hasImage && !spec.Grain {
		return ui.Element{}
	}
	strength := clamp01f(spec.Strength)
	if strength <= 0 {
		strength = 0.24
	}
	layer := ui.Box().Key(key).Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).IgnoreInput(true)
	if hasImage && spec.Fit != FitTile && src != nil {
		// Cover 模式下优先使用 ui.Image 节点：既支持动图 GIF 逐帧驱动，又支持 GPU 平滑裁剪。
		layer.Children(func() {
			ui.Image(func() ui.ImageSource { return src }).
				Fit(ui.Cover).
				Key(key+"-img").
				Style(
					s.Position(s.Absolute),
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Opacity(strength),
				).
				IgnoreInput(true)
		})
	}
	layer.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		darkMix := float32(0)
		if darkMixFn != nil {
			darkMix = darkMixFn()
		}
		if hasImage && (spec.Fit == FitTile || src == nil) && bmp != nil {
			drawTiledBitmap(painter, r, bmp, strength)
		}
		if hasImage && (spec.Effect == EffectScanlines || spec.Effect == EffectGrid) {
			DrawEffectOverlay(painter, r, spec.Effect, strength, darkMix)
		}
		if spec.Grain {
			DrawGrain(painter, r, darkMix)
		}
	})
	return layer
}

func computeSafeTileSize(bw, bh int, r ui.Rect) (tw, th float32, total int) {
	if bw <= 0 || bh <= 0 || r.W <= 0 || r.H <= 0 {
		return 0, 0, 0
	}
	tw, th = float32(bw), float32(bh)
	// 超大图先按上限等比缩小。
	if tw > maxTileSize || th > maxTileSize {
		scale := maxTileSize / max(tw, th)
		tw *= scale
		th *= scale
	}
	// 超小图（如 1×1）先等比放大到安全下限，并强制双边均不低于 minTileSize（32px）。
	if tw < minTileSize && th < minTileSize {
		scale := minTileSize / max(tw, th)
		tw *= scale
		th *= scale
	}
	tw = max(minTileSize, tw)
	th = max(minTileSize, th)

	cols := int(math.Ceil(float64(r.W) / float64(tw)))
	rows := int(math.Ceil(float64(r.H) / float64(th)))
	if cols*rows > maxTileDrawCount {
		factor := float32(math.Sqrt(float64(cols*rows) / float64(maxTileDrawCount)))
		tw = max(minTileSize, float32(math.Ceil(float64(tw*factor))))
		th = max(minTileSize, float32(math.Ceil(float64(th*factor))))
		cols = int(math.Ceil(float64(r.W) / float64(tw)))
		rows = int(math.Ceil(float64(r.H) / float64(th)))
	}
	return tw, th, min(cols*rows, maxTileDrawCount)
}

func drawTiledBitmap(painter *ui.Painter, r ui.Rect, bmp *ui.Bitmap, opacity float32) {
	if painter == nil || bmp == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	bw, bh := bmp.Size()
	tw, th, _ := computeSafeTileSize(bw, bh, r)
	if tw <= 0 || th <= 0 {
		return
	}
	srcRect := ui.Rect{W: float32(bw), H: float32(bh)}
	tint := s.RGBA(255, 255, 255, opacity)
	painter.Clip(r, 0, func() {
		drawn := 0
		for y := r.Y; y < r.Y+r.H; y += th {
			for x := r.X; x < r.X+r.W; x += tw {
				if drawn >= maxTileDrawCount {
					return
				}
				painter.ImageRegion(bmp, srcRect, ui.Rect{X: x, Y: y, W: tw, H: th}, ui.ImageOptions{Tint: tint})
				drawn++
			}
		}
	})
}

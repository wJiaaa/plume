// image_cache.go 负责 Markdown 图片的异步解码 LRU 缓存、并发去重加载、SetImage 热注入与订阅通知。
package markdown

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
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
	src      ui.ImageSource
	err      error
	state    ImageState
	set      bool
	pinned   bool
	cancel   context.CancelFunc
	views    int
	bytes    int64
	lastUsed int64
}

const (
	maxMarkdownImageBytes       = 20 << 20
	maxMarkdownImageSide        = 1600
	maxMarkdownImageDim         = 16384
	maxMarkdownImagePixels      = 100_000_000
	maxCachedMarkdownImages     = 128
	maxCachedMarkdownImageBytes = 64 << 20
	markdownImageWorkers        = 4
)

var markdownImageSem = make(chan struct{}, markdownImageWorkers)

// ImageCache 承载 Markdown 视图的异步解码图片 LRU 缓存、远程图片开关状态与变更订阅表。
// 内部包含 atomic 与 sync.Mutex 同步原语，仅可按指针共享，严禁值拷贝。
type ImageCache struct {
	allowRemote   atomic.Bool
	mu            sync.Mutex // 条目身份、等待视图、LRU 和字节数一起更新，加载及通知在锁外。
	images        map[string]*imageEntry
	imageBytes    int64
	imageClock    int64
	generation    atomic.Uint64
	imageRevision atomic.Uint64
	imgSubsMu     sync.Mutex
	imgSubs       map[*viewState]func()
}

func cancelFuncs(cancels []context.CancelFunc) {
	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
}

// Clear 清空已缓存的解码图片条目、取消在途加载并唤醒关联视图重新加载。
func (ic *ImageCache) Clear() {
	if ic == nil {
		return
	}
	ic.mu.Lock()
	var cancels []context.CancelFunc
	for _, e := range ic.images {
		if e.cancel != nil {
			cancels = append(cancels, e.cancel)
			e.cancel = nil
		}
	}
	clear(ic.images)
	ic.imageBytes = 0
	ic.generation.Add(1)
	ic.imageRevision.Add(1)
	ic.mu.Unlock()
	// 解锁后再取消在途加载并通知视图，确保新触发的加载看到旧请求已中止且避免锁序耦合。
	cancelFuncs(cancels)
	ic.notifyImageChange()
}

// SetAllowRemote 控制是否在文档预览场景自动拉取 HTTPS 远程图片（默认关闭）。
func (ic *ImageCache) SetAllowRemote(allow bool) {
	if ic == nil || ic.allowRemote.Swap(allow) == allow {
		return
	}
	ic.imageRevision.Add(1)
	ic.notifyImageChange()
}

// AllowsRemote 报告是否允许在文档预览模式安全拉取 HTTPS 远程图片。
func (ic *ImageCache) AllowsRemote() bool {
	return ic != nil && ic.allowRemote.Load()
}

// Revision 返回当前图片缓存的就绪版本号（原子读取，支持跨协程观测）。
func (ic *ImageCache) Revision() uint64 {
	if ic == nil {
		return 0
	}
	return ic.imageRevision.Load()
}

func (ic *ImageCache) subscribeImageChange(st *viewState, fn func()) func() {
	if ic == nil {
		return func() {}
	}
	ic.imgSubsMu.Lock()
	if ic.imgSubs == nil {
		ic.imgSubs = map[*viewState]func(){}
	}
	ic.imgSubs[st] = fn
	ic.imgSubsMu.Unlock()
	return func() {
		ic.imgSubsMu.Lock()
		delete(ic.imgSubs, st)
		ic.imgSubsMu.Unlock()
	}
}

func (ic *ImageCache) notifyImageChange() {
	ic.imgSubsMu.Lock()
	if len(ic.imgSubs) == 0 {
		ic.imgSubsMu.Unlock()
		return
	}
	fns := make([]func(), 0, len(ic.imgSubs))
	for _, fn := range ic.imgSubs {
		fns = append(fns, fn)
	}
	ic.imgSubsMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// entryLocked 只在持有缓存锁时创建或触碰条目，同键的加载和热注入共享一份计费；
// 若触发了 LRU 淘汰，返回的取消函数必须由调用方在解锁后调用。
func (ic *ImageCache) entryLocked(key string) (*imageEntry, []context.CancelFunc) {
	var cancels []context.CancelFunc
	e := ic.images[key]
	if e == nil {
		if ic.images == nil {
			ic.images = make(map[string]*imageEntry)
		}
		if len(ic.images) >= maxCachedMarkdownImages || ic.imageBytes >= maxCachedMarkdownImageBytes {
			cancels = ic.evictOldestImagesLocked(maxCachedMarkdownImages / 4)
		}
		e = &imageEntry{}
		ic.images[key] = e
	}
	ic.imageClock++
	e.lastUsed = ic.imageClock
	return e, cancels
}

func (ic *ImageCache) evictOldestImagesLocked(count int) []context.CancelFunc {
	keys := make([]string, 0, len(ic.images))
	for key, e := range ic.images {
		if e.views > 0 && (e.state == ImageUnavailable || e.state == ImageLoading) {
			continue
		}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil
	}
	slices.SortFunc(keys, func(a, b string) int {
		return cmp.Compare(ic.images[a].lastUsed, ic.images[b].lastUsed)
	})
	var cancels []context.CancelFunc
	for _, key := range keys[:min(count, len(keys))] {
		e := ic.images[key]
		ic.imageBytes -= e.bytes
		if e.cancel != nil {
			cancels = append(cancels, e.cancel)
			e.cancel = nil
		}
		delete(ic.images, key)
	}
	ic.imageRevision.Add(1)
	return cancels
}

func (ic *ImageCache) storeLocked(e *imageEntry, src ui.ImageSource, err error, size int64) []context.CancelFunc {
	ic.imageBytes += size - e.bytes
	e.src, e.err, e.bytes = src, err, size
	e.state = ImageFailed
	if src != nil {
		e.state = ImageReady
	}
	var cancels []context.CancelFunc
	if len(ic.images) > maxCachedMarkdownImages || ic.imageBytes > maxCachedMarkdownImageBytes {
		cancels = ic.evictOldestImagesLocked(maxCachedMarkdownImages / 4)
	}
	ic.imageRevision.Add(1)
	return cancels
}

func (ic *ImageCache) dropCanceledLoad(key string, e *imageEntry) {
	ic.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	if ic.images[key] == e && !e.set && e.state == ImageLoading {
		delete(ic.images, key)
	}
	ic.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (ic *ImageCache) loadImage(ctx context.Context, key, rawURL string, e *imageEntry, load func(context.Context, string) (ui.ImageSource, error)) {
	if ctx.Err() != nil {
		ic.dropCanceledLoad(key, e)
		return
	}
	select {
	case markdownImageSem <- struct{}{}:
	case <-ctx.Done():
		ic.dropCanceledLoad(key, e)
		return
	}
	src, err := func() (src ui.ImageSource, err error) {
		// 先注册释放槽位再注册 panic 恢复（defer 后进先出），保证异常路径也会归还并发槽。
		defer func() { <-markdownImageSem }()
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("markdown image load panic: %v", r)
			}
		}()
		return load(ctx, rawURL)
	}()
	if ctx.Err() != nil {
		ic.dropCanceledLoad(key, e)
		return
	}
	size := estimateImageSourceBytes(src)
	ic.mu.Lock()
	cancel := e.cancel
	e.cancel = nil
	// 清空、淘汰、取消或 SetImage 替换后，同键可能已有新图，旧加载不得计费或发布。
	if ic.images[key] != e || e.set {
		ic.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	evictCancels := ic.storeLocked(e, src, err, size)
	ic.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	cancelFuncs(evictCancels)
	ic.notifyImageChange()
}

// Options 支持值拷贝，不能内嵌锁。只串行化首次跨协程注入与读取缓存指针。
var imageInitMu sync.Mutex

func (o *Options) imageCache(create bool) *ImageCache {
	if o == nil {
		return nil
	}
	imageInitMu.Lock()
	defer imageInitMu.Unlock()
	if create && o.Images == nil {
		o.Images = &ImageCache{}
	}
	return o.Images
}

// ClearImages 清空已缓存的解码图片条目，释放内存并唤醒关联视图重新加载。
func (o *Options) ClearImages() {
	o.imageCache(false).Clear()
}

// SetAllowRemoteImages 控制是否在文档预览场景自动拉取 HTTPS 远程图片（默认关闭）。
func (o *Options) SetAllowRemoteImages(allow bool) {
	o.imageCache(allow).SetAllowRemote(allow)
}

// AllowsRemoteImages 报告是否允许在文档预览模式安全拉取 HTTPS 远程图片。
func (o *Options) AllowsRemoteImages() bool {
	return o.imageCache(false).AllowsRemote()
}

// ImageRevision 返回当前 Options 的图片就绪缓存版本号。
func (o *Options) ImageRevision() uint64 {
	return o.imageCache(false).Revision()
}

func (o *Options) imageCacheKey(rawURL string) string {
	return o.ImageScope + "\x00" + rawURL
}

// SetImage 向共享 o 的 Markdown 视图直接注入已解码图片 src，即使未配置 LoadImage 也会热刷新已挂载视图与后续视图。
// 进行中的 LoadImage 完成后不会覆盖 SetImage 注入的图片；传入 nil 仅遗忘缓存条目供后续视图重载；空 URL 无操作；并发安全。
func (o *Options) SetImage(rawURL string, src ui.ImageSource) {
	if o == nil || rawURL == "" {
		return
	}
	ic := o.imageCache(true)
	key := o.imageCacheKey(rawURL)
	size := estimateImageSourceBytes(src)
	ic.mu.Lock()
	if src == nil {
		var cancel context.CancelFunc
		if e := ic.images[key]; e != nil {
			cancel = e.cancel
			e.cancel = nil
			ic.imageBytes -= e.bytes
			delete(ic.images, key)
		}
		ic.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		return
	}
	e, evictCancels := ic.entryLocked(key)
	prevCancel := e.cancel
	e.cancel = nil
	e.set = true
	storeCancels := ic.storeLocked(e, src, nil, size)
	ic.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	cancelFuncs(evictCancels)
	cancelFuncs(storeCancels)
	ic.notifyImageChange()
}

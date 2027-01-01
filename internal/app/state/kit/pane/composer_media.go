// composer_media.go 定义输入框媒体位图 LRU 缓存、Markdown 图片异步缓存与模型菜单目录视图模型。
package pane

import (
	"cmp"
	"container/list"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

// MediaBitmapEntry 保存 LRU 媒体位图缓存中的单个键值条目及其估算 RGBA 像素字节占用。
type MediaBitmapEntry struct {
	Key   string
	Bmp   *ui.Bitmap
	Bytes int64
}

// MediaBitmapCache 以张数 + 像素字节双重预算 LRU 缓存已解码的会话图片，并记录异步加载/生成中与失败项。
type MediaBitmapCache struct {
	Order       *list.List
	Entries     map[string]*list.Element
	TotalBytes  int64
	Loading     map[string]bool
	Generating  map[string]bool
	Failed      map[string]bool
	Version     *ui.Signal[uint64]
	KeyVersions map[string]*ui.Signal[uint64]
}

// Init 惰性初始化位图缓存内部容器。
func (c *MediaBitmapCache) Init() {
	if c.Order == nil {
		c.Order = list.New()
	}
	if c.Entries == nil {
		c.Entries = map[string]*list.Element{}
	}
	if c.Loading == nil {
		c.Loading = map[string]bool{}
	}
	if c.Generating == nil {
		c.Generating = map[string]bool{}
	}
	if c.Failed == nil {
		c.Failed = map[string]bool{}
	}
	if c.KeyVersions == nil {
		c.KeyVersions = map[string]*ui.Signal[uint64]{}
	}
}

// EnsureVersion 惰性返回媒体位图局部变更版本号信号，供缩略图格局部响应。
func (c *MediaBitmapCache) EnsureVersion() *ui.Signal[uint64] {
	if c.Version == nil {
		c.Version = ui.NewSignal[uint64](0)
	}
	return c.Version
}

// BumpKey 仅唤醒订阅指定单图键的槽位，不触发同屏其他已就绪图片的重算或重建。
func (c *MediaBitmapCache) BumpKey(key string) {
	if c.KeyVersions == nil || key == "" {
		return
	}
	if sig := c.KeyVersions[key]; sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

// Bump 在主线程递增媒体位图版本号信号，驱动等待中的局部缩略图格就地刷新。
func (c *MediaBitmapCache) Bump() {
	if c.Version != nil {
		c.Version.Set(c.Version.Peek() + 1)
	}
}

func estimateBitmapBytes(bmp *ui.Bitmap) int64 {
	if bmp == nil {
		return 0
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return 64 * 1024
	}
	return int64(w) * int64(h) * 4
}

// Get 查找已缓存位图并刷新其在 LRU 链表中的热度顺序。
func (c *MediaBitmapCache) Get(key string) (*ui.Bitmap, bool) {
	if c.Entries == nil {
		return nil, false
	}
	el, ok := c.Entries[key]
	if !ok {
		return nil, false
	}
	c.Order.MoveToFront(el)
	return el.Value.(*MediaBitmapEntry).Bmp, true
}

// Put 写入或更新已解码位图，并在超出张数或默认 64 MiB 像素预算时按 LRU 淘汰最久未用条目。
func (c *MediaBitmapCache) Put(key string, bmp *ui.Bitmap, limit int) {
	c.PutWithBudget(key, bmp, limit, 64<<20)
}

// PutWithBudget 按张数上限与总 RGBA 字节预算写入并淘汰最久未用位图。
func (c *MediaBitmapCache) PutWithBudget(key string, bmp *ui.Bitmap, maxCount int, maxBytes int64) {
	c.Init()
	delete(c.Loading, key)
	delete(c.Failed, key)
	sizeBytes := estimateBitmapBytes(bmp)
	if el, ok := c.Entries[key]; ok {
		ent := el.Value.(*MediaBitmapEntry)
		c.TotalBytes -= ent.Bytes
		ent.Bmp, ent.Bytes = bmp, sizeBytes
		c.TotalBytes += sizeBytes
		c.Order.MoveToFront(el)
	} else {
		el := c.Order.PushFront(&MediaBitmapEntry{Key: key, Bmp: bmp, Bytes: sizeBytes})
		c.Entries[key] = el
		c.TotalBytes += sizeBytes
	}
	for c.Order.Len() > 1 && ((maxCount > 0 && c.Order.Len() > maxCount) || (maxBytes > 0 && c.TotalBytes > maxBytes)) {
		tail := c.Order.Back()
		if tail == nil {
			break
		}
		ent := tail.Value.(*MediaBitmapEntry)
		c.Order.Remove(tail)
		delete(c.Entries, ent.Key)
		delete(c.KeyVersions, ent.Key)
		c.TotalBytes -= ent.Bytes
	}
	if c.TotalBytes < 0 {
		c.TotalBytes = 0
	}
}

// Len 返回当前已缓存位图数量。
func (c *MediaBitmapCache) Len() int {
	return len(c.Entries)
}

const (
	// MaxMarkdownImageCacheEntries 限制灯箱与内联 SVG 异步图片缓存的最大条目数。
	MaxMarkdownImageCacheEntries = 64
	// MaxMarkdownImageCacheBytes 限制灯箱与内联 SVG 异步图片缓存的最大估算像素字节预算（48 MiB）。
	MaxMarkdownImageCacheBytes int64 = 48 << 20
)

func estimateImageSourceBytes(src ui.ImageSource) int64 {
	if src == nil {
		return 0
	}
	if w, h := ui.ImageSize(src); w > 0 && h > 0 {
		return int64(w) * int64(h) * 4
	}
	return 64 * 1024
}

// MarkdownImageEntry 记录单张 Markdown 内嵌图片的异步加载结果与估算字节占用。
type MarkdownImageEntry struct {
	Key     string
	Source  ui.ImageSource
	Bytes   int64
	Loading bool
	Failed  bool
}

// MarkdownImageCache 按工作区路径键以有界 LRU 缓存 Markdown 图片源，避免跨工作区同名图片串用与无限增长。
type MarkdownImageCache struct {
	Order      *list.List
	Entries    map[string]*MarkdownImageEntry
	orderIndex map[string]*list.Element
	TotalBytes int64
	Version    *ui.Signal[uint64]
}

// Init 惰性初始化 Markdown 图片 LRU 缓存容器。
func (c *MarkdownImageCache) Init() {
	if c.Order == nil {
		c.Order = list.New()
	}
	if c.Entries == nil {
		c.Entries = map[string]*MarkdownImageEntry{}
	}
	if c.orderIndex == nil {
		c.orderIndex = map[string]*list.Element{}
	}
}

// Get 查找已缓存或加载中的条目并刷新其 LRU 热度顺序。
func (c *MarkdownImageCache) Get(key string) (*MarkdownImageEntry, bool) {
	if c == nil || c.Entries == nil {
		return nil, false
	}
	entry, ok := c.Entries[key]
	if !ok || entry == nil {
		return nil, false
	}
	if el := c.orderIndex[key]; el != nil && c.Order != nil {
		c.Order.MoveToFront(el)
	}
	return entry, true
}

// BeginLoad 登记一个异步解码中的占位条目，防止并发重复解码并在加载完成前免遭 LRU 驱逐。
func (c *MarkdownImageCache) BeginLoad(key string) *MarkdownImageEntry {
	c.Init()
	entry := c.upsertEntry(key, nil, true, false)
	c.evict(MaxMarkdownImageCacheEntries, MaxMarkdownImageCacheBytes)
	return entry
}

// FinishLoad 仅在当前映射仍指向 expected 时提交异步解码结果，更新像素字节账本并按预算淘汰最久未用条目。
func (c *MarkdownImageCache) FinishLoad(key string, expected *MarkdownImageEntry, src ui.ImageSource, failed bool) {
	if c == nil || expected == nil || c.Entries == nil || c.Entries[key] != expected {
		return
	}
	sizeBytes := estimateImageSourceBytes(src)
	c.TotalBytes += sizeBytes - expected.Bytes
	if c.TotalBytes < 0 {
		c.TotalBytes = 0
	}
	expected.Loading = false
	expected.Source = src
	expected.Failed = failed
	expected.Bytes = sizeBytes
	if el := c.orderIndex[key]; el != nil && c.Order != nil {
		c.Order.MoveToFront(el)
	}
	c.evict(MaxMarkdownImageCacheEntries, MaxMarkdownImageCacheBytes)
}

// Put 同步写入或更新单张 Markdown 图片/SVG 缓存，并按默认条数与字节预算执行 LRU 淘汰。
func (c *MarkdownImageCache) Put(key string, src ui.ImageSource, failed bool) *MarkdownImageEntry {
	return c.PutWithBudget(key, src, failed, MaxMarkdownImageCacheEntries, MaxMarkdownImageCacheBytes)
}

// PutWithBudget 按指定条数与字节预算同步写入或更新条目并淘汰最久未用项。
func (c *MarkdownImageCache) PutWithBudget(key string, src ui.ImageSource, failed bool, maxCount int, maxBytes int64) *MarkdownImageEntry {
	c.Init()
	entry := c.upsertEntry(key, src, false, failed)
	c.evict(maxCount, maxBytes)
	return entry
}

// Len 返回当前已登记的缓存条目数。
func (c *MarkdownImageCache) Len() int {
	if c == nil {
		return 0
	}
	return len(c.Entries)
}

func (c *MarkdownImageCache) upsertEntry(key string, src ui.ImageSource, loading, failed bool) *MarkdownImageEntry {
	sizeBytes := estimateImageSourceBytes(src)
	if existing := c.Entries[key]; existing != nil {
		c.TotalBytes += sizeBytes - existing.Bytes
		if c.TotalBytes < 0 {
			c.TotalBytes = 0
		}
		existing.Key = key
		existing.Source = src
		existing.Bytes = sizeBytes
		existing.Loading = loading
		existing.Failed = failed
		if el := c.orderIndex[key]; el != nil {
			c.Order.MoveToFront(el)
		} else {
			c.orderIndex[key] = c.Order.PushFront(existing)
		}
		return existing
	}
	entry := &MarkdownImageEntry{
		Key:     key,
		Source:  src,
		Bytes:   sizeBytes,
		Loading: loading,
		Failed:  failed,
	}
	c.Entries[key] = entry
	c.orderIndex[key] = c.Order.PushFront(entry)
	c.TotalBytes += sizeBytes
	return entry
}

func (c *MarkdownImageCache) evict(maxCount int, maxBytes int64) {
	if c.Order == nil {
		return
	}
	for c.Order.Len() > 1 && ((maxCount > 0 && len(c.Entries) > maxCount) || (maxBytes > 0 && c.TotalBytes > maxBytes)) {
		var victim *list.Element
		for el := c.Order.Back(); el != nil; el = el.Prev() {
			ent := el.Value.(*MarkdownImageEntry)
			if !ent.Loading {
				victim = el
				break
			}
		}
		if victim == nil {
			break
		}
		ent := victim.Value.(*MarkdownImageEntry)
		c.Order.Remove(victim)
		delete(c.Entries, ent.Key)
		delete(c.orderIndex, ent.Key)
		c.TotalBytes -= ent.Bytes
	}
	if c.TotalBytes < 0 {
		c.TotalBytes = 0
	}
}

// EnsureVersion 惰性返回 Markdown 本地图片/SVG 异步解码版本号信号，供灯箱局部刷新。
func (c *MarkdownImageCache) EnsureVersion() *ui.Signal[uint64] {
	if c.Version == nil {
		c.Version = ui.NewSignal[uint64](0)
	}
	return c.Version
}

// Bump 在主线程递增 Markdown 图片版本号信号，唤醒等待本地图片/SVG 异步解码结果的灯箱。
func (c *MarkdownImageCache) Bump() {
	if c.Version != nil {
		c.Version.Set(c.Version.Peek() + 1)
	}
}

// ComposerModel 是输入框模型菜单里的一个可用模型，来自用户配置的供应商或已启用的外部插件。
type ComposerModel struct {
	// Id 是 `<providerID>/<modelID>`。
	Id               string
	ProviderID       string
	ModelID          string
	Name             string
	Provider         string
	Window           string // 上下文窗口，旧 Plume formatWindow 的写法
	ContextTokens    int
	Api              llm.APIFormat
	BaseURL          string
	ApiKey           string
	MaxOutputTokens  int
	SupportsThinking bool
	ThinkingOptions  []llm.ThinkingOption
	SupportsFastMode bool
	SupportsImages   bool
	SupportsTools    bool
	ImageOutput      bool
	Route            string
	ManagedBy        string

	// 以下字段由插件引擎目录显式填充，驱动微内核能力判定与 UI 呈现（宿主直连模型保持零值）。
	AgentID         string
	PluginID        string
	EngineModelMode pluginapi.EngineModelMode
	EngineCaps      pluginapi.EngineCapabilities
	EngineIcon      string
	NativeTools     []string
}

// EngineMeta 返回用于插件协议层纯值引擎能力与绑定判定的只读元数据视图。
func (m ComposerModel) EngineMeta() pluginapi.EngineModelMeta {
	return pluginapi.EngineModelMeta{
		ID:           m.Id,
		ProviderID:   m.ProviderID,
		ModelID:      m.ModelID,
		API:          string(m.Api),
		BaseURL:      m.BaseURL,
		AgentID:      m.AgentID,
		PluginID:     m.PluginID,
		ModelMode:    m.EngineModelMode,
		Capabilities: m.EngineCaps,
		NativeTools:  m.NativeTools,
	}
}

// HarnessID 返回外部引擎模型的归属引擎标识；原生直连模型返回空串。
func (m ComposerModel) HarnessID() string {
	if !m.EngineMeta().IsExternalEngine() {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}

// ModelSearchEntry 保存菜单目录版本内的搜索词与品牌，模型配置本身只提供输入。
type ModelSearchEntry struct {
	Brand       kit.ModelBrand
	LowerName   string
	NormName    string
	NormModelID string
}

// ModelRailPick 对应 Plume ModelRail 的筛选值："all" | "favourites" | modelBrand。
type ModelRailPick string

const (
	RailPickAll        ModelRailPick = "all"
	RailPickFavourites ModelRailPick = "favourites"
)

// ModelGroup 表示模型菜单中按供应商归类的模型下标分组。
type ModelGroup struct {
	Provider     string
	NormProvider string
	Models       []int
}

// ModelMenuCache 缓存只随模型列表变化的派生结果，避免每帧重复跑 11 条品牌正则和重建分组/冲突 map。
type ModelMenuCache struct {
	Search []ModelSearchEntry
	Valid  bool
	Gen    uint64

	Groups   []ModelGroup
	Clashes  map[string]bool
	Houses   []kit.ModelBrand
	ByHouse  map[kit.ModelBrand][]ModelGroup
	IndexMap map[string]int
}

// VideoThumbMeta 保存单个本地视频抽帧得到的封面位图、自然像素尺寸与总时长。
type VideoThumbMeta struct {
	Bitmap   *ui.Bitmap
	Width    int
	Height   int
	Duration time.Duration
	Loading  bool
	Failed   bool
}

type videoThumbEntry struct {
	key  string
	meta VideoThumbMeta
}

// VideoThumbCache 以有界 LRU 缓存本地视频首帧与尺寸时长，零互斥锁供主线程读写。
type VideoThumbCache struct {
	Order   *list.List
	Entries map[string]*list.Element
	Loading map[string]bool
	Failed  map[string]bool
	Version *ui.Signal[uint64]
}

// Init 惰性初始化视频封面缓存容器。
func (c *VideoThumbCache) Init() {
	if c.Order == nil {
		c.Order = list.New()
	}
	if c.Entries == nil {
		c.Entries = map[string]*list.Element{}
	}
	if c.Loading == nil {
		c.Loading = map[string]bool{}
	}
	if c.Failed == nil {
		c.Failed = map[string]bool{}
	}
}

// EnsureVersion 惰性返回视频封面局部刷新版本号信号。
func (c *VideoThumbCache) EnsureVersion() *ui.Signal[uint64] {
	if c.Version == nil {
		c.Version = ui.NewSignal[uint64](0)
	}
	return c.Version
}

// Bump 递增视频封面版本号信号，唤醒等待首帧的缩略图与内联视频海报。
func (c *VideoThumbCache) Bump() {
	if c.Version != nil {
		c.Version.Set(c.Version.Peek() + 1)
	}
}

// Get 查找已缓存视频封面并刷新 LRU 热度。
func (c *VideoThumbCache) Get(key string) (VideoThumbMeta, bool) {
	if c.Entries == nil {
		return VideoThumbMeta{}, false
	}
	el, ok := c.Entries[key]
	if !ok {
		return VideoThumbMeta{}, false
	}
	c.Order.MoveToFront(el)
	return el.Value.(*videoThumbEntry).meta, true
}

// Put 写入视频封面并在超过上限时按 LRU 淘汰最久未用条目。
func (c *VideoThumbCache) Put(key string, meta VideoThumbMeta, maxCount int) {
	c.Init()
	delete(c.Loading, key)
	delete(c.Failed, key)
	meta.Loading = false
	meta.Failed = false
	if el, ok := c.Entries[key]; ok {
		el.Value.(*videoThumbEntry).meta = meta
		c.Order.MoveToFront(el)
	} else {
		el := c.Order.PushFront(&videoThumbEntry{key: key, meta: meta})
		c.Entries[key] = el
	}
	if maxCount <= 0 {
		maxCount = 96
	}
	for c.Order.Len() > maxCount {
		tail := c.Order.Back()
		if tail == nil {
			break
		}
		ent := tail.Value.(*videoThumbEntry)
		c.Order.Remove(tail)
		delete(c.Entries, ent.key)
	}
}

// MarkFailed 记录无法解码或抽帧失败的视频键，避免重复派发后台任务。
func (c *VideoThumbCache) MarkFailed(key string) {
	c.Init()
	delete(c.Loading, key)
	c.Failed[key] = true
}

// composer_media.go 定义输入框媒体位图 LRU 缓存、Markdown 图片异步缓存与模型菜单目录视图模型。
package pane

import (
	"container/list"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
)

// MediaBitmapEntry 保存 LRU 媒体位图缓存中的单个键值条目。
type MediaBitmapEntry struct {
	Key string
	Bmp *ui.Bitmap
}

// MediaBitmapCache 以固定容量 LRU 缓存已解码的会话图片，并记录异步加载中与失败项。
type MediaBitmapCache struct {
	Order   *list.List
	Entries map[string]*list.Element
	Loading map[string]bool
	Failed  map[string]bool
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
	if c.Failed == nil {
		c.Failed = map[string]bool{}
	}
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

// Put 写入或更新已解码位图，并在超出 limit 时按 LRU 淘汰最久未用条目。
func (c *MediaBitmapCache) Put(key string, bmp *ui.Bitmap, limit int) {
	c.Init()
	delete(c.Loading, key)
	delete(c.Failed, key)
	if el, ok := c.Entries[key]; ok {
		el.Value.(*MediaBitmapEntry).Bmp = bmp
		c.Order.MoveToFront(el)
		return
	}
	el := c.Order.PushFront(&MediaBitmapEntry{Key: key, Bmp: bmp})
	c.Entries[key] = el
	for limit > 0 && c.Order.Len() > limit {
		tail := c.Order.Back()
		if tail == nil {
			break
		}
		c.Order.Remove(tail)
		delete(c.Entries, tail.Value.(*MediaBitmapEntry).Key)
	}
}

// Len 返回当前已缓存位图数量。
func (c *MediaBitmapCache) Len() int {
	return len(c.Entries)
}

// MarkdownImageEntry 记录单张 Markdown 内嵌图片的异步加载结果与状态。
type MarkdownImageEntry struct {
	Source  ui.ImageSource
	Loading bool
	Failed  bool
}

// MarkdownImageCache 按工作区路径键缓存 Markdown 图片源，避免跨工作区同名图片串用。
type MarkdownImageCache struct {
	Entries map[string]*MarkdownImageEntry
}

// ComposerModel 是输入框模型菜单里的一个可用模型，来自用户配置的供应商或 Magpie 网关。
type ComposerModel struct {
	// Id 是 `<providerID>/<modelID>`（Magpie 为 `magpie/<modelID>`）。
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
	SupportsImages   bool
	SupportsTools    bool
	Route            string
	ManagedBy        string

	// 以下字段由 ensureModelMenuCache 按模型目录版本预计算，避免渲染热路径重复跑正则与归一化。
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
	Valid   bool
	Gen     uint64
	Ptr     *ComposerModel
	Count   int
	FirstID string
	LastID  string

	Groups   []ModelGroup
	Clashes  map[string]bool
	Houses   []kit.ModelBrand
	ByHouse  map[kit.ModelBrand][]ModelGroup
	IndexMap map[string]int
}

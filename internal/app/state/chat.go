// chat.go 定义输入框、自动补全、模型目录、附件缓存与工作区文件引用共享状态模型。
package state

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/richinput"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/theme"
	"sync"
	"time"
)

// composerUIState 封装输入框、附件、引文、历史翻阅、Markdown 渲染缓存及按会话索引的 sessionUIStore。
type ComposerUIState struct {
	Input              string
	ComposerField      richinput.State
	InputHandle        ui.Handle
	ComposerHandle     ui.Handle
	Attachments        []PendingAttachment
	AttachmentChips    AttachmentChipSessionState
	NextAttachmentID   int
	MediaBitmaps       MediaBitmapCache
	MarkdownImages     MarkdownImageCache
	Quotes             []DraftQuote
	NextQuoteID        int
	QuotePreviewID     string
	InputHistoryCursor int
	InputHistoryBackup string
	// pendingDraft、pendingDraftSet、pendingFocusEnd、pendingFocus 在下一次构建输入框时写入草稿并调整光标和焦点。
	PendingDraft           string
	PendingDraftSet        bool
	PendingDraftFromPopout bool
	PendingFocusEnd        bool
	PendingFocus           bool
	Ac                     ComposerAutocompleteState
	WelcomeShown           int
	WelcomeScroll          ui.ScrollState
	ComposerArriveAt       time.Time
	Md                     markdown.Options
	BubbleMD               markdown.Options
	ThinkingMD             markdown.Options
	MdBind                 MdOptionBinding
	BubbleMDBind           MdOptionBinding
	ThinkingMDBind         MdOptionBinding
	MdTheme                *markdown.Theme
	BubbleMDTheme          *markdown.Theme
	ThinkingMDTheme        *markdown.Theme
	MdThemeKey             MdThemeKey
	MdAnimPalKey           MdAnimPaletteKey
	MdAnimPal              theme.Palette
	MdAnimPalValid         bool
	MdTableWrap            map[string]bool
	FileExistCache         map[string]WorkspacePathKind
	FileExistCWD           string
	FileRefCache           WorkspaceFileRefCache
	ExtFileExistCache      map[string]WorkspacePathKind
	MediaGCMu              sync.Mutex
	MediaGCRunning         bool
	MediaGCPending         bool
	MediaGCKeep            map[string]bool
	DraftModelID           string
	DraftThinkingEffort    string
	SessionModelPersistGen map[string]int
	SessionUIStore         map[string]*SessionUIEntry
}

type MdAnimPaletteKey struct {
	Q        float32
	Accent   ui.Color
	Contrast float64
	Base     theme.BaseColors
}

type MdThemeKey struct {
	Palette        theme.Palette
	UiFont         string
	CodeFont       string
	FontSize       float32
	CodeFontSize   float32
	CodeLineHeight float32
	CodeLightTheme string
	CodeDarkTheme  string
	InlineCode     codetheme.InlineSpec
}

const FileRefCacheLimit = 512

// workspaceFileRefCache 在 UI 线程按 (cwd, 索引版本, 当前会话触达文件数) 缓存 Markdown 文件签解析结果，
// 避免每帧渲染链接与行内代码时反复加索引锁、调 filepath.Abs 与重复解码路径。
type WorkspaceFileRefCache struct {
	Cwd       string
	Rev       uint64
	SessionID string
	Touched   int
	Entries   map[string]WorkspaceFileRef
}

func (c *WorkspaceFileRefCache) Reset() {
	c.Cwd = ""
	c.Rev = 0
	c.SessionID = ""
	c.Touched = 0
	c.Entries = nil
}

func (c *WorkspaceFileRefCache) Lookup(cwd string, rev uint64, sessionID string, touched int, raw string) (WorkspaceFileRef, bool) {
	if c.Entries == nil || c.Cwd != cwd || c.Rev != rev || c.SessionID != sessionID || c.Touched != touched {
		return WorkspaceFileRef{}, false
	}
	ref, ok := c.Entries[raw]
	return ref, ok
}

func (c *WorkspaceFileRefCache) Store(cwd string, rev uint64, sessionID string, touched int, raw string, ref WorkspaceFileRef) {
	if c.Entries == nil || c.Cwd != cwd || c.Rev != rev || c.SessionID != sessionID || c.Touched != touched {
		c.Cwd = cwd
		c.Rev = rev
		c.SessionID = sessionID
		c.Touched = touched
		c.Entries = make(map[string]WorkspaceFileRef, 32)
	}
	if len(c.Entries) >= FileRefCacheLimit {
		clear(c.Entries)
	}
	c.Entries[raw] = ref
}

type FileCandidatesMenuState struct {
	Raw        string
	Line       int
	Candidates []string
}

type WorkspaceFileRef struct {
	AbsPath    string
	RelPath    string
	Written    string
	Cwd        string
	Line       int
	EndLine    int
	IsDir      bool
	External   bool
	Candidates []string
	Choices    []WorkspacePathMatch
	Ok         bool
}

func (ref WorkspaceFileRef) WithChoice(choice WorkspacePathMatch) WorkspaceFileRef {
	ref.AbsPath = choice.AbsPath
	ref.RelPath = choice.RelPath
	ref.IsDir = choice.Kind == WorkspacePathDir
	ref.Choices = nil
	return ref
}

// workspacePathKind 是磁盘上一个路径的样子，文件签按它决定画文件还是文件夹。
type WorkspacePathKind int

const (
	WorkspacePathMissing WorkspacePathKind = iota
	WorkspacePathFile
	WorkspacePathDir
)

type WorkspacePathMatch struct {
	AbsPath string
	RelPath string
	Kind    WorkspacePathKind
}

// mdOptionBinding 复用挂载在固定 markdown.Options 上的回调闭包，
// 避免每帧每条消息重复分配 10 个堆闭包及逃逸 1.2KB 的 palette 值。
type MdOptionBinding struct {
	Bound        bool
	P            theme.Palette
	Cwd          string
	MsgID        int
	Msgs         locales.Messages
	Svc          ui.Services
	Opts         *markdown.Options
	OpenImageFn  func(markdown.ImageInfo)
	LoadImageDir string
	LoadImageFn  func(url string) (ui.ImageSource, error)
}

type ComposerTriggerKind uint8

const (
	TriggerNone ComposerTriggerKind = iota
	TriggerSlash
	TriggerAt
	TriggerDollar
)

type ComposerTrigger struct {
	Kind      ComposerTriggerKind
	StartRune int
	EndRune   int
	Query     string
}

type AcItemKind uint8

const (
	AcKindCommand AcItemKind = iota
	AcKindClear
	AcKindManage
	AcKindFile
	AcKindDir
	AcKindSession
	AcKindPickFile
	AcKindSkill
)

type AcItem struct {
	Id          string
	GroupKey    string
	Group       string
	Kind        AcItemKind
	Title       string
	Subtitle    string
	Badge       string
	Insert      string
	CommandName string
	SessionID   string
	CommandPath string
	SkillPath   string
	Icon        *ui.SVG
}

type AcFileEntry struct {
	Rel       string
	Abs       string
	IsDir     bool
	RootLabel string
}

type LocalSkill struct {
	Name        string
	Description string
	Path        string
	SourceKind  string
}

type AcItemsCacheKey struct {
	Trig          ComposerTrigger
	FileCacheGen  int
	ExtCacheGen   int
	Locale        string
	CurrentID     string
	SessionsSig   uint64
	TouchedSig    uint64
	MCPPromptsSig uint64
	NowMin        int64
	FilesLen      int
	CommandsLen   int
	SkillsLen     int
}

type ComposerAutocompleteState struct {
	Open           bool
	SlashWasActive bool
	Expanding      bool
	Trigger        ComposerTrigger
	Dismissed      ComposerTrigger
	Items          []AcItem
	Active         int
	LastTriggerKey string
	Scroll         ui.ScrollState
	PendingCursor  int

	// 帧间触发词与候选列表缓存：输入、光标与数据源版本号不变时直接复用，避免每帧对 2500 文件重排。
	CachedTrigValid  bool
	CachedTrigInput  string
	CachedTrigCursor int
	CachedTrig       ComposerTrigger
	CachedItemsValid bool
	CachedItemsKey   AcItemsCacheKey

	// 异步扫描缓存：按工作区和额外源目录键缓存，避免每帧触碰磁盘。
	FileCacheKey     string
	FileCacheAt      time.Time
	FileCacheLoading bool
	FileCacheGen     int
	Files            []AcFileEntry

	ExtCacheKey     string
	ExtCacheAt      time.Time
	ExtCacheLoading bool
	ExtCacheGen     int
	Commands        []commands.DiskCommand
	Skills          []LocalSkill
}

// composerModel 是输入框模型菜单里的一个可用模型，来自用户配置的供应商或 Magpie 网关（见 app.rebuildModels）。
type ComposerModel struct {
	// id 是 `<providerID>/<modelID>`（Magpie 为 `magpie/<modelID>`）。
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

// modelRailPick 对应 Plume ModelRail 的筛选值："all" | "favourites" | modelBrand。
type ModelRailPick string

const (
	RailPickAll        ModelRailPick = "all"
	RailPickFavourites ModelRailPick = "favourites"
)

type ModelGroup struct {
	Provider     string
	NormProvider string
	Models       []int
}

// modelMenuCache 缓存只随模型列表变化的派生结果，避免每帧重复跑 11 条品牌正则和重建分组/冲突 map。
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

// markdownImageSourceState 通过 workspace 路径键的异步缓存读取 Markdown 图片，
// 保留 SVG 源并避免不同 workspace 的同名文件互相串用。

// CurrentComposerModel 按越界安全下标返回候选模型条目。
func (a *App) CurrentComposerModel(idx int) ComposerModel {
	if len(a.Models) == 0 {
		return ComposerModel{}
	}
	if idx < 0 || idx >= len(a.Models) {
		idx = 0
	}
	return a.Models[idx]
}

// ActiveModel 返回当前选中的模型；无可用模型时 ok 为 false。
func (a *App) ActiveModel() (ComposerModel, bool) {
	if len(a.Models) == 0 {
		return ComposerModel{}, false
	}
	return a.CurrentComposerModel(a.ModelIdx), true
}

// ModelIndexByID 返回模型 ID 在当前可选模型切片中的下标，未找到返回 -1。
func (a *App) ModelIndexByID(id string) int {
	for i, m := range a.Models {
		if m.Id == id {
			return i
		}
	}
	return -1
}

// IsModelStarred 判断指定模型是否已被收藏。
func (a *App) IsModelStarred(id string) bool {
	for _, s := range a.Prefs.StarredModels {
		if s == id {
			return true
		}
	}
	return false
}

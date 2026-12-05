// chat.go 聚合 App 嵌入的输入框/多窗格状态、state/kit/pane 透明类型别名与模型及窗格访问方法。
package state

import "plume/internal/app/state/kit/pane"

// ComposerUIState 封装窗口级输入框与跨窗格共享缓存状态，同时挂接多窗格管理器 Panes。
type ComposerUIState struct {
	pane.SharedComposerCaches
	pane.ComposerDraftState
	pane.PaneMarkdownState

	InputHistoryCursor int
	Ac                 ComposerAutocompleteState
	SessionUIStore     map[string]*SessionUIEntry
	Panes              pane.Manager
}

// 透明转导出 state/kit/pane 类型，保持全仓既有调用零破坏兼容。
type (
	ChatPane                   = pane.ChatPane
	MdAnimPaletteKey           = pane.MdAnimPaletteKey
	MdThemeKey                 = pane.MdThemeKey
	WorkspaceFileRefCache      = pane.WorkspaceFileRefCache
	FileCandidatesMenuState    = pane.FileCandidatesMenuState
	WorkspaceFileRef           = pane.WorkspaceFileRef
	WorkspacePathKind          = pane.WorkspacePathKind
	WorkspacePathMatch         = pane.WorkspacePathMatch
	MdOptionBinding            = pane.MdOptionBinding
	PendingAttachment          = pane.PendingAttachment
	AttachmentChipSessionState = pane.AttachmentChipSessionState
	MediaBitmapEntry           = pane.MediaBitmapEntry
	MediaBitmapCache           = pane.MediaBitmapCache
	MarkdownImageEntry         = pane.MarkdownImageEntry
	MarkdownImageCache         = pane.MarkdownImageCache
	DraftQuote                 = pane.DraftQuote
	ComposerTriggerKind        = pane.ComposerTriggerKind
	ComposerTrigger            = pane.ComposerTrigger
	AcItemKind                 = pane.AcItemKind
	AcItem                     = pane.AcItem
	AcFileEntry                = pane.AcFileEntry
	LocalSkill                 = pane.LocalSkill
	AcItemsCacheKey            = pane.AcItemsCacheKey
	ComposerAutocompleteState  = pane.ComposerAutocompleteState
	ComposerModel              = pane.ComposerModel
	ModelRailPick              = pane.ModelRailPick
	ModelGroup                 = pane.ModelGroup
	ModelMenuCache             = pane.ModelMenuCache
)

const (
	FileRefCacheLimit     = pane.FileRefCacheLimit
	FileRefCacheSlotLimit = pane.FileRefCacheSlotLimit
	WorkspacePathMissing  = pane.WorkspacePathMissing
	WorkspacePathFile     = pane.WorkspacePathFile
	WorkspacePathDir      = pane.WorkspacePathDir
	TriggerNone           = pane.TriggerNone
	TriggerSlash          = pane.TriggerSlash
	TriggerAt             = pane.TriggerAt
	TriggerDollar         = pane.TriggerDollar
	AcKindCommand         = pane.AcKindCommand
	AcKindClear           = pane.AcKindClear
	AcKindManage          = pane.AcKindManage
	AcKindFile            = pane.AcKindFile
	AcKindDir             = pane.AcKindDir
	AcKindSession         = pane.AcKindSession
	AcKindPickFile        = pane.AcKindPickFile
	AcKindSkill           = pane.AcKindSkill
	RailPickAll           = pane.RailPickAll
	RailPickFavourites    = pane.RailPickFavourites
)

// EnsurePanes 惰性初始化窗格管理器，并在单屏模式下与 CurrentID、StageW 保持同步无回归。
func (a *App) EnsurePanes() *pane.Manager {
	if a == nil {
		return nil
	}
	a.Panes.EnsureInit()
	if !a.Panes.IsSplit() && a.Panes.Primary != nil {
		a.Panes.Primary.SessionID = a.CurrentID
		a.Panes.Primary.StageW = a.ChatSplit.StageW
	}
	return &a.Panes
}

// ActivePane 返回当前获得焦点的聊天窗格。
func (a *App) ActivePane() *pane.ChatPane {
	if m := a.EnsurePanes(); m != nil {
		return m.Active()
	}
	return nil
}

// Pane 按窗格 ID 返回对应的聊天窗格，不存在时返回 nil。
func (a *App) Pane(id string) *pane.ChatPane {
	if m := a.EnsurePanes(); m != nil {
		return m.PaneByID(id)
	}
	return nil
}

// ActiveSessionID 返回当前激活窗格的会话 ID；单屏模式等价于 CurrentID。
func (a *App) ActiveSessionID() string {
	if p := a.ActivePane(); p != nil {
		return p.SessionID
	}
	if a == nil {
		return ""
	}
	return a.CurrentID
}

// ViewForPane 返回目标窗格绑定的 SessionView；非空 SessionID 严格查 Views 防双屏串会话，空 ID 返回 Draft。
func (a *App) ViewForPane(cp *ChatPane) *SessionView {
	if a == nil {
		return nil
	}
	if cp == nil {
		return a.CurrentView()
	}
	if cp.SessionID != "" {
		return a.Views[cp.SessionID]
	}
	return a.Draft
}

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

// OpenPluginRailPage 打开指定插件活动栏独立页，并同步收起扩展中心页、设置弹窗与临时浮层。
func (a *App) OpenPluginRailPage(pageID string) {
	if a == nil {
		return
	}
	a.ActivePluginRailPage = pageID
	if pageID == "" {
		return
	}
	a.SettingsOpen = false
	a.CmdKOpen = false
	a.CloseTransientPopovers()
	a.AgentRuntime.LeaveExtensions()
}

// LeavePluginRailPage 退出当前插件活动栏独立页并回到聊天视图。
func (a *App) LeavePluginRailPage() {
	if a != nil {
		a.ActivePluginRailPage = ""
	}
}

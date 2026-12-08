// chat.go 聚合 App 嵌入的输入框/多窗格状态、state/kit/pane 透明类型别名与模型及窗格访问方法。
package state

import (
	"strings"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	envreg "plume/internal/app/state/environment/registry"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
)

// ComposerUIState 封装窗口级输入框与跨窗格共享缓存状态，同时挂接多窗格管理器 Panes。
type ComposerUIState struct {
	pane.SharedComposerCaches
	pane.ComposerDraftState
	pane.PaneMarkdownState

	InputHistoryCursor int
	Ac                 ComposerAutocompleteState
	SessionUIStore     map[string]*SessionUIEntry
	Panes              pane.Manager
	VisibleChildPanes  []*ChatPane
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
	a.Composer.Panes.EnsureInit()
	if !a.Composer.Panes.IsSplit() && a.Composer.Panes.Primary != nil {
		a.Composer.Panes.Primary.SessionID = a.CurrentID
		a.Composer.Panes.Primary.StageW = a.ChatSplit.StageW
		a.Composer.Panes.Primary.StageH = a.ChatSplit.StageH
	}
	return &a.Composer.Panes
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

// ResetVisibleChildPanes 在主窗口每帧渲染开始时清空可见可写子窗格登记表，避免隐藏或只读面板残留旧坐标。
func (a *App) ResetVisibleChildPanes() {
	if a == nil {
		return
	}
	a.Composer.VisibleChildPanes = a.Composer.VisibleChildPanes[:0]
}

// RegisterVisibleChildPane 登记当前帧停靠在主窗口内可见且可写的 ModeChild 窗格，供窗口级文件拖放命中检测。
func (a *App) RegisterVisibleChildPane(cp *ChatPane) {
	if a == nil || cp == nil || !cp.IsChild() {
		return
	}
	for _, existing := range a.Composer.VisibleChildPanes {
		if existing == cp || (cp.ID != "" && existing.ID == cp.ID) {
			return
		}
	}
	a.Composer.VisibleChildPanes = append(a.Composer.VisibleChildPanes, cp)
}

// ChildPaneAtPoint 返回主窗口中包含坐标 (x, y) 的可见可写子窗格；未命中时返回 nil。
func (a *App) ChildPaneAtPoint(x, y float32) *ChatPane {
	if a == nil {
		return nil
	}
	for i := len(a.Composer.VisibleChildPanes) - 1; i >= 0; i-- {
		cp := a.Composer.VisibleChildPanes[i]
		if cp == nil {
			continue
		}
		r := cp.PaneRect
		if r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H {
			return cp
		}
	}
	return nil
}

// ChildPaneWithinRect 返回中心点落在给定面板容器矩形内的首个可见可写子窗格，未命中返回 nil。
func (a *App) ChildPaneWithinRect(container ui.Rect) *ChatPane {
	if a == nil || container.W <= 0 || container.H <= 0 {
		return nil
	}
	for i := len(a.Composer.VisibleChildPanes) - 1; i >= 0; i-- {
		cp := a.Composer.VisibleChildPanes[i]
		if cp == nil {
			continue
		}
		r := cp.PaneRect
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		if cx >= container.X && cx <= container.X+container.W && cy >= container.Y && cy <= container.Y+container.H {
			return cp
		}
	}
	return nil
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
	a.Overlays.ActivePluginRailPage = pageID
	if pageID == "" {
		a.Signals.Notify(kit.DomainOverlays, kit.DomainLayout, kit.DomainSidebar)
		return
	}
	a.Settings.SettingsOpen = false
	a.Overlays.CmdKOpen = false
	a.CloseTransientPopovers()
	a.AgentRuntime.LeaveExtensions()
	a.Signals.Notify(kit.DomainOverlays, kit.DomainLayout, kit.DomainSidebar)
}

// LeavePluginRailPage 退出当前插件活动栏独立页并回到聊天视图。
func (a *App) LeavePluginRailPage() {
	if a != nil {
		a.Overlays.ActivePluginRailPage = ""
		a.Signals.Notify(kit.DomainOverlays, kit.DomainLayout, kit.DomainSidebar)
	}
}

// EnsurePane 惰性初始化并返回独立会话窗口绑定的 ModePopout 聊天窗格。
func (sw *SessionPopoutWindow) EnsurePane() *ChatPane {
	if sw == nil {
		return nil
	}
	wantID := pane.PopoutPrefix + sw.SessionID
	if sw.Pane == nil {
		sw.Pane = pane.NewChatPane(wantID, pane.ModePopout)
	}
	if sw.Pane.ID == "" || (sw.SessionID != "" && sw.Pane.ID == pane.PopoutPrefix) {
		sw.Pane.ID = wantID
	}
	sw.Pane.Mode = pane.ModePopout
	sw.Pane.SessionID = sw.SessionID
	return sw.Pane
}

// IsPopoutPaneID 判断窗格 ID 是否归属任意独立会话弹出窗口。
func (a *App) IsPopoutPaneID(id string) bool {
	if pane.IsPopoutID(id) {
		return true
	}
	if a == nil || id == "" {
		return false
	}
	for _, sw := range a.Panels.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.ID == id {
			return true
		}
	}
	return false
}

// PopoutWindowForPane 按窗格 ID 查找对应的独立会话窗口，未命中返回 nil。
func (a *App) PopoutWindowForPane(paneID string) *SessionPopoutWindow {
	if a == nil || paneID == "" {
		return nil
	}
	for _, sw := range a.Panels.SessionWindows {
		if sw != nil && sw.Pane != nil && sw.Pane.ID == paneID {
			return sw
		}
	}
	return nil
}

// EnvCardStateFor 返回目标窗格对应的环境卡片状态：独立会话窗独占 sw.EnvCard，主窗口共享 a.EnvCard。
func (a *App) EnvCardStateFor(cp *ChatPane) *envview.State {
	if a == nil {
		return nil
	}
	if cp != nil && cp.IsPopout() {
		if sw := a.PopoutWindowForPane(cp.ID); sw != nil {
			return &sw.EnvCard
		}
	}
	return &a.Overlays.EnvCard
}

// EnvRuntimeStateFor 返回目标窗格对应的环境卡片分节瞬态（脚本菜单开关与锚点句柄），避免多窗口互串。
func (a *App) EnvRuntimeStateFor(cp *ChatPane) *envreg.RuntimeState {
	if a == nil {
		return nil
	}
	if cp != nil && cp.IsPopout() {
		if sw := a.PopoutWindowForPane(cp.ID); sw != nil {
			return &sw.EnvRuntime
		}
	}
	return &a.AgentRuntime.EnvRuntime
}

// HasPopoutModalOpen 判断指定独立会话窗格当前是否存在模态确认框或图片灯箱。
func (a *App) HasPopoutModalOpen(paneID string) bool {
	if a == nil || paneID == "" {
		return false
	}
	if a.Overlays.Lightbox != nil && a.Overlays.Lightbox.PaneID == paneID {
		return true
	}
	return a.Overlays.TargetPaneID == paneID && (a.Overlays.FullAccessConfirm || a.Overlays.RetryConfirm || a.Overlays.RevertConfirm != nil ||
		a.AgentRuntime.Workflow.RevertModal != nil || a.AgentRuntime.Workflow.UndoConfirm != nil ||
		a.SessionList.Rename != nil || a.SessionList.ConfirmDelete != nil)
}
func (a *App) closePopoutTransientPopovers() {
	if a == nil {
		return
	}
	for _, sw := range a.Panels.SessionWindows {
		if sw == nil {
			continue
		}
		if sw.Pane != nil {
			sw.Pane.Composer.Ac.Open, sw.Pane.Composer.QuotePreviewID = false, ""
		}
		sw.EnvCard.CloseTransient()
		sw.EnvRuntime.CloseMenus()
		sw.Viewport.SelQuote.Dismiss()
	}
}

// ResolveMessageModel 解析指定消息或当前会话实际使用的模型 ID 与展示名，供思考/运行行动态展示对应厂商微动效图标。
func (a *App) ResolveMessageModel(cp *ChatPane, view *SessionView, msgs ...*ChatMessage) (modelID, displayName string) {
	pick := func(id string) (string, string) {
		if id = strings.TrimSpace(id); id != "" && a != nil {
			if idx := a.ModelIndexByID(id); idx >= 0 {
				return id, a.Models[idx].Name
			}
		}
		return id, ""
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && strings.TrimSpace(msgs[i].ModelID) != "" {
			return pick(msgs[i].ModelID)
		}
	}
	if cp != nil && strings.TrimSpace(cp.Composer.DraftModelID) != "" {
		return pick(cp.Composer.DraftModelID)
	}
	if a != nil {
		if m, ok := a.ActiveModel(); ok && strings.TrimSpace(m.Id) != "" {
			return m.Id, m.Name
		}
		if strings.TrimSpace(a.Prefs.Model) != "" {
			return pick(a.Prefs.Model)
		}
	}
	if view != nil {
		for i := len(view.Messages) - 1; i >= 0; i-- {
			if m := view.Messages[i]; m != nil && strings.TrimSpace(m.ModelID) != "" {
				return pick(m.ModelID)
			}
		}
	}
	return "", ""
}

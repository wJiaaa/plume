// types.go 定义原生侧边聊天叶子面板的标识常量、窗格选项、单标签私有主线程运行态 TabState
// 以及面向宿主协作模块与 Prefs 的窄 Host 契约（零 pluginapi、零 sync.Mutex、零 ui.Memo 字段）。
package sidechat

import (
	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
)

const (
	// PluginID 是侧边聊天原生协作模块的稳定标识。
	PluginID = "plume.side-chat"
	// PanelKind 标识右侧多标签面板与独立副窗中的原生侧边聊天叶子类型。
	PanelKind = "side-chat"
)

// PaneOptions 可选传入外层面板框架提供的响应式显隐与尺寸读口。
type PaneOptions struct {
	Shown  ui.Reader[bool]
	Width  ui.Reader[float32]
	Height ui.Reader[float32]
}

// CloseConfirmState 描述单个侧聊标签或独立副窗待确认关闭的纯值弹窗状态。
type CloseConfirmState struct {
	Open      bool
	TabID     int
	SessionID string
	Title     string
	Detail    string
}

// TabState 持有单个原生侧聊面板标签的私有主线程运行态（零互斥锁，严禁持有 ui.Memo）。
type TabState struct {
	ID             int
	Owner          statewf.PanelOwnerKey
	ChildSessionID string
	Title          string
	TabIndex       int
	Visible        bool
	MountSeq       uint64
	PendingQuotes  []collabdata.SideChatQuote
	CloseConfirm   CloseConfirmState
	LastError      string
	// 轻量非响应式唤醒钩子：由当前已挂载视图登记，卸载时按归属代际校验置空。
	onStateChange func()
	onStateOwner  uint64
}

// Deps 汇集原生侧聊叶子面板与宿主协作模块、ChildPane 及 Prefs 交互的窄回调契约。
type Deps struct {
	// WatchLocal 订阅宿主侧聊状态变更通知，返回幂等取消函数。
	WatchLocal func(c *ui.Context, fn func()) func()
	// Snapshot 读取指定侧聊标签当前的纯值面板快照（零 pluginapi / 零 KV 重复状态）。
	Snapshot func(tabID int, parentID, childID string) collabdata.SideChatPanelSnapshot
	// BuildChild 挂载绑定了 childSessionID 的原生子对话窗格，并通过 aboveComposer 渲染 TaskStrip；
	// 返回 false 表示子会话已失效或归属校验未通过，由面板视图回退为空态与新建入口（杜绝静默白屏）。
	BuildChild func(ref statewf.PanelTabRef, childSessionID string, aboveComposer func()) bool
	// BuildPendingComposer 在尚未绑定子会话时挂载零焦点占位输入框（对接 composer.BuildPendingChildComposer）。
	BuildPendingComposer func()
	// AddChildQuote 向已挂载的侧聊子会话输入框注入结构化引文芯片，返回是否已接管展示。
	AddChildQuote func(tabID int, childSessionID, quoteText, fromRole string) bool
	// RefillChildDraft 在用户从 TaskStrip 撤回排队任务时将原指令回填到侧聊输入框。
	RefillChildDraft func(tabID int, childSessionID, draftText string) bool
	// CreateSideChat 创建新的侧聊子会话并异步返回其会话 ID。
	CreateSideChat func(parentID, initialPrompt string, done func(childSessionID string, err error))
	// DeleteSideChat 删除指定侧聊子会话并清理底层 SQLite 记录。
	DeleteSideChat func(childSessionID string, done func(err error))
	// SideSessionHasMessages 报告指定侧聊子会话是否已有消息，用于关闭前确认守卫。
	SideSessionHasMessages func(childSessionID string) bool
	// ConfirmCloseEnabled 读取宿主 Prefs 的「关闭非空侧聊标签前确认」开关（nil 视为 true）。
	ConfirmCloseEnabled func() bool
	// SetConfirmCloseEnabled 将用户勾选的「不再提醒」偏好直接写回宿主 Prefs。
	SetConfirmCloseEnabled func(enabled bool) error
	// DispatchAction 执行 TaskStrip 发起的任务条动作（run_now / withdraw / cancel / retry / dismiss）。
	DispatchAction func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error))
	// OpenNewTab 响应窗格内快捷键新开一个顶层侧聊标签。
	OpenNewTab func(parentID string)
	// RequestClosePanelTab 响应窗格内关闭快捷键，经宿主关闭守卫发起标签关闭流程。
	RequestClosePanelTab func(tabID int)
	// ForceClosePanelTab 在确认删除或免确认场景下立即关闭顶层面板标签或独立副窗。
	ForceClosePanelTab func(tabID int)
	// OnVisibilityChange 在标签显隐切换时通知宿主（同时用于清除未读圆点）。
	OnVisibilityChange func(tabID int, childSessionID string, visible bool)
	// OnPersistNeeded 在子会话绑定或标题变化时通知面板框架触发持久化快照更新。
	OnPersistNeeded func(tabID int)
	// NotifyOverlayOpen 在关闭确认弹窗开合时通知宿主避免键盘或滚轮穿透。
	NotifyOverlayOpen func(tabID int, open bool)
}

// Host 嵌入 Deps 依赖契约，并私有托管按 tabID 索引的侧聊标签运行态表（主线程独占、零锁）。
type Host struct {
	Deps

	tabs map[int]*TabState
}

func (h *Host) orEmpty() *Host {
	if h != nil {
		return h
	}
	return &Host{}
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) *TabState {
	if h.tabs == nil {
		h.tabs = make(map[int]*TabState)
	}
	st := h.tabs[ref.ID]
	if st == nil {
		st = &TabState{
			ID:      ref.ID,
			Owner:   ref.Owner.Normalized(),
			Visible: true,
		}
		h.tabs[ref.ID] = st
		return st
	}
	if !ref.Owner.IsDraft() || st.Owner.IsDraft() {
		st.Owner = ref.Owner.Normalized()
	}
	return st
}

func (h *Host) confirmCloseEnabled() bool {
	if h == nil || h.ConfirmCloseEnabled == nil {
		return true
	}
	return h.ConfirmCloseEnabled()
}

func (h *Host) notifyTabState(st *TabState) {
	if st != nil && st.onStateChange != nil {
		st.onStateChange()
	}
}

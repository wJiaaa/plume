// types.go 定义原生子智能体叶子面板的稳定标识常量、嵌入式子会话 6 钩子契约 ChildPaneConfig、
// 零互斥锁私有运行态 TabState、面板渲染参数 PaneOptions 及窄宿主契约 Host。
package subagents

import (
	"strings"

	"github.com/egoist/mygo/ui"

	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/ui/atoms/display"
)

const (
	// PluginID 是原生子智能体模块在目录与偏好开关中的稳定标识。
	PluginID = "plume.subagents"
	// PanelKind 标识右侧多标签面板中的子智能体叶子类型。
	PanelKind = "subagents"
)

// EngineDisplay 描述外部执行引擎面向界面展示的动态名称与图标名。
type EngineDisplay struct {
	Provider    string
	DisplayName string
	Icon        string
}

// ChildPaneConfig 描述子智能体面板委托宿主 ChildPane 渲染本地子会话流时的行为与插槽钩子，
// 1:1 对齐任务简报、结构化回报/续跑页脚、重复终末回复过滤、只读模型提示与动态占位文案。
type ChildPaneConfig struct {
	ComposerDisabled   bool
	ReadOnlyModelBadge bool
	ModelBadgeTip      string
	Placeholder        string
	EmptySlot          func()
	RenderFirstUserMsg func(msgText string, msgID int, maxW float32) bool
	RenderTurnFooter   func(maxW float32)
	FilterReplyText    func(msgID int, isLastReply bool, text string) string
}

// TabState 持有单个子智能体面板标签的私有主线程运行态（零互斥锁，严禁持有 ui.Memo）。
type TabState struct {
	ID          int
	Owner       statewf.PanelOwnerKey
	BoundTaskID string
	Title       string
	Visible     bool
	MountSeq    uint64
}

// PaneOptions 描述 BuildSubagentsPane 挂载子智能体面板视图时的标签身份与视口信号。
type PaneOptions struct {
	TabRef statewf.PanelTabRef
	PaneID string
	Width  ui.Reader[float32]
	Height ui.Reader[float32]
	Shown  ui.Reader[bool]
}

// Deps 定义子智能体叶子面板向宿主申请的最小强类型依赖契约。
type Deps struct {
	// LoadSnapshot 读取指定父会话与绑定任务 ID 对应的当前子智能体面板纯值快照。
	LoadSnapshot func(parentSessionID, boundTaskID string) collabdata.SubagentPanelSnapshot
	// WatchTasks 订阅任务账本或子会话实时态变化通知，返回幂等取消函数。
	WatchTasks func(c *ui.Context, fn func()) func()
	// StopTask 停止指定父会话下单个活跃的本地子智能体任务。
	StopTask func(parentSessionID, taskID string) error
	// ResumeTask 原地受控续跑指定父会话下可续跑的终态本地子智能体任务（走并发槽、BeginResume 与 CauseLaunch），完成后经 onDone 回调通知结果。
	ResumeTask func(parentSessionID, taskID string, onDone func(error))
	// BuildChild 渲染经父子归属校验后的本地子会话对话流，并接入 ChildPaneConfig 钩子。
	BuildChild func(childSessionID string, cfg ChildPaneConfig)
	// ChildLiveMeta 查询指定本地子会话的实时审批、重连、写入与当前工具活动元数据。
	ChildLiveMeta func(childSessionID string) collabdata.ChildLiveMeta
	// EngineMeta 查询外部执行引擎的展示名称与图标名。
	EngineMeta func(provider string) (displayName, icon string, ok bool)
	// RoleAvatars 返回角色名到自定义头像的映射快照（可选）。
	RoleAvatars func() map[string]display.Avatar
	// DraftInParent 将续跑/重派提示词填入父会话输入框草稿（不自动发送）并触发轻提示。
	DraftInParent func(parentSessionID, text, toast string)
	// OnSelectedTask 在面板解析或切换选中子任务时通知宿主高亮主对话状态胶囊。
	OnSelectedTask func(parentSessionID, taskID string)
	// OnPersistNeeded 在标签绑定任务或标题变更时通知宿主持久化面板快照。
	OnPersistNeeded func(tabID int)
}

// Host 嵌入 Deps 依赖契约，并私有托管标签运行态表与多轮自动展板跟踪器（主线程独占、零锁）。
type Host struct {
	Deps

	tabs     map[int]*TabState
	autoOpen *collabdata.AutoOpenTracker
	tabRev   *ui.Signal[uint64]
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) ensureTabs() {
	if h.tabs == nil {
		h.tabs = map[int]*TabState{}
	}
}

func (h *Host) tracker() *collabdata.AutoOpenTracker {
	if h == nil {
		return nil
	}
	if h.autoOpen == nil {
		h.autoOpen = collabdata.NewAutoOpenTracker()
	}
	return h.autoOpen
}

func (h *Host) tab(tabID int) *TabState {
	if h == nil || tabID <= 0 || h.tabs == nil {
		return nil
	}
	return h.tabs[tabID]
}

func (h *Host) ensureTab(ref statewf.PanelTabRef) *TabState {
	h.ensureTabs()
	if st := h.tabs[ref.ID]; st != nil {
		if owner := ref.Owner.Normalized(); owner != (statewf.PanelOwnerKey{}) {
			st.Owner = owner
		}
		return st
	}
	st := &TabState{
		ID:       ref.ID,
		Owner:    ref.Owner.Normalized(),
		Visible:  true,
		MountSeq: 1,
	}
	h.tabs[ref.ID] = st
	return st
}

func (h *Host) boundTaskID(tabID int) string {
	if st := h.tab(tabID); st != nil {
		return strings.TrimSpace(st.BoundTaskID)
	}
	return ""
}

func (h *Host) notifyPersist(tabID int) {
	if h != nil && h.OnPersistNeeded != nil && tabID > 0 {
		h.OnPersistNeeded(tabID)
	}
}

func (h *Host) tabRevSignal() *ui.Signal[uint64] {
	if h == nil {
		return nil
	}
	if h.tabRev == nil {
		h.tabRev = ui.NewSignal[uint64](0)
	}
	return h.tabRev
}

func (h *Host) bumpTabRev() {
	if h != nil && h.tabRev != nil {
		h.tabRev.Update(func(v uint64) uint64 { return v + 1 })
	}
}

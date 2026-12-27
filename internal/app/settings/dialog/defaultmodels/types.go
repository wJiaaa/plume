// types.go 定义「设置 › 默认模型」页的逻辑槽位、单轨宿主契约 Host 与交互状态 State。
package defaultmodels

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
)

// Slot 标识当前页 5 个默认模型选择器各自的逻辑槽位。
type Slot string

const (
	SlotNone     Slot = ""
	SlotChat     Slot = "chat"
	SlotImage    Slot = "image"
	SlotTitle    Slot = "title"
	SlotMemory   Slot = "memory"
	SlotSideChat Slot = "sidechat"
)

// Host 定义「设置 › 默认模型」页读取各场景默认模型与回写持久化的最小宿主契约。
type Host struct {
	DefaultChatModel  func() string // 当前生效或已保存的全局默认对话模型 ID 读取器
	DefaultImageModel func() string // 已保存的默认生图模型 ID 读取器（空串表示自动）
	TitleModel        func() string // 自动标题模型 ID 读取器（空串表示跟随当前会话模型）
	MemoryModel       func() string // 记忆整理模型 ID 读取器（空串表示跟随默认模型）
	SideChatModel     func() string // 侧边聊天默认模型 ID 读取器（空串表示跟随主会话）

	// MyGo 1.0 响应式读取器：保证模型增删、开关与减弱动效热更新。
	ChatModels         func() []modelpicker.Option
	ImageModels        func() []modelpicker.Option
	EffectiveImageHint func() string // 自动模式下实际命中的生图模型名称（可选）
	AutoTitleEnabled   func() bool   // 常规页自动生成会话标题开关状态
	MemoryAvailable    func() bool   // 长期记忆存储是否就绪
	MemoryAutoEnabled  func() bool   // 项目记忆与后台自动整理开关是否均开启
	SideChatEnabled    func() bool   // 内置侧边聊天插件是否处于启用态
	Reduced            func() bool

	// 默认对话模型可选内联的全局默认推理强度（当前模型不支持多档推理时返回空切片自动隐藏）。
	ChatThinkingOptions func() []modelpicker.EffortOption
	ChatThinkingEffort  func() string
	OnSelectChatEffort  func(effortID string)

	OnSelectChatModel     func(modelID string)
	OnSelectImageModel    func(modelID string)
	OnSelectTitleModel    func(modelID string)
	OnSelectMemoryModel   func(modelID string) error
	OnSelectSideChatModel func(modelID string) error
	OnOpenModelsSettings  func()
}

// State 持有「设置 › 默认模型」页 5 个模型选择弹层的独立交互状态、记忆设置快照缓存与内联错误提示。
// 所有页面内可变错误状态由私有 MyGo 1.0 信号单源持有（零值安全惰性初始化），5 项默认模型直接响应式读取 Host。
type State struct {
	Chat              modelpicker.State
	Image             modelpicker.State
	Title             modelpicker.State
	Memory            modelpicker.State
	SideChat          modelpicker.State
	MemoryLoaded      bool
	MemoryModel       string
	MemoryAutoEnabled bool

	actionErrSig *ui.Signal[string]
}

// NewState 创建「设置 › 默认模型」页的强类型状态实例。
func NewState() *State {
	return &State{}
}

func (s *State) ensureActionErr() *ui.Signal[string] {
	if s.actionErrSig == nil {
		s.actionErrSig = ui.NewSignal("")
	}
	return s.actionErrSig
}

// ActionError 返回当前内联错误提示文案（非追踪读取）。
func (s *State) ActionError() string {
	if s == nil || s.actionErrSig == nil {
		return ""
	}
	return s.actionErrSig.Peek()
}

// WatchActionError 响应式订阅并返回当前内联错误提示文案。
func (s *State) WatchActionError() string {
	if s == nil {
		return ""
	}
	return s.ensureActionErr().Get()
}

// SetActionError 更新内联错误提示。
func (s *State) SetActionError(msg string) {
	if s == nil {
		return
	}
	sig := s.ensureActionErr()
	if sig.Peek() != msg {
		sig.Set(msg)
	}
}

// pickerFor 返回指定槽位对应的共享模型选择器状态指针。
func (s *State) pickerFor(slot Slot) *modelpicker.State {
	if s == nil {
		return nil
	}
	switch slot {
	case SlotChat:
		return &s.Chat
	case SlotImage:
		return &s.Image
	case SlotTitle:
		return &s.Title
	case SlotMemory:
		return &s.Memory
	case SlotSideChat:
		return &s.SideChat
	default:
		return nil
	}
}

// ActiveSlot 返回当前处于展开态的模型选择器槽位（同一时刻至多展开一个）。
func (s *State) ActiveSlot() Slot {
	if s == nil {
		return SlotNone
	}
	for _, slot := range []Slot{SlotChat, SlotImage, SlotTitle, SlotMemory, SlotSideChat} {
		if st := s.pickerFor(slot); st != nil && st.IsOpen() {
			return slot
		}
	}
	return SlotNone
}

// WatchActiveSlot 响应式订阅全部 5 个模型选择弹层并返回当前处于展开态的槽位（同一时刻至多展开一个）。
func (s *State) WatchActiveSlot() Slot {
	if s == nil {
		return SlotNone
	}
	active := SlotNone
	for _, slot := range []Slot{SlotChat, SlotImage, SlotTitle, SlotMemory, SlotSideChat} {
		if st := s.pickerFor(slot); st != nil && st.WatchOpen() && active == SlotNone {
			active = slot
		}
	}
	return active
}

// HasChildOverlay 响应式报告当前页是否展开了任一模型选择弹层（用于设置弹窗 Esc、外侧点击拦截与模态聚合）。
func (s *State) HasChildOverlay() bool {
	return s.WatchActiveSlot() != SlotNone
}

// ToggleSlot 切换目标槽位弹层开关；展开前先收起其他槽位，确保屏幕上仅存在一个模型弹层。
func (s *State) ToggleSlot(target Slot) {
	if s == nil {
		return
	}
	st := s.pickerFor(target)
	if st == nil {
		return
	}
	wasOpen := st.IsOpen()
	s.ClosePickers()
	if !wasOpen {
		st.Toggle()
	}
}

// ClosePickers 关闭全部 5 个模型选择器的展开弹层。
func (s *State) ClosePickers() {
	if s == nil {
		return
	}
	s.Chat.Close()
	s.Image.Close()
	s.Title.Close()
	s.Memory.Close()
	s.SideChat.Close()
}

// ResetOverlays 在关闭设置弹窗或切换离开「默认模型」页时收起全部子浮层、失效记忆快照并清空旧错误提示。
func (s *State) ResetOverlays() {
	if s == nil {
		return
	}
	s.ClosePickers()
	s.MemoryLoaded = false
	s.SetActionError("")
}

// Package modelpicker 提供与会话窗模型菜单视觉与交互一致的可复用模型选择弹层，
// 支持搜索过滤、左侧厂商筛选轨、按供应商折叠分组、彩色品牌图标与上下文窗口展示，
// 供设置页（记忆整理模型、自动标题模型等）统一复用，零 *state.App 与会话状态耦合。
//
// modelpicker.go 定义核心数据结构、1.0 信号状态机与展示名称辅助函数。
package modelpicker

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/ui/molecules/overlay"
)

const (
	pickerWideWidth        = overlay.PopoverWidthWide // 272px
	pickerRailWidth        = float32(380)             // 带左侧厂商轨宽度，对齐会话窗
	pickerMaxHeight        = float32(420)             // 固定高度防搜索时卡片跳动
	pickerSearchFrom       = 8                        // 模型数 >= 8 时启用顶部搜索条
	pickerRowHeight        = overlay.PopoverMenuRowH  // 28px
	pickerSectionHeadH     = float32(24)
	pickerRowGap           = float32(2)
	pickerSeparatorH       = float32(9)
	pickerOverscan         = float32(56)
	railPickAll            = "all"
	followDefaultOptionIdx = -1
	orphanSelectedIdx      = -2
)

// Option 描述模型选择器中的单个候选模型。
type Option struct {
	ID               string               // 规范模型 ID（如 "<providerID>/<modelID>"）
	ModelID          string               // 原始模型 ID（用于品牌识别与搜索匹配）
	Name             string               // 展示名称
	Provider         string               // 供应商名称（用于分组与搜索匹配）
	Window           string               // 可选上下文窗口标签（如 "400K"）
	SupportsThinking bool                 // 是否支持推理思考（供 ResolveModelThinking 使用）
	ThinkingOptions  []llm.ThinkingOption // 模型自定义思考档位表（空时按标准档位回退）
	IsExternalEngine bool                 // 是否为外部执行引擎模型（NoEngines 模式下过滤）
}

// State 维护单个模型选择弹层的展开态、检索词、厂商筛选、折叠分组与滚动位置。
// 全部可变交互状态由私有 MyGo 1.0 信号单源持有，指针接收者方法支持零值安全惰性初始化。
type State struct {
	Scroll       *ui.ScrollState
	Anchor       ui.Element
	SearchHandle ui.Element

	openSig     *ui.Signal[bool]
	querySig    *ui.Signal[string]
	pickSig     *ui.Signal[string]
	activeSig   *ui.Signal[int]
	keyedSig    *ui.Signal[bool]
	collapsed   map[string]bool
	collapseRev *ui.Signal[uint64]
}

func (s *State) ensureSignals() {
	if s == nil {
		return
	}
	if s.openSig == nil {
		s.openSig = ui.NewSignal(false)
	}
	if s.querySig == nil {
		s.querySig = ui.NewSignal("")
	}
	if s.pickSig == nil {
		s.pickSig = ui.NewSignal(railPickAll)
	}
	if s.activeSig == nil {
		s.activeSig = ui.NewSignal(0)
	}
	if s.keyedSig == nil {
		s.keyedSig = ui.NewSignal(false)
	}
	if s.collapseRev == nil {
		s.collapseRev = ui.NewSignal(uint64(0))
	}
}

// EnsureScroll 惰性初始化并返回模型选择弹层滚动状态，避免 1.0 零值 ScrollState。
func (s *State) EnsureScroll() *ui.ScrollState {
	if s == nil {
		return nil
	}
	if s.Scroll == nil {
		s.Scroll = ui.NewScrollState()
	}
	return s.Scroll
}

// IsOpen 返回弹层当前是否处于展开态（非追踪读取，不建立响应式订阅）。
func (s *State) IsOpen() bool {
	if s == nil || s.openSig == nil {
		return false
	}
	return s.openSig.Peek()
}

// WatchOpen 响应式订阅并返回弹层当前是否处于展开态。
func (s *State) WatchOpen() bool {
	if s == nil {
		return false
	}
	s.ensureSignals()
	return s.openSig.Get()
}

// Query 返回当前搜索词（非追踪读取）。
func (s *State) Query() string {
	if s == nil || s.querySig == nil {
		return ""
	}
	return s.querySig.Peek()
}

// WatchQuery 响应式订阅并返回当前搜索词。
func (s *State) WatchQuery() string {
	if s == nil {
		return ""
	}
	s.ensureSignals()
	return s.querySig.Get()
}

// Pick 返回当前左侧品牌筛选轨选项（非追踪读取，未初始化默认返回 "all"）。
func (s *State) Pick() string {
	if s == nil || s.pickSig == nil {
		return railPickAll
	}
	return s.pickSig.Peek()
}

// WatchPick 响应式订阅并返回当前左侧品牌筛选轨选项。
func (s *State) WatchPick() string {
	if s == nil {
		return railPickAll
	}
	s.ensureSignals()
	return s.pickSig.Get()
}

// Active 返回当前键盘或鼠标高亮项下标（非追踪读取）。
func (s *State) Active() int {
	if s == nil || s.activeSig == nil {
		return 0
	}
	return s.activeSig.Peek()
}

// WatchActive 响应式订阅并返回当前高亮项下标。
func (s *State) WatchActive() int {
	if s == nil {
		return 0
	}
	s.ensureSignals()
	return s.activeSig.Get()
}

// Keyed 报告当前高亮是否由键盘导航驱动（非追踪读取）。
func (s *State) Keyed() bool {
	if s == nil || s.keyedSig == nil {
		return false
	}
	return s.keyedSig.Peek()
}

// WatchKeyed 响应式订阅并报告当前高亮是否由键盘导航驱动。
func (s *State) WatchKeyed() bool {
	if s == nil {
		return false
	}
	s.ensureSignals()
	return s.keyedSig.Get()
}

// SetOpen 设置弹层展开态；打开时重置当次检索词、厂商筛选与滚动位置。
func (s *State) SetOpen(open bool) {
	if s == nil {
		return
	}
	if !open {
		s.Close()
		return
	}
	s.ensureSignals()
	if s.Scroll != nil {
		s.Scroll.ScrollTo(0, 0)
	}
	s.querySig.Set("")
	s.pickSig.Set(railPickAll)
	s.activeSig.Set(0)
	s.keyedSig.Set(false)
	s.openSig.Set(true)
}

// Toggle 切换弹层开关；打开时重置当次检索词、厂商筛选与滚动位置。
func (s *State) Toggle() {
	if s == nil {
		return
	}
	s.SetOpen(!s.IsOpen())
}

// Close 关闭弹层并清理本次打开的瞬态交互状态。
func (s *State) Close() {
	if s == nil {
		return
	}
	if s.Scroll != nil {
		s.Scroll.ScrollTo(0, 0)
	}
	if s.openSig != nil {
		s.openSig.Set(false)
		s.querySig.Set("")
		s.pickSig.Set(railPickAll)
		s.activeSig.Set(0)
		s.keyedSig.Set(false)
	}
}

// SetQuery 更新搜索词；搜索词变更时重置高亮项与滚动位置。
func (s *State) SetQuery(query string) {
	if s == nil {
		return
	}
	s.ensureSignals()
	if s.querySig.Peek() == query {
		return
	}
	s.querySig.Set(query)
	s.activeSig.Set(0)
	s.keyedSig.Set(false)
	if s.Scroll != nil {
		s.Scroll.ScrollTo(0, 0)
	}
}

// SetPick 更新左侧品牌筛选轨选项并重置高亮项与滚动位置。
func (s *State) SetPick(pick string) {
	if s == nil {
		return
	}
	if pick == "" {
		pick = railPickAll
	}
	s.ensureSignals()
	s.pickSig.Set(pick)
	s.activeSig.Set(0)
	s.keyedSig.Set(false)
	if s.Scroll != nil {
		s.Scroll.ScrollTo(0, 0)
	}
}

// SetActive 更新当前键盘或鼠标高亮项索引与键盘驱动标记。
func (s *State) SetActive(active int, keyed bool) {
	if s == nil {
		return
	}
	s.ensureSignals()
	s.activeSig.Set(active)
	s.keyedSig.Set(keyed)
}

// IsCollapsed 报告指定供应商分组当前是否处于折叠状态（非追踪读取）。
func (s *State) IsCollapsed(provider string) bool {
	return s != nil && s.collapsed != nil && s.collapsed[provider]
}

// WatchCollapsed 响应式订阅并报告指定供应商分组当前是否处于折叠状态。
func (s *State) WatchCollapsed(provider string) bool {
	if s == nil {
		return false
	}
	s.ensureSignals()
	_ = s.collapseRev.Get()
	return s.IsCollapsed(provider)
}

// SetCollapsed 设置指定供应商分组的折叠状态并通知列表重算布局。
func (s *State) SetCollapsed(provider string, collapsed bool) {
	if s == nil {
		return
	}
	s.ensureSignals()
	if s.collapsed == nil {
		s.collapsed = map[string]bool{}
	}
	if s.collapsed[provider] == collapsed {
		return
	}
	s.collapsed[provider] = collapsed
	s.collapseRev.Set(s.collapseRev.Peek() + 1)
}

// EffortOption 描述模型选择器关联的单个推理强度离散档位。
type EffortOption struct {
	ID    string
	Label func() string
	IsOff bool
}

// EffortSpec 描述模型选择器可选集成的推理强度展示与底部点阵滑杆契约。
// Options 返回少于 2 个档位时，触发器自动隐藏内联信号柱且弹层底栏零占位折叠。
type EffortSpec struct {
	Options    func() []EffortOption
	SelectedID func() string
	OnSelect   func(effortID string)
}

func resolveActiveEffort(eff *EffortSpec) ([]EffortOption, int, bool) {
	if eff == nil || eff.Options == nil {
		return nil, 0, false
	}
	opts := eff.Options()
	if len(opts) <= 1 {
		return nil, 0, false
	}
	sel := ""
	if eff.SelectedID != nil {
		sel = strings.TrimSpace(eff.SelectedID())
	}
	idx := 0
	for i, opt := range opts {
		if strings.EqualFold(strings.TrimSpace(opt.ID), sel) {
			idx = i
			break
		}
	}
	return opts, idx, true
}

func stepActiveEffort(eff *EffortSpec, delta int) bool {
	if delta == 0 {
		return false
	}
	opts, curIdx, ok := resolveActiveEffort(eff)
	if !ok {
		return false
	}
	nextIdx := min(max(0, curIdx+delta), len(opts)-1)
	if nextIdx == curIdx {
		return false
	}
	if eff.OnSelect != nil {
		eff.OnSelect(strings.TrimSpace(opts[nextIdx].ID))
	}
	return true
}

// Spec 描述模型选择弹层的配置与回调。
// 所有函数型输入字段均支持静态闭包或 MyGo 1.0 响应式读取器；nil 视为空串或空选项列表。
type Spec struct {
	Key                string
	Label              func() string   // 弹层与菜单行无障碍前缀文案读取器（nil 视为空串）
	PlainRowLabel      bool            // 为 true 时菜单行无障碍标签直接使用模型名（不加 Label 前缀）
	AnchorOverride     *ui.Element     // 可选：多行共用同一 State 时覆写当次弹层锚点元素
	ColumnHandle       ui.Element      // 可选：限制弹层对齐在指定窗格列边界内
	SelectedID         func() string   // 当前选中模型 ID 读取器（nil 视为空串，即跟随默认）
	Options            func() []Option // 候选模型列表读取器（nil 视为空列表）
	FollowDefaultLabel func() string   // 可选：跟随默认项展示文案读取器（nil 或空串时不展示该项）
	FollowDefaultHint  func() string   // 可选：跟随默认项右侧附带的实际继承模型名提示读取器
	Effort             *EffortSpec     // 可选：集成底部推理强度 25×3 点阵滑杆
	Placement          overlay.PopoverPlacement
	Align              overlay.PopoverAlign
	Reduced            bool
	OnSelect           func(modelID string)
	OnClose            func()
}

// TriggerSpec 描述模型选择触发按钮的展示配置。
// 所有函数型输入字段均支持静态闭包或 MyGo 1.0 响应式读取器；nil 分别按空串、空列表或 false 处理。
type TriggerSpec struct {
	Key                string
	Label              func() string   // 可选无障碍标签读取器；nil 或返回空串时回退至当前展示模型名
	SelectedID         func() string   // 当前选中模型 ID 读取器（nil 视为空串）
	Options            func() []Option // 候选模型列表读取器（nil 视为空列表）
	FollowDefaultLabel func() string   // 跟随默认态下按钮展示文案读取器（nil 视为空串）
	Effort             *EffortSpec     // 可选：集成触发器内联 4 格推理强度信号柱与档位词
	Width              float32         // 最大宽度上限（<= 0 时按模式取默认最大宽度，短文案按内容自适应收缩）
	Disabled           func() bool     // 可选禁用态读取器（nil 表示始终可交互）
	OnClick            func()
}

// DisplayLabel 返回触发器应显示的模型名称（空值返回默认跟随文案）。
func DisplayLabel(selectedID string, options []Option, defaultLabel string) string {
	id := strings.TrimSpace(selectedID)
	if id == "" {
		return defaultLabel
	}
	for _, opt := range options {
		if strings.TrimSpace(opt.ID) == id {
			if name := strings.TrimSpace(opt.Name); name != "" {
				return name
			}
			return id
		}
	}
	return id
}

// SelectedBrand 返回当前选中具体模型对应的厂商键；若为跟随默认或无匹配则返回 false。
func SelectedBrand(selectedID string, options []Option) (kit.ModelBrand, bool) {
	id := strings.TrimSpace(selectedID)
	if id == "" {
		return "", false
	}
	for _, opt := range options {
		if strings.TrimSpace(opt.ID) == id {
			return optionBrand(opt), true
		}
	}
	return kit.BrandOfModel(id, id), true
}

// Package modelpicker 提供与会话窗模型菜单视觉与交互一致的可复用模型选择弹层，
// 支持搜索过滤、左侧厂商筛选轨、按供应商折叠分组、彩色品牌图标与上下文窗口展示，
// 供设置页（记忆整理模型、自动标题模型等）统一复用，零 *state.App 与会话状态耦合。
//
// modelpicker.go 定义核心数据结构、状态机与展示名称辅助函数。
package modelpicker

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

const (
	pickerWideWidth        = kit.PopoverWidthWide // 272px
	pickerRailWidth        = float32(380)         // 带左侧厂商轨宽度，对齐会话窗
	pickerMaxHeight        = float32(420)         // 固定高度防搜索时卡片跳动
	pickerSearchFrom       = 8                    // 模型数 >= 8 时启用顶部搜索条
	pickerRowHeight        = kit.PopoverMenuRowH  // 28px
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
	ID       string // 规范模型 ID（如 "<providerID>/<modelID>"）
	ModelID  string // 原始模型 ID（用于品牌识别与搜索匹配）
	Name     string // 展示名称
	Provider string // 供应商名称（用于分组与搜索匹配）
	Window   string // 可选上下文窗口标签（如 "400K"）
}

// State 维护单个模型选择弹层的展开态、检索词、厂商筛选、折叠分组与滚动位置。
type State struct {
	Open         bool
	Query        string
	PrevQuery    string
	Pick         string
	Active       int
	Keyed        bool
	PtrInit      bool
	LastPtr      ui.Point
	Collapsed    map[string]bool
	Scroll       ui.ScrollState
	Anchor       ui.Handle
	SearchHandle ui.Handle
}

// StateFor 惰性初始化并从 *any 槽位取回强类型 *State。
func StateFor(slot *any) *State {
	if slot == nil {
		return &State{}
	}
	if existing, ok := (*slot).(*State); ok && existing != nil {
		return existing
	}
	st := &State{}
	*slot = st
	return st
}

// Toggle 切换弹层开关；打开时重置当次检索词、厂商筛选与滚动位置。
func (s *State) Toggle() {
	if s == nil {
		return
	}
	if s.Open {
		s.Close()
		return
	}
	s.Open = true
	s.Query = ""
	s.PrevQuery = ""
	s.Pick = railPickAll
	s.Active = 0
	s.Keyed = false
	s.PtrInit = false
	s.Scroll.Y = 0
}

// Close 关闭弹层并清理本次打开的瞬态交互状态。
func (s *State) Close() {
	if s == nil {
		return
	}
	s.Open = false
	s.Query = ""
	s.PrevQuery = ""
	s.Pick = railPickAll
	s.Active = 0
	s.Keyed = false
	s.PtrInit = false
	s.Scroll.Y = 0
}

// Spec 描述模型选择弹层的配置与回调。
type Spec struct {
	Key                string
	Label              string
	PlainRowLabel      bool       // 为 true 时菜单行无障碍标签直接使用模型名（不加 Label 前缀）
	AnchorOverride     *ui.Handle // 可选：多行共用同一 State 时覆写当次弹层锚点
	ColumnHandle       ui.Handle  // 可选：限制弹层对齐在指定窗格列边界内
	SelectedID         string
	Options            []Option
	FollowDefaultLabel string
	FollowDefaultHint  string // 可选：跟随默认项右侧附带的实际继承模型名提示
	Placement          kit.PopoverPlacement
	Align              kit.PopoverAlign
	Reduced            bool
	OnSelect           func(modelID string)
	OnClose            func()
}

// TriggerSpec 描述模型选择触发按钮的展示配置。
type TriggerSpec struct {
	Key                string
	Label              string
	SelectedID         string
	Options            []Option
	FollowDefaultLabel string
	Width              float32
	Disabled           bool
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

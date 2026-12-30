// picker.go 提供面向协作卡片、侧栏面板与设置页的统一配置化模型选择器 BuildPicker 与同视图互斥 Scope。
package modelpicker

import (
	"cmp"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
)

const defaultPickerWidth float32 = 168

type scopeEntry struct {
	state      *State
	notifyDone func()
}

// Scope 管理同一视图内多个模型选择弹层的状态复用、打开互斥与卸载清理（仅在 UI 主线程使用，零锁）。
type Scope struct {
	entries map[string]*scopeEntry
}

// NewScope 创建一个独立的同视图模型选择器作用域。
func NewScope() *Scope {
	return &Scope{entries: make(map[string]*scopeEntry)}
}

// MountScope 创建绑定当前组件生命周期的作用域，组件卸载时自动关闭并回收全部已注册弹层状态。
func MountScope() *Scope {
	sc := NewScope()
	ui.OnCleanup(sc.CloseAll)
	return sc
}

// StateFor 按键返回已存在或惰性创建的选择器 State。
func (sc *Scope) StateFor(key string) *State {
	if sc == nil {
		return &State{}
	}
	return sc.ensureEntry(key, nil).state
}

// Register 将调用方持有的 State 登记到作用域中，参与同视图互斥与统一清理。
func (sc *Scope) Register(key string, st *State) {
	if sc == nil || st == nil {
		return
	}
	sc.ensureEntry(key, st)
}

func (sc *Scope) ensureEntry(key string, explicit *State) *scopeEntry {
	if sc.entries == nil {
		sc.entries = make(map[string]*scopeEntry)
	}
	entry := sc.entries[key]
	if entry == nil {
		st := explicit
		if st == nil {
			st = &State{}
		}
		entry = &scopeEntry{state: st}
		sc.entries[key] = entry
		return entry
	}
	if explicit != nil {
		entry.state = explicit
	}
	if entry.state == nil {
		entry.state = &State{}
	}
	return entry
}

func (sc *Scope) bindCloseHook(key string, fn func()) {
	if sc == nil {
		return
	}
	if entry := sc.entries[key]; entry != nil {
		entry.notifyDone = fn
	}
}

// CloseOthers 关闭作用域内除 exceptKey 外的所有已展开弹层，并通知其收起回调。
func (sc *Scope) CloseOthers(exceptKey string) {
	if sc == nil {
		return
	}
	for k, entry := range sc.entries {
		if k == exceptKey || entry == nil || entry.state == nil {
			continue
		}
		wasOpen := entry.state.IsOpen()
		entry.state.Close()
		if wasOpen && entry.notifyDone != nil {
			entry.notifyDone()
		}
	}
}

// CloseAll 关闭作用域内全部弹层并清空登记表。
func (sc *Scope) CloseAll() {
	if sc == nil {
		return
	}
	for k, entry := range sc.entries {
		if entry != nil && entry.state != nil {
			wasOpen := entry.state.IsOpen()
			entry.state.Close()
			if wasOpen && entry.notifyDone != nil {
				entry.notifyDone()
			}
		}
		delete(sc.entries, k)
	}
}

// Options 描述统一模型与推理强度选择器 BuildPicker 的配置契约。
// 覆盖标准/紧凑触发器、上下弹层方向、程序化展开、跟随默认项、外部引擎过滤、内联推理强度滑杆与同视图互斥。
type Options struct {
	Key                string                         // 触发器与弹层的稳定唯一键（兼作 Scope 键）
	State              *State                         // 可选：外部持有状态；为空时优先复用 Scope，否则自建并绑定卸载清理
	Scope              *Scope                         // 可选：同视图多选择器互斥作用域
	Selected           func() string                  // 当前选中模型 ID 读取器（空串表示跟随默认）
	Models             func() []kit.ModelPickerOption // 候选模型列表读取器
	Compact            bool                           // 为 true 时渲染 28px 紧凑透明底触发器，否则渲染标准设置行触发器
	Width              float32                        // 触发器最大宽度（<= 0 时默认 168px）
	PreferTop          bool                           // 为 true 时弹层优先向上展开，否则向下展开
	Align              overlay.PopoverAlign           // 弹层水平对齐（零值默认 overlay.AlignEnd）
	ColumnHandle       ui.Element                     // 可选：限制弹层对齐在指定窗格列边界内
	Label              func() string                  // 可选：触发器与弹层无障碍标签读取器
	PlainRowLabel      bool                           // 为 true 时菜单行无障碍标签直接使用模型名
	FollowDefault      bool                           // 为 true 且未指定 FollowDefaultLabel 时自动启用通用「跟随默认模型」项
	FollowDefaultLabel func() string                  // 可选：自定义「跟随默认」项展示文案（非空即启用该项）
	FollowDefaultHint  func() string                  // 可选：「跟随默认」项右侧附带的实际继承模型名提示
	Placeholder        func() string                  // 可选：未选中具体模型时仅作用于触发器的占位文案
	NoEngines          bool                           // 为 true 时自动过滤 IsExternalEngine 外部执行引擎模型
	ThinkingOptions    func() []ThinkingOption        // 可选：当前模型推理强度档位列表读取器（<=1 档自动折叠）
	SelectedThinking   func() string                  // 可选：当前选中的推理强度档位 ID 读取器
	OnSelectThinking   func(effortID string)          // 可选：用户切换推理强度档位时回调
	Disabled           func() bool                    // 可选：禁用态读取器
	Reduced            bool                           // 为 true 时关闭弹层微动效
	OpenNow            *ui.Signal[uint64]             // 可选：递增该信号时程序化展开弹层（挂载首帧自动跳过）
	OnBeforeOpen       func()                         // 可选：展开前回调（如关闭同级其它菜单）
	OnOpenChange       func(open bool)                // 可选：弹层展开或收起状态变更回调
	OnSelect           func(modelID string)           // 用户选中具体模型或跟随默认（空串）时回调
}

// BuildPicker 统一装配触发按钮与模型选择弹层，直接覆盖协作卡片、侧栏面板与设置页全部模型选择场景。
func BuildPicker(opts Options) *State {
	key := cmp.Or(strings.TrimSpace(opts.Key), "shared-model-picker")
	st := resolvePickerState(key, opts.State, opts.Scope)
	readModels := buildPickerModelReader(opts.Models, opts.NoEngines)
	readSelected := buildTrimmedReader(opts.Selected)
	followLabel := resolveFollowDefaultLabel(opts)
	triggerLabel := followLabel
	if opts.Placeholder != nil {
		triggerLabel = opts.Placeholder
	}
	effort := buildEffortSpec(opts)

	lastOpen := st.IsOpen()
	notifyOpen := func(open bool) {
		if lastOpen == open {
			return
		}
		lastOpen = open
		if opts.OnOpenChange != nil {
			opts.OnOpenChange(open)
		}
	}
	opts.Scope.bindCloseHook(key, func() { notifyOpen(false) })

	prepareOpen := func() {
		opts.Scope.CloseOthers(key)
		if opts.OnBeforeOpen != nil {
			opts.OnBeforeOpen()
		}
	}
	bindOpenNowWatch(st, opts.OpenNow, opts.Disabled, prepareOpen, notifyOpen)

	trigSpec := TriggerSpec{
		Key:                key + "-trigger",
		Label:              opts.Label,
		SelectedID:         readSelected,
		Options:            readModels,
		FollowDefaultLabel: triggerLabel,
		Effort:             effort,
		Width:              cmp.Or(opts.Width, defaultPickerWidth),
		Disabled:           opts.Disabled,
		OnClick: func() {
			if opts.Disabled != nil && opts.Disabled() {
				return
			}
			if !st.IsOpen() {
				prepareOpen()
			}
			st.Toggle()
			notifyOpen(st.IsOpen())
		},
	}
	if opts.Compact {
		BuildCompactTrigger(st, trigSpec)
	} else {
		BuildTrigger(st, trigSpec)
	}

	placement := overlay.PlacementBottom
	if opts.PreferTop {
		placement = overlay.PlacementTop
	}
	align := opts.Align
	if align == 0 {
		align = overlay.AlignEnd
	}
	BuildPopover(st, Spec{
		Key:                key + "-popover",
		Label:              opts.Label,
		PlainRowLabel:      opts.PlainRowLabel,
		ColumnHandle:       opts.ColumnHandle,
		SelectedID:         readSelected,
		Options:            readModels,
		FollowDefaultLabel: followLabel,
		FollowDefaultHint:  opts.FollowDefaultHint,
		Effort:             effort,
		Placement:          placement,
		Align:              align,
		Reduced:            opts.Reduced,
		OnClose: func() {
			notifyOpen(false)
		},
		OnSelect: func(modelID string) {
			if opts.OnSelect != nil {
				opts.OnSelect(strings.TrimSpace(modelID))
			}
			notifyOpen(false)
		},
	})
	return st
}

func resolvePickerState(key string, explicit *State, scope *Scope) *State {
	if explicit != nil {
		scope.Register(key, explicit)
		return explicit
	}
	if scope != nil {
		return scope.StateFor(key)
	}
	st := &State{}
	ui.OnCleanup(st.Close)
	return st
}

func buildPickerModelReader(src func() []kit.ModelPickerOption, noEngines bool) func() []kit.ModelPickerOption {
	if src == nil {
		return nil
	}
	return func() []kit.ModelPickerOption {
		return FilterOptions(src(), noEngines)
	}
}

func buildTrimmedReader(src func() string) func() string {
	if src == nil {
		return func() string { return "" }
	}
	return func() string {
		return strings.TrimSpace(src())
	}
}

func resolveFollowDefaultLabel(opts Options) func() string {
	if opts.FollowDefaultLabel != nil {
		return opts.FollowDefaultLabel
	}
	if opts.FollowDefault {
		return locales.SettingsMemoryModelFollow
	}
	return nil
}

func buildEffortSpec(opts Options) *EffortSpec {
	if opts.ThinkingOptions == nil {
		return nil
	}
	return &EffortSpec{
		Options: func() []EffortOption {
			return ToEffortOptions(opts.ThinkingOptions())
		},
		SelectedID: opts.SelectedThinking,
		OnSelect:   opts.OnSelectThinking,
	}
}

func bindOpenNowWatch(
	st *State,
	openNow *ui.Signal[uint64],
	disabled func() bool,
	prepareOpen func(),
	notifyOpen func(bool),
) {
	if openNow == nil {
		return
	}
	// 因为 MyGo 1.0 的 ui.Watch 在挂载期会同步触发首帧，所以用 first 守卫跳过初始化，仅响应后续递增。
	first := true
	ui.Watch(openNow.Get, func(cur, _ uint64) {
		if first {
			first = false
			return
		}
		if cur == 0 || st.IsOpen() {
			return
		}
		if disabled != nil && ui.Untrack(disabled) {
			return
		}
		prepareOpen()
		st.SetOpen(true)
		notifyOpen(true)
	})
}

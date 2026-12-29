// model_menu_state.go 维护全局模型目录修订号信号与窗格模型选择弹层（ModelMenuUIState）的单源响应式读写方法。
package state

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// ResolveBoundModel 校验解析出的候选模型本身，防止已绑定外部引擎或侧聊会话静默回退到其他供应商或默认模型。
func ResolveBoundModel(models []ComposerModel, index int, harnessID, modelID, owner string) (ComposerModel, error) {
	var zero, selected ComposerModel
	if index >= 0 && index < len(models) {
		selected = models[index]
	}
	harnessID = strings.TrimSpace(harnessID)
	if harnessID == "plume.default-harness" {
		harnessID = ""
	}
	modelID = strings.TrimSpace(modelID)
	sideChat := strings.TrimSpace(owner) == "plume.side-chat" && modelID != ""
	if harnessID == "" && !sideChat {
		return selected, nil
	}
	selMeta := selected.EngineMeta()
	if (harnessID == "" || selMeta.HarnessID() == harnessID) && (!sideChat || selMeta.ID == modelID) {
		return selected, nil
	}
	for _, m := range models {
		meta := m.EngineMeta()
		if (harnessID == "" || meta.HarnessID() == harnessID) && modelID != "" && (meta.ID == modelID || meta.ModelID == modelID) {
			return m, nil
		}
	}
	if harnessID != "" {
		return zero, fmt.Errorf("bound external engine %q is unavailable; refusing silent fallback", harnessID)
	}
	return zero, fmt.Errorf("sidechat bound model/engine %q is unavailable; refusing silent fallback", modelID)
}

// ComposerModelPickerOptions 将会话模型目录统一投影为 modelpicker.Option（全仓唯一真源，完整保留思考能力与外部引擎标记）。
func ComposerModelPickerOptions(models []ComposerModel) []kit.ModelPickerOption {
	opts := make([]kit.ModelPickerOption, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.Id)
		if id == "" {
			continue
		}
		opts = append(opts, kit.ModelPickerOption{
			ID:               id,
			ModelID:          strings.TrimSpace(m.ModelID),
			Name:             strings.TrimSpace(m.Name),
			Provider:         strings.TrimSpace(m.Provider),
			Window:           strings.TrimSpace(m.Window),
			SupportsThinking: m.SupportsThinking,
			ThinkingOptions:  slices.Clone(m.ThinkingOptions),
			IsExternalEngine: m.EngineMeta().IsExternalEngine(),
		})
	}
	return opts
}

// ModelCatalogRev 返回全局模型目录与收藏集合的单调修订号并建立响应式订阅（合一原 ModelCatalogGen）。
func (a *App) ModelCatalogRev() uint64 {
	if a == nil {
		return 0
	}
	return ensureRevSignal(&a.modelCatalogRev).Get()
}

// ModelCatalogRevPeek 非追踪读取当前模型目录修订号（供非响应式缓存校验使用，避免触发未追踪告警）。
func (a *App) ModelCatalogRevPeek() uint64 {
	if a == nil || a.modelCatalogRev == nil {
		return 0
	}
	return a.modelCatalogRev.Peek()
}

// BumpModelCatalogRev 在主线程递增模型目录修订号，统一唤醒主窗、分屏与全部副窗的模型菜单刷新。
func (a *App) BumpModelCatalogRev() {
	if a == nil {
		return
	}
	bumpRevSignal(&a.modelCatalogRev)
}

func (m *ModelMenuUIState) ensureSignals() {
	if m == nil {
		return
	}
	if m.openSig == nil {
		m.openSig = ui.NewSignal(false)
	}
	if m.querySig == nil {
		m.querySig = ui.NewSignal("")
	}
	if m.pickSig == nil {
		m.pickSig = ui.NewSignal(RailPickAll)
	}
	if m.activeSig == nil {
		m.activeSig = ui.NewSignal(0)
	}
	if m.keyedSig == nil {
		m.keyedSig = ui.NewSignal(false)
	}
	if m.collapseRev == nil {
		m.collapseRev = ui.NewSignal(uint64(0))
	}
}

// IsOpen 返回本窗格模型菜单当前是否处于展开态（非追踪读取）。
func (m *ModelMenuUIState) IsOpen() bool {
	if m == nil || m.openSig == nil {
		return false
	}
	return m.openSig.Peek()
}

// WatchOpen 响应式订阅并返回本窗格模型菜单当前是否处于展开态。
func (m *ModelMenuUIState) WatchOpen() bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	return m.openSig.Get()
}

// SetOpen 切换本窗格模型菜单展开态，并在变更时联动所属窗口的聚合遮挡信号。
func (m *ModelMenuUIState) SetOpen(open bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.openSig.Peek() == open {
		return
	}
	m.openSig.Set(open)
	if m.win != nil {
		m.win.RefreshPanePopoverState()
	}
}

// Query 返回当前模型菜单检索词（非追踪读取）。
func (m *ModelMenuUIState) Query() string {
	if m == nil || m.querySig == nil {
		return ""
	}
	return m.querySig.Peek()
}

// WatchQuery 响应式订阅并返回当前模型菜单检索词。
func (m *ModelMenuUIState) WatchQuery() string {
	if m == nil {
		return ""
	}
	m.ensureSignals()
	return m.querySig.Get()
}

// QuerySignal 惰性初始化并返回检索词信号，供搜索输入框双向绑定。
func (m *ModelMenuUIState) QuerySignal() *ui.Signal[string] {
	if m == nil {
		return nil
	}
	m.ensureSignals()
	return m.querySig
}

// SetQuery 更新模型菜单检索词。
func (m *ModelMenuUIState) SetQuery(query string) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.querySig.Peek() != query {
		m.querySig.Set(query)
	}
}

// Pick 返回当前厂商筛选轨选中项（非追踪读取，零值默认返回 RailPickAll）。
func (m *ModelMenuUIState) Pick() ModelRailPick {
	if m == nil || m.pickSig == nil {
		return RailPickAll
	}
	return m.pickSig.Peek()
}

// WatchPick 响应式订阅并返回当前厂商筛选轨选中项。
func (m *ModelMenuUIState) WatchPick() ModelRailPick {
	if m == nil {
		return RailPickAll
	}
	m.ensureSignals()
	return m.pickSig.Get()
}

// SetPick 更新厂商筛选轨选中项（空串归一为 RailPickAll）。
func (m *ModelMenuUIState) SetPick(pick ModelRailPick) {
	if m == nil {
		return
	}
	if pick == "" {
		pick = RailPickAll
	}
	m.ensureSignals()
	if m.pickSig.Peek() != pick {
		m.pickSig.Set(pick)
	}
}

// Active 返回当前高亮模型行下标（非追踪读取）。
func (m *ModelMenuUIState) Active() int {
	if m == nil || m.activeSig == nil {
		return 0
	}
	return m.activeSig.Peek()
}

// WatchActive 响应式订阅并返回当前高亮模型行下标。
func (m *ModelMenuUIState) WatchActive() int {
	if m == nil {
		return 0
	}
	m.ensureSignals()
	return m.activeSig.Get()
}

// Keyed 报告当前高亮是否由键盘导航驱动（非追踪读取）。
func (m *ModelMenuUIState) Keyed() bool {
	if m == nil || m.keyedSig == nil {
		return false
	}
	return m.keyedSig.Peek()
}

// WatchKeyed 响应式订阅并报告当前高亮是否由键盘导航驱动。
func (m *ModelMenuUIState) WatchKeyed() bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	return m.keyedSig.Get()
}

// SetActive 更新当前高亮项下标与键盘驱动标记。
func (m *ModelMenuUIState) SetActive(active int, keyed bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.activeSig.Peek() != active {
		m.activeSig.Set(active)
	}
	if m.keyedSig.Peek() != keyed {
		m.keyedSig.Set(keyed)
	}
}

// IsCollapsed 报告指定供应商分组当前是否处于折叠态（非追踪读取）。
func (m *ModelMenuUIState) IsCollapsed(key string) bool {
	return m != nil && m.collapsed != nil && m.collapsed[key]
}

// WatchCollapsed 响应式订阅并报告指定供应商分组当前是否处于折叠态。
func (m *ModelMenuUIState) WatchCollapsed(key string) bool {
	if m == nil {
		return false
	}
	m.ensureSignals()
	_ = m.collapseRev.Get()
	return m.IsCollapsed(key)
}

// WatchCollapseRev 响应式订阅供应商分组折叠修订号。
func (m *ModelMenuUIState) WatchCollapseRev() uint64 {
	if m == nil {
		return 0
	}
	m.ensureSignals()
	return m.collapseRev.Get()
}

// SetCollapsed 更新指定供应商分组的折叠状态并递增折叠修订号。
func (m *ModelMenuUIState) SetCollapsed(key string, collapsed bool) {
	if m == nil {
		return
	}
	m.ensureSignals()
	if m.collapsed == nil {
		m.collapsed = map[string]bool{}
	}
	if m.collapsed[key] == collapsed {
		return
	}
	m.collapsed[key] = collapsed
	m.collapseRev.Set(m.collapseRev.Peek() + 1)
}

// Reset 原地重置模型菜单全部瞬态交互字段，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (m *ModelMenuUIState) Reset() {
	if m == nil {
		return
	}
	wasOpen := m.IsOpen()
	if m.openSig != nil && wasOpen {
		m.openSig.Set(false)
	}
	if m.querySig != nil && m.querySig.Peek() != "" {
		m.querySig.Set("")
	}
	if m.pickSig != nil && m.pickSig.Peek() != RailPickAll {
		m.pickSig.Set(RailPickAll)
	}
	if m.activeSig != nil && m.activeSig.Peek() != 0 {
		m.activeSig.Set(0)
	}
	if m.keyedSig != nil && m.keyedSig.Peek() {
		m.keyedSig.Set(false)
	}
	if m.Scroll != nil {
		m.Scroll.ScrollTo(0, 0)
	}
	if wasOpen && m.win != nil {
		m.win.RefreshPanePopoverState()
	}
}

// session_models.go 统一维护会话模型选择、父链继承、思考/速度档位解析、全局模型目录信号与窗格模型菜单状态（ModelMenuUIState）。
package state

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
)

// ProjectModelOverride 是模型菜单所需的最小项目级模型配置投影，避免反向依赖 workspace/project。
type ProjectModelOverride struct {
	DefaultModel      string
	Thinking          string
	FavoriteModels    []string
	HasFavoriteModels bool
}

// PendingModelResend 保存连接中/重试期间确认切换模型后的原位截断重发载荷，避免误入队列或丢失图片附件。
type PendingModelResend struct {
	MsgID   int
	Seq     int
	Text    string
	Images  []llm.Content
	ModelID string
}

// ModelMenuUIState 封装单个窗格模型选择弹层的响应式状态、折叠组与缓存（主线程独占，零镜像字段）。
type ModelMenuUIState struct {
	Cache        pane.ModelMenuCache
	Scroll       *ui.ScrollState
	SearchHandle ui.Element

	openSig     *ui.Signal[bool]
	querySig    *ui.Signal[string]
	pickSig     *ui.Signal[pane.ModelRailPick]
	activeSig   *ui.Signal[int]
	keyedSig    *ui.Signal[bool]
	collapsed   map[string]bool
	collapseRev *ui.Signal[uint64]
	win         *WindowScope
}

// ResolveBoundModel 校验解析出的候选模型本身，防止已绑定外部引擎或侧聊会话静默回退到其他供应商或默认模型。
func ResolveBoundModel(models []pane.ComposerModel, index int, harnessID, modelID, owner string) (pane.ComposerModel, error) {
	var zero, selected pane.ComposerModel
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
func ComposerModelPickerOptions(models []pane.ComposerModel) []kit.ModelPickerOption {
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

// CurrentComposerModel 按越界安全下标返回候选模型条目。
func (a *App) CurrentComposerModel(idx int) pane.ComposerModel {
	if len(a.Models) == 0 {
		return pane.ComposerModel{}
	}
	if idx < 0 || idx >= len(a.Models) {
		idx = 0
	}
	return a.Models[idx]
}

// ActiveModel 返回当前选中的模型；无可用模型时 ok 为 false。
func (a *App) ActiveModel() (pane.ComposerModel, bool) {
	if len(a.Models) == 0 {
		return pane.ComposerModel{}, false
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
	for _, s := range a.Prefs.StarredModels() {
		if s == id {
			return true
		}
	}
	return false
}

// ExplicitSessionModelIDFor 返回会话自身、子会话父链、空白页草稿或项目配置显式指定的模型 ID；未显式指定返回空串。
func (a *App) ExplicitSessionModelIDFor(sessionID string) string {
	return a.explicitSessionModelIDDepth(sessionID, 0)
}

func (a *App) explicitSessionModelIDDepth(sessionID string, depth int) string {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.Model != "" {
				return s.Model
			}
			if pid := s.ParentID(); pid != "" && pid != sessionID && depth < 4 {
				if pm := a.explicitSessionModelIDDepth(pid, depth+1); pm != "" {
					return pm
				}
			}
		}
	} else if a.Composer.DraftModelID != "" {
		return a.Composer.DraftModelID
	}
	if a.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pm := strings.TrimSpace(a.ProjectModelOverrideFor(cwd).DefaultModel); pm != "" {
				return pm
			}
		}
	}
	return ""
}

func (a *App) sessionModelIDFor(sessionID string) string {
	if id := a.ExplicitSessionModelIDFor(sessionID); id != "" {
		return id
	}
	return a.Prefs.Model()
}

// defaultModelIndexForSession 按「会话独立记忆 -> 项目默认 -> 全局偏好 -> 首项」确定性解析模型下标，绝不读取全局 a.ModelIdx。
func (a *App) defaultModelIndexForSession(sessionID string) int {
	if len(a.Models) == 0 {
		return -1
	}
	if idx := a.ModelIndexByID(a.sessionModelIDFor(sessionID)); idx >= 0 {
		return idx
	}
	if idx := a.ModelIndexByID(a.Prefs.Model()); idx >= 0 {
		return idx
	}
	return 0
}

// ModelIndexForSession 解析目标会话应使用的模型下标：
// 显式指定了会话/草稿/项目模型时严格命中；非激活会话走确定性默认链防止跨屏串台；未显式指定模型的激活会话尊重当前 a.ModelIdx。
func (a *App) ModelIndexForSession(sessionID string) int {
	if len(a.Models) == 0 {
		return -1
	}
	if idx := a.ModelIndexByID(a.ExplicitSessionModelIDFor(sessionID)); idx >= 0 {
		return idx
	}
	if sessionID == a.ActiveSessionID() && a.ModelIdx >= 0 && a.ModelIdx < len(a.Models) {
		return a.ModelIdx
	}
	return a.defaultModelIndexForSession(sessionID)
}

// ThinkingEffortForSession 按目标会话、父级、项目与偏好解析思考档位。
func (a *App) ThinkingEffortForSession(sessionID string) llm.ThinkingEffort {
	return a.thinkingEffortForSessionDepth(sessionID, 0)
}

func (a *App) thinkingEffortForSessionDepth(sessionID string, depth int) llm.ThinkingEffort {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.ThinkingEffort != "" {
				return parseThinkingEffort(s.ThinkingEffort, a.Prefs.ResolvedThinkingEffort())
			}
			if pid := s.ParentID(); pid != "" && pid != sessionID && depth < 4 {
				return a.thinkingEffortForSessionDepth(pid, depth+1)
			}
		}
	} else if raw := a.Composer.DraftThinkingEffort; raw != "" { // 草稿临时档位优先
		return parseThinkingEffort(raw, a.Prefs.ResolvedThinkingEffort())
	}
	if a.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pt := strings.TrimSpace(a.ProjectModelOverrideFor(cwd).Thinking); pt != "" {
				return parseThinkingEffort(pt, a.Prefs.ResolvedThinkingEffort())
			}
		}
	}
	if sessionID == "" && a.LastChosenThinkingEffort != "" { // 无项目覆写时，新会话继承最近一次显式选择的档位
		return parseThinkingEffort(a.LastChosenThinkingEffort, a.Prefs.ResolvedThinkingEffort())
	}
	return a.Prefs.ResolvedThinkingEffort()
}

func parseThinkingEffort(raw string, fallback llm.ThinkingEffort) llm.ThinkingEffort {
	if normalized := llm.NormalizeThinkingEffort(llm.ThinkingEffort(raw)); normalized != "" {
		return normalized
	}
	return fallback
}

// ServiceTierForSession 按目标会话、父级链、空白草稿与最近选择解析响应速度档位。
func (a *App) ServiceTierForSession(sessionID string) llm.ServiceTier {
	return a.serviceTierForSessionDepth(sessionID, 0)
}

func (a *App) serviceTierForSessionDepth(sessionID string, depth int) llm.ServiceTier {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.ServiceTier != "" {
				return llm.NormalizeServiceTier(llm.ServiceTier(s.ServiceTier))
			}
			if pid := s.ParentID(); pid != "" && pid != sessionID && depth < 4 {
				return a.serviceTierForSessionDepth(pid, depth+1)
			}
		}
		return llm.ServiceTierStandard
	}
	if raw := a.Composer.DraftServiceTier; raw != "" {
		return llm.NormalizeServiceTier(llm.ServiceTier(raw))
	}
	if a.Composer.LastChosenServiceTier != "" {
		return llm.NormalizeServiceTier(llm.ServiceTier(a.Composer.LastChosenServiceTier))
	}
	return llm.ServiceTierStandard
}

// SyncSessionModelAndEffortOnSwitch 在切换会话或刷新网关后同步激活会话的模型下标与思考滑杆，不污染全局默认偏好。
func (a *App) SyncSessionModelAndEffortOnSwitch() {
	if idx := a.defaultModelIndexForSession(a.CurrentID); idx >= 0 {
		a.ModelIdx = idx
	}
	curEffort := a.ThinkingEffortForSession(a.CurrentID)
	options := kit.ThinkingOptions
	if len(a.Models) > 0 {
		m := a.CurrentComposerModel(a.ModelIdx)
		options = kit.ThinkingOptionsForModel(m.SupportsThinking, m.ThinkingOptions)
	}
	if ps := a.ActivePaneScope(); ps != nil {
		ps.ThinkingSliderVal = float64(kit.ThinkingOptionIndex(curEffort, options))
	}
	if cp := a.ActivePane(); cp != nil {
		cp.EnsureComposer().ComposerSignals().BumpDraft()
	}
	a.Workspace.BumpWorkspace()
}

// ResetDraftModelSelection 清空空白页临时所选模型、思考档位与速度档位；停留在空白页时立刻按项目/全局默认链重同步。
func (a *App) ResetDraftModelSelection() {
	changed := a.Composer.DraftModelID != "" || a.Composer.DraftThinkingEffort != "" || a.Composer.DraftServiceTier != ""
	a.Composer.DraftModelID = ""
	a.Composer.DraftThinkingEffort = ""
	a.Composer.DraftServiceTier = ""
	if a.CurrentID == "" {
		a.SyncSessionModelAndEffortOnSwitch()
	} else if changed {
		if cp := a.ActivePane(); cp != nil {
			cp.EnsureComposer().ComposerSignals().BumpDraft()
		}
		a.Workspace.BumpWorkspace()
	}
}

// ResolveSessionModel 解析可执行模型，已绑定的外部引擎不得静默回退到其他供应商。
func (a *App) ResolveSessionModel(id string) (pane.ComposerModel, error) {
	idx := a.ModelIndexForSession(id)
	if id != "" {
		if summary, ok := a.FindSession(id); ok {
			return ResolveBoundModel(a.Models, idx, summary.HarnessID, summary.Model, summary.Owner)
		}
	}
	if idx < 0 {
		return pane.ComposerModel{}, nil
	}
	return a.Models[idx], nil
}

// ModelForSession 供队列、续跑与重试在消费输入前检查目标模型。
func (a *App) ModelForSession(id string) (pane.ComposerModel, bool) {
	model, err := a.ResolveSessionModel(id)
	return model, err == nil && model.Id != ""
}

// CanSubmitToSession 在输入框清空草稿前核对目标，用户主动发送时提示失效的引擎绑定。
func (a *App) CanSubmitToSession(id string) bool {
	model, err := a.ResolveSessionModel(id)
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return false
	}
	return model.Id != "" && !a.SessionList.PendingDeletes[id]
}

// ResolveMessageModel 解析指定消息或当前会话实际使用的模型 ID 与展示名，供思考/运行行动态展示对应厂商微动效图标。
func (a *App) ResolveMessageModel(cp *pane.ChatPane, view *SessionView, msgs ...*transcript.ChatMessage) (modelID, displayName string) {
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
		if modelID := strings.TrimSpace(a.Prefs.Model()); modelID != "" {
			return pick(modelID)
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

// ModelCatalogRev 返回全局模型目录与收藏集合的单调修订号并建立响应式订阅（合一原 ModelCatalogGen）。
func (a *App) ModelCatalogRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.modelCatalogRev).Get()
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
	kit.BumpRevSignal(&a.modelCatalogRev)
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
		m.pickSig = ui.NewSignal(pane.RailPickAll)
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
func (m *ModelMenuUIState) Pick() pane.ModelRailPick {
	if m == nil || m.pickSig == nil {
		return pane.RailPickAll
	}
	return m.pickSig.Peek()
}

// WatchPick 响应式订阅并返回当前厂商筛选轨选中项。
func (m *ModelMenuUIState) WatchPick() pane.ModelRailPick {
	if m == nil {
		return pane.RailPickAll
	}
	m.ensureSignals()
	return m.pickSig.Get()
}

// SetPick 更新厂商筛选轨选中项（空串归一为 RailPickAll）。
func (m *ModelMenuUIState) SetPick(pick pane.ModelRailPick) {
	if m == nil {
		return
	}
	if pick == "" {
		pick = pane.RailPickAll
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
	if m.pickSig != nil && m.pickSig.Peek() != pane.RailPickAll {
		m.pickSig.Set(pane.RailPickAll)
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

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

// ModelMenuUIState 封装单个窗格模型选择弹层的响应式状态、折叠组、滚动位置与缓存（主线程独占，零镜像字段）。
type ModelMenuUIState struct {
	kit.ModelPickerSignals[pane.ModelRailPick]
	Cache pane.ModelMenuCache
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
	if len(a.models) == 0 {
		return pane.ComposerModel{}
	}
	if idx < 0 || idx >= len(a.models) {
		idx = 0
	}
	return a.models[idx]
}

// ActiveModel 返回当前选中的模型；无可用模型时 ok 为 false。
func (a *App) ActiveModel() (pane.ComposerModel, bool) {
	if len(a.models) == 0 {
		return pane.ComposerModel{}, false
	}
	return a.CurrentComposerModel(a.modelIdx), true
}

// ModelIndexByID 返回模型 ID 在当前可选模型切片中的下标，未找到返回 -1。
func (a *App) ModelIndexByID(id string) int {
	for i, m := range a.models {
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

// defaultModelIndexForSession 按「会话独立记忆 -> 项目默认 -> 全局偏好 -> 首项」确定性解析模型下标，绝不读取全局 a.modelIdx。
func (a *App) defaultModelIndexForSession(sessionID string) int {
	if len(a.models) == 0 {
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
// 显式指定了会话/草稿/项目模型时严格命中；非激活会话走确定性默认链防止跨屏串台；未显式指定模型的激活会话尊重当前 a.modelIdx。
func (a *App) ModelIndexForSession(sessionID string) int {
	if len(a.models) == 0 {
		return -1
	}
	if idx := a.ModelIndexByID(a.ExplicitSessionModelIDFor(sessionID)); idx >= 0 {
		return idx
	}
	if sessionID == a.ActiveSessionID() && a.modelIdx >= 0 && a.modelIdx < len(a.models) {
		return a.modelIdx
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
	if sessionID == "" && a.lastChosenThinkingEffort != "" { // 无项目覆写时，新会话继承最近一次显式选择的档位
		return parseThinkingEffort(a.lastChosenThinkingEffort, a.Prefs.ResolvedThinkingEffort())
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
		a.SetModelIdx(idx)
	}
	curEffort := a.ThinkingEffortForSession(a.CurrentID)
	options := kit.ThinkingOptions
	if len(a.models) > 0 {
		m := a.CurrentComposerModel(a.modelIdx)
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
			return ResolveBoundModel(a.models, idx, summary.HarnessID, summary.Model, summary.Owner)
		}
	}
	if idx < 0 {
		return pane.ComposerModel{}, nil
	}
	return a.models[idx], nil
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
				return id, a.models[idx].Name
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

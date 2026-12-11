// session_model_memory.go 实现按会话与窗格独立记忆模型与思考档位、切换同步与持久化写入。
package modelmenu

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/enginecaps"
	"plume/internal/core/llm"
)

func (a *view) paneSessionID(cp *state.ChatPane) string {
	if cp != nil {
		return cp.SessionID
	}
	return a.ActiveSessionID()
}

// currentSessionModelID 返回当前会话或空白页草稿优先使用的模型 ID；未单独选过时回退全局默认 a.Prefs.Model。
func (a *view) currentSessionModelID() string {
	return a.sessionModelIDFor(a.CurrentID)
}

// explicitSessionModelIDFor 返回会话自身、子会话父链、空白页草稿或项目配置显式指定的模型 ID；未显式指定返回空串。
func (a *view) explicitSessionModelIDFor(sessionID string) string {
	return a.explicitSessionModelIDDepth(sessionID, 0)
}

func (a *view) explicitSessionModelIDDepth(sessionID string, depth int) string {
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
	if a.host.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pm := strings.TrimSpace(a.host.ProjectModelOverrideFor(cwd).DefaultModel); pm != "" {
				return pm
			}
		}
	}
	return ""
}

func (a *view) sessionModelIDFor(sessionID string) string {
	if id := a.explicitSessionModelIDFor(sessionID); id != "" {
		return id
	}
	return a.Prefs.Model
}

// defaultModelIndexForSession 按「会话独立记忆 -> 项目默认 -> 全局偏好 -> 网关默认 -> 首项」确定性解析模型下标，绝不读取全局 a.ModelIdx。
func (a *view) defaultModelIndexForSession(sessionID string) int {
	if len(a.Models) == 0 {
		return -1
	}
	if idx := a.ModelIndexByID(a.sessionModelIDFor(sessionID)); idx >= 0 {
		return idx
	}
	if idx := a.ModelIndexByID(a.Prefs.Model); idx >= 0 {
		return idx
	}
	if idx := a.ModelIndexByID("magpie/" + a.Gateway.DefaultModel); idx >= 0 {
		return idx
	}
	return 0
}

// modelIndexForSession 解析目标会话应使用的模型下标：
// 显式指定了会话/草稿/项目模型时严格命中；非激活会话走确定性默认链防止跨屏串台；未显式指定模型的激活会话尊重当前 a.ModelIdx。
func (a *view) modelIndexForSession(sessionID string) int {
	if len(a.Models) == 0 {
		return -1
	}
	if idx := a.ModelIndexByID(a.explicitSessionModelIDFor(sessionID)); idx >= 0 {
		return idx
	}
	if sessionID == a.ActiveSessionID() && a.ModelIdx >= 0 && a.ModelIdx < len(a.Models) {
		return a.ModelIdx
	}
	return a.defaultModelIndexForSession(sessionID)
}

// modelIndexForPane 返回指定聊天窗格当前应生效的模型下标。
func (a *view) modelIndexForPane(cp *state.ChatPane) int {
	return a.modelIndexForSession(a.paneSessionID(cp))
}

// modelForSession 按目标会话 ID 解析应使用的模型（避免后台出队/分屏/独立窗串台到当前激活窗格）。
func (a *view) modelForSession(sessionID string) (state.ComposerModel, bool) {
	idx := a.modelIndexForSession(sessionID)
	if idx < 0 {
		return state.ComposerModel{}, false
	}
	return a.Models[idx], true
}

// modelForPane 按目标聊天窗格解析应展示与使用的模型。
func (a *view) modelForPane(cp *state.ChatPane) (state.ComposerModel, bool) {
	idx := a.modelIndexForPane(cp)
	if idx < 0 {
		return state.ComposerModel{}, false
	}
	return a.Models[idx], true
}

// activeThinkingEffort 返回当前会话或空白页草稿生效的思考档位；未单独设定时回退全局默认偏好。
func (a *view) activeThinkingEffort() llm.ThinkingEffort {
	return a.thinkingEffortForSession(a.CurrentID)
}

func (a *view) thinkingEffortForPane(cp *state.ChatPane) llm.ThinkingEffort {
	return a.thinkingEffortForSession(a.paneSessionID(cp))
}

func (a *view) thinkingEffortForSession(sessionID string) llm.ThinkingEffort {
	return a.thinkingEffortForSessionDepth(sessionID, 0)
}

func (a *view) thinkingEffortForSessionDepth(sessionID string, depth int) llm.ThinkingEffort {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			if s.ThinkingEffort != "" {
				return parseThinkingEffort(s.ThinkingEffort, a.Prefs.ResolvedThinkingEffort())
			}
			if pid := s.ParentID(); pid != "" && pid != sessionID && depth < 4 {
				return a.thinkingEffortForSessionDepth(pid, depth+1)
			}
		}
	} else if a.Composer.DraftThinkingEffort != "" {
		return parseThinkingEffort(a.Composer.DraftThinkingEffort, a.Prefs.ResolvedThinkingEffort())
	}
	if a.host.ProjectModelOverrideFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pt := strings.TrimSpace(a.host.ProjectModelOverrideFor(cwd).Thinking); pt != "" {
				return parseThinkingEffort(pt, a.Prefs.ResolvedThinkingEffort())
			}
		}
	}
	return a.Prefs.ResolvedThinkingEffort()
}

func parseThinkingEffort(raw string, fallback llm.ThinkingEffort) llm.ThinkingEffort {
	if normalized := llm.NormalizeThinkingEffort(llm.ThinkingEffort(raw)); normalized != "" {
		return normalized
	}
	return fallback
}

// syncSessionModelAndEffortOnSwitch 在切换会话或刷新网关后同步激活会话的模型下标与思考滑杆，不污染全局默认偏好。
func (a *view) syncSessionModelAndEffortOnSwitch() {
	if idx := a.defaultModelIndexForSession(a.CurrentID); idx >= 0 {
		a.ModelIdx = idx
	}
	curEffort := a.activeThinkingEffort()
	options := kit.ThinkingOptions
	if len(a.Models) > 0 {
		m := a.CurrentComposerModel(a.ModelIdx)
		options = kit.ThinkingOptionsForModel(m.SupportsThinking, m.ThinkingOptions)
	}
	a.Overlays.Popovers.ThinkingSliderVal = float64(kit.ThinkingOptionIndex(curEffort, options))
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) sessionIsConnectingOrRetrying(sessionID string) bool {
	var view *state.SessionView
	if sessionID == "" {
		view = a.Draft
	} else {
		view = a.Views[sessionID]
	}
	if view == nil || view.Cancel == nil || len(view.Messages) == 0 {
		return false
	}
	last := view.Messages[len(view.Messages)-1]
	if last.Mine || last.Done {
		return false
	}
	return last.Retry != nil || (last.Text == "" && last.Thinking == "" && len(last.ToolCalls) == 0)
}

func modelHarnessID(m state.ComposerModel) string {
	if !enginecaps.IsExternalEngine(m) {
		return ""
	}
	return cmp.Or(strings.TrimSpace(m.AgentID), strings.TrimSpace(m.PluginID), strings.TrimSpace(m.ProviderID))
}

func (a *view) validateSessionEngineAvailable(sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if a == nil || a.App == nil || sid == "" {
		return nil
	}
	sum, ok := a.FindSession(sid)
	if !ok {
		return nil
	}
	wantHarness := strings.TrimSpace(sum.HarnessID)
	if wantHarness == "plume.default-harness" {
		wantHarness = ""
	}
	if wantHarness != "" {
		for _, m := range a.Models {
			if modelHarnessID(m) == wantHarness {
				return nil
			}
		}
		return fmt.Errorf("bound external engine %q is unavailable; refusing silent fallback", wantHarness)
	}
	// 侧聊等已显式绑定外部引擎模型 ID（eng-...）但插件已卸载时，同样严禁回退到全局默认模型。
	if strings.TrimSpace(sum.Owner) == "plume.side-chat" {
		wantModel := strings.TrimSpace(sum.Model)
		if wantModel != "" && a.ModelIndexByID(wantModel) < 0 {
			for _, m := range a.Models {
				if m.ModelID == wantModel {
					return nil
				}
			}
			return fmt.Errorf("sidechat bound model/engine %q is unavailable; refusing silent fallback", wantModel)
		}
	}
	return nil
}

func (a *view) persistSessionModelOrEffort(sessionID, modelID, effort string) {
	if sessionID == "" {
		return
	}
	updateHarness := modelID != ""
	harnessID := ""
	if updateHarness {
		if idx := a.ModelIndexByID(modelID); idx >= 0 && idx < len(a.Models) {
			harnessID = modelHarnessID(a.Models[idx])
		}
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == sessionID {
			if modelID != "" {
				a.Sessions[i].Model = modelID
				a.Sessions[i].HarnessID = harnessID
			}
			if effort != "" {
				a.Sessions[i].ThinkingEffort = effort
			}
			break
		}
	}
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	if a.Composer.SessionModelPersistGen == nil {
		a.Composer.SessionModelPersistGen = map[string]int{}
	}
	a.Composer.SessionModelPersistGen[sessionID]++
	gen := a.Composer.SessionModelPersistGen[sessionID]
	store, update := a.RT.Data.Store, a.RT.DispatchFn()
	run := func() {
		updated, err := store.SetModelThinkingAndHarness(context.Background(), sessionID, modelID, effort, harnessID, updateHarness)
		if update == nil {
			return
		}
		if err != nil {
			update(func() {
				if a.Composer.SessionModelPersistGen[sessionID] != gen {
					return
				}
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.host.ReloadSessions()
			})
			return
		}
		update(func() {
			if a.Composer.SessionModelPersistGen[sessionID] != gen {
				return
			}
			a.host.ReplaceSessionSummary(updated)
		})
	}
	// 优先走串行 DBWriter 队列，保证快切模型/思考档位 A -> B 时磁盘落盘严格按 UI 提交顺序收敛为 B。
	if a.RT.Data.DBWriter != nil {
		a.RT.Data.DBWriter.Submit(run)
		return
	}
	go run()
}

// chooseModel 为当前激活窗格选择模型。
func (a *view) chooseModel(index int) {
	a.chooseModelForPane(a.ActivePane(), index)
}

// chooseModelForPane 为指定窗格所绑定的会话选择模型：
// - 在空白页选择：若首句正在连接/等重试弹确认重发，否则仅记为草稿临时选择（不改全局默认）；
// - 在已有会话选择：若正连接/等待重试弹确认重发，否则记入该会话独立模型，且仅在命中激活窗格时同步全局 ModelIdx。
func (a *view) chooseModelForPane(cp *state.ChatPane, index int) {
	if index < 0 || index >= len(a.Models) {
		return
	}
	targetSID := a.paneSessionID(cp)
	curIdx := a.modelIndexForSession(targetSID)
	chosen := a.Models[index]
	// 已有消息的会话禁止跨外部执行引擎切换，避免割裂黑盒引擎的原生会话与工具账本。
	if !a.sessionEngineLockFor(targetSID).Allows(chosen) {
		return
	}
	if curIdx != index && a.sessionIsConnectingOrRetrying(targetSID) {
		a.Overlays.Confirms.ModelSwitch = &state.ModelSwitchConfirmState{
			SessionID: targetSID,
			ModelIdx:  index,
			ModelID:   chosen.Id,
			ModelName: chosen.Name,
		}
		a.Signals.Notify(kit.DomainOverlays)
		return
	}
	if cp == nil || a.IsActivePane(cp) {
		a.ModelIdx = index
	}
	if targetSID == "" {
		a.Composer.DraftModelID = chosen.Id
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		return
	}
	a.persistSessionModelOrEffort(targetSID, chosen.Id, "")
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

func (a *view) chooseThinkingEffortForCurrent(nextEffort llm.ThinkingEffort) {
	a.chooseThinkingEffortForPane(a.ActivePane(), nextEffort)
}

func (a *view) chooseThinkingEffortForPane(cp *state.ChatPane, nextEffort llm.ThinkingEffort) {
	targetSID := a.paneSessionID(cp)
	if targetSID == "" {
		a.Composer.DraftThinkingEffort = string(nextEffort)
		a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		return
	}
	a.persistSessionModelOrEffort(targetSID, "", string(nextEffort))
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
}

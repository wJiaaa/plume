// session_model_memory.go 实现按会话独立记忆模型与思考档位、连接/等重试切换模型确认重发与递归后续会话采集。
package modelmenu

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// currentSessionModelID 返回当前会话或空白页草稿优先使用的模型 ID；未单独选过时回退全局默认 a.prefs.Model。
func (a *view) currentSessionModelID() string {
	return a.sessionModelIDFor(a.CurrentID)
}

func (a *view) sessionModelIDFor(sessionID string) string {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && s.Model != "" {
			return s.Model
		}
	} else if a.DraftModelID != "" {
		return a.DraftModelID
	}
	if a.Bus.EffectiveProjectConfigFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pm := strings.TrimSpace(a.Bus.EffectiveProjectConfigFor(cwd).Effective.DefaultModel); pm != "" {
				return pm
			}
		}
	}
	return a.Prefs.Model
}

// modelForSession 按目标会话 ID 解析应使用的模型（避免后台出队/独立窗串台到主窗当前会话）。
func (a *view) modelForSession(sessionID string) (state.ComposerModel, bool) {
	if len(a.Models) == 0 {
		return state.ComposerModel{}, false
	}
	if idx := a.ModelIndexByID(a.sessionModelIDFor(sessionID)); idx >= 0 {
		return a.Models[idx], true
	}
	return a.ActiveModel()
}

// activeThinkingEffort 返回当前会话或空白页草稿生效的思考档位；未单独设定时回退全局默认偏好。
func (a *view) activeThinkingEffort() llm.ThinkingEffort {
	return a.thinkingEffortForSession(a.CurrentID)
}

func (a *view) thinkingEffortForSession(sessionID string) llm.ThinkingEffort {
	if sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok && s.ThinkingEffort != "" {
			return parseThinkingEffort(s.ThinkingEffort, a.Prefs.ResolvedThinkingEffort())
		}
	} else if a.DraftThinkingEffort != "" {
		return parseThinkingEffort(a.DraftThinkingEffort, a.Prefs.ResolvedThinkingEffort())
	}
	if a.Bus.EffectiveProjectConfigFor != nil {
		if cwd := a.SessionCWD(sessionID); cwd != "" {
			if pt := strings.TrimSpace(a.Bus.EffectiveProjectConfigFor(cwd).Effective.Thinking); pt != "" {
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

// syncSessionModelAndEffortOnSwitch 在切换会话或刷新网关后同步模型选择下标与思考滑杆，不污染全局默认偏好。
func (a *view) syncSessionModelAndEffortOnSwitch() {
	wantModel := a.currentSessionModelID()
	if idx := a.ModelIndexByID(wantModel); idx >= 0 {
		a.ModelIdx = idx
	} else if idx := a.ModelIndexByID(a.Prefs.Model); idx >= 0 {
		a.ModelIdx = idx
	} else if idx := a.ModelIndexByID("magpie/" + a.Gateway.DefaultModel); idx >= 0 {
		a.ModelIdx = idx
	} else if len(a.Models) > 0 {
		a.ModelIdx = 0
	}
	curEffort := a.activeThinkingEffort()
	options := kit.ThinkingOptions
	if len(a.Models) > 0 {
		options = func(m state.ComposerModel) []kit.ThinkingOption {
			return kit.ThinkingOptionsForModel(m.SupportsThinking, m.ThinkingOptions)
		}(a.CurrentComposerModel(a.ModelIdx))
	}
	a.ThinkingSliderVal = float64(kit.ThinkingOptionIndex(curEffort, options))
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

func (a *view) persistSessionModelOrEffort(sessionID, modelID, effort string) {
	if sessionID == "" {
		return
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == sessionID {
			if modelID != "" {
				a.Sessions[i].Model = modelID
			}
			if effort != "" {
				a.Sessions[i].ThinkingEffort = effort
			}
			break
		}
	}
	if a.Store == nil {
		return
	}
	if a.SessionModelPersistGen == nil {
		a.SessionModelPersistGen = map[string]int{}
	}
	a.SessionModelPersistGen[sessionID]++
	gen := a.SessionModelPersistGen[sessionID]
	store, update := a.Store, a.Update
	go func() {
		updated, err := store.SetModelAndThinking(context.Background(), sessionID, modelID, effort)
		if update == nil {
			return
		}
		if err != nil {
			update(func() {
				if a.SessionModelPersistGen[sessionID] != gen {
					return
				}
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.Bus.ReloadSessions()
			})
			return
		}
		update(func() {
			if a.SessionModelPersistGen[sessionID] != gen {
				return
			}
			a.Bus.ReplaceSessionSummary(updated)
		})
	}()
}

// chooseModel 是人在输入框模型菜单里选了一个模型：
// - 在空白页选择：若首句正在连接/等重试弹确认重发，否则仅记为草稿临时选择（不改全局默认）；
// - 在已有会话选择：若正连接/等待重试弹确认重发，否则记入该会话独立模型。
func (a *view) chooseModel(index int) {
	if index < 0 || index >= len(a.Models) {
		return
	}
	chosen := a.Models[index]
	if a.ModelIdx != index && a.sessionIsConnectingOrRetrying(a.CurrentID) {
		a.ModelSwitchConfirm = &state.ModelSwitchConfirmState{
			SessionID: a.CurrentID,
			ModelIdx:  index,
			ModelID:   chosen.Id,
			ModelName: chosen.Name,
		}
		return
	}
	a.ModelIdx = index
	if a.CurrentID == "" {
		a.DraftModelID = chosen.Id
		return
	}
	a.persistSessionModelOrEffort(a.CurrentID, chosen.Id, "")
}

func (a *view) chooseThinkingEffortForCurrent(nextEffort llm.ThinkingEffort) {
	if a.CurrentID == "" {
		a.DraftThinkingEffort = string(nextEffort)
		return
	}
	a.persistSessionModelOrEffort(a.CurrentID, "", string(nextEffort))
}

func (a *view) confirmModelSwitchAndResend() {
	st := a.ModelSwitchConfirm
	if st == nil {
		return
	}
	a.ModelSwitchConfirm = nil
	idx := a.ModelIndexByID(st.ModelID)
	if idx < 0 {
		return
	}
	a.ModelIdx = idx
	if st.SessionID == "" {
		a.DraftModelID = st.ModelID
	} else {
		a.persistSessionModelOrEffort(st.SessionID, st.ModelID, "")
	}
	var view *state.SessionView
	if st.SessionID == "" {
		view = a.Draft
	} else {
		view = a.Views[st.SessionID]
	}
	if view == nil {
		return
	}
	// 提取当前轮最后一条用户消息（完整保留文字、图片附件与数据库 seq，避免丢附件或产生重复气泡）。
	var resend *state.PendingModelResend
	for i := len(view.Messages) - 1; i >= 0; i-- {
		msg := view.Messages[i]
		if msg.Mine && (strings.TrimSpace(msg.Text) != "" || len(msg.Images) > 0) {
			resend = &state.PendingModelResend{
				MsgID:   msg.Id,
				Seq:     msg.Seq,
				Text:    msg.Text,
				Images:  append([]llm.Content(nil), msg.Images...),
				ModelID: st.ModelID,
			}
			break
		}
	}
	if resend == nil {
		if view.Cancel != nil {
			view.Cancel()
		}
		return
	}
	if view.Cancel != nil {
		// 先挂起原位重发载荷再取消旧轮，待 finishReply 确认旧轮收敛后直接截断并按新模型重发。
		view.PendingResend = resend
		view.Cancel()
		return
	}
	a.executeModelResend(view, resend)
}

// executeModelResend 原位截断旧轮的失败/中止消息，再用新模型重新发起该轮请求（不产生重复用户气泡）。
func (a *view) executeModelResend(view *state.SessionView, req *state.PendingModelResend) {
	if view == nil || req == nil || view.Compacting || view.Truncating {
		return
	}
	model, ok := a.modelForSession(view.Id)
	if idx := a.ModelIndexByID(req.ModelID); idx >= 0 {
		model = a.Models[idx]
		ok = true
	}
	if !ok {
		return
	}
	// 刷新最新 seq：连接/重试期确认时 user.seq 可能还是 -1，待旧轮取消收尾后 app_turn.go 已把真实 UserSeq 回填到该消息。
	if req.Seq < 0 {
		for i := len(view.Messages) - 1; i >= 0; i-- {
			msg := view.Messages[i]
			if (req.MsgID != 0 && msg.Id == req.MsgID) || (req.MsgID == 0 && msg.Mine) {
				if msg.Seq >= 0 {
					req.Seq = msg.Seq
				}
				break
			}
		}
	}
	// 截断内存中旧轮用户消息及后续回复的辅助动作（仅在无持久化或 SQLite 截断成功后执行，避免失败时丢失内存状态）。
	trimLastUserTurn := func() {
		cutIdx := len(view.Messages)
		for i := len(view.Messages) - 1; i >= 0; i-- {
			msg := view.Messages[i]
			if (req.MsgID != 0 && msg.Id == req.MsgID) || (req.MsgID == 0 && msg.Mine) {
				cutIdx = i
				break
			}
		}
		view.Messages = view.Messages[:cutIdx]
	}
	if view.Id == "" || a.Store == nil || req.Seq < 0 {
		trimLastUserTurn()
		a.Bus.StartTurn(view, req.Text, req.Images, false, model)
		return
	}
	view.Truncating = true
	if a.Agent != nil && view.Id != "" {
		a.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	store, update, sid, seq := a.Store, a.Update, view.Id, req.Seq
	presets, lifeCtx := a.AgentRuntime.PromptPresets, a.LifeCtx
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		ctxRec, ctxErr := store.Context(context.Background(), sid)
		if err == nil && updated.MessageCount == 0 && presets != nil {
			presets.Forget(sid)
		}
		if update != nil {
			update(func() {
				view.Truncating = false
				if view.Disposed || a.Views[sid] != view {
					return
				}
				if err != nil {
					a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
					return
				}
				trimLastUserTurn()
				if ctxErr == nil {
					view.CompactionRuns = ctxRec.Runs
					view.ContextEstimate = ctxRec.Estimate
				} else {
					view.CompactionRuns = nil
					view.ContextEstimate = nil
				}
				view.LastStop = updated.Stop
				a.Bus.ReplaceSessionSummary(updated)
				if a.Bus.NotifyPopoutWindows != nil {
					a.Bus.NotifyPopoutWindows()
				}
				a.Bus.StartTurn(view, req.Text, req.Images, false, model)
			})
		}
	}()
}

func (a *view) buildModelSwitchConfirmDialog(c *ui.Context, p theme.Palette) {
	st := a.ModelSwitchConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "mswitch-backdrop",
		DialogKey:    "mswitch-dialog",
		Width:        400,
		EstHeight:    176,
		Title:        m.ModelSwitchResendTitle(),
		Detail:       m.ModelSwitchResendDetail(st.ModelName),
		CancelKey:    "mswitch-cancel",
		ConfirmKey:   "mswitch-confirm",
		ConfirmLabel: m.ModelSwitchResendConfirm(),
		ConfirmTone:  kit.DialogTonePrimary,
		OnCancel:     func() { a.ModelSwitchConfirm = nil },
		OnConfirm:    a.confirmModelSwitchAndResend,
	})
}

// sessionDescendants 递归找出所有从 rootID 分叉或派生的后续会话 ID（保持拓扑子代顺序）。
func (a *view) sessionDescendants(rootID string) []string {
	if rootID == "" {
		return nil
	}
	childrenOf := map[string][]string{}
	for _, s := range a.Sessions {
		if pid := s.ParentID(); pid != "" {
			childrenOf[pid] = append(childrenOf[pid], s.ID)
		}
	}
	visited := map[string]bool{rootID: true}
	var out []string
	var walk func(id string)
	walk = func(id string) {
		for _, cid := range childrenOf[id] {
			if visited[cid] {
				continue
			}
			visited[cid] = true
			out = append(out, cid)
			walk(cid)
		}
	}
	walk(rootID)
	return out
}

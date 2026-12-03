// session_model_memory.go 实现按会话独立记忆模型与思考档位、连接/等重试切换模型确认重发与递归后续会话采集。
package main

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
)

type modelSwitchConfirmState struct {
	sessionID string
	modelIdx  int
	modelID   string
	modelName string
}

// currentSessionModelID 返回当前会话或空白页草稿优先使用的模型 ID；未单独选过时回退全局默认 a.prefs.Model。
func (a *app) currentSessionModelID() string {
	return a.sessionModelIDFor(a.currentID)
}

func (a *app) sessionModelIDFor(sessionID string) string {
	if sessionID != "" {
		if s, ok := a.findSession(sessionID); ok && s.Model != "" {
			return s.Model
		}
	} else if a.draftModelID != "" {
		return a.draftModelID
	}
	return a.prefs.Model
}

// modelForSession 按目标会话 ID 解析应使用的模型（避免后台出队/独立窗串台到主窗当前会话）。
func (a *app) modelForSession(sessionID string) (composerModel, bool) {
	if len(a.models) == 0 {
		return composerModel{}, false
	}
	if idx := a.modelIndexByID(a.sessionModelIDFor(sessionID)); idx >= 0 {
		return a.models[idx], true
	}
	return a.activeModel()
}

// activeThinkingEffort 返回当前会话或空白页草稿生效的思考档位；未单独设定时回退全局默认偏好。
func (a *app) activeThinkingEffort() llm.ThinkingEffort {
	return a.thinkingEffortForSession(a.currentID)
}

func (a *app) thinkingEffortForSession(sessionID string) llm.ThinkingEffort {
	if sessionID != "" {
		if s, ok := a.findSession(sessionID); ok && s.ThinkingEffort != "" {
			return parseThinkingEffort(s.ThinkingEffort, a.prefs.thinkingEffort())
		}
	} else if a.draftThinkingEffort != "" {
		return parseThinkingEffort(a.draftThinkingEffort, a.prefs.thinkingEffort())
	}
	return a.prefs.thinkingEffort()
}

func parseThinkingEffort(raw string, fallback llm.ThinkingEffort) llm.ThinkingEffort {
	if normalized := llm.NormalizeThinkingEffort(llm.ThinkingEffort(raw)); normalized != "" {
		return normalized
	}
	return fallback
}

// syncSessionModelAndEffortOnSwitch 在切换会话或刷新网关后同步模型选择下标与思考滑杆，不污染全局默认偏好。
func (a *app) syncSessionModelAndEffortOnSwitch() {
	wantModel := a.currentSessionModelID()
	if idx := a.modelIndexByID(wantModel); idx >= 0 {
		a.modelIdx = idx
	} else if idx := a.modelIndexByID(a.prefs.Model); idx >= 0 {
		a.modelIdx = idx
	} else if idx := a.modelIndexByID("magpie/" + a.gateway.DefaultModel); idx >= 0 {
		a.modelIdx = idx
	} else if len(a.models) > 0 {
		a.modelIdx = 0
	}
	curEffort := a.activeThinkingEffort()
	options := thinkingOptions
	if len(a.models) > 0 {
		options = thinkingOptionsForModel(a.currentComposerModel(a.modelIdx))
	}
	a.thinkingSliderVal = float64(thinkingOptionIndex(curEffort, options))
}

func (a *app) sessionIsConnectingOrRetrying(sessionID string) bool {
	var view *sessionView
	if sessionID == "" {
		view = a.draft
	} else {
		view = a.views[sessionID]
	}
	if view == nil || view.cancel == nil || len(view.messages) == 0 {
		return false
	}
	last := view.messages[len(view.messages)-1]
	if last.mine || last.done {
		return false
	}
	return last.retry != nil || (last.text == "" && last.thinking == "" && len(last.toolCalls) == 0)
}

func (a *app) persistSessionModelOrEffort(sessionID, modelID, effort string) {
	if sessionID == "" {
		return
	}
	for i := range a.sessions {
		if a.sessions[i].ID == sessionID {
			if modelID != "" {
				a.sessions[i].Model = modelID
			}
			if effort != "" {
				a.sessions[i].ThinkingEffort = effort
			}
			break
		}
	}
	if a.store == nil {
		return
	}
	if a.sessionModelPersistGen == nil {
		a.sessionModelPersistGen = map[string]int{}
	}
	a.sessionModelPersistGen[sessionID]++
	gen := a.sessionModelPersistGen[sessionID]
	store, update := a.store, a.update
	go func() {
		updated, err := store.SetModelAndThinking(context.Background(), sessionID, modelID, effort)
		if update == nil {
			return
		}
		if err != nil {
			update(func() {
				if a.sessionModelPersistGen[sessionID] != gen {
					return
				}
				a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
				a.reloadSessions()
			})
			return
		}
		update(func() {
			if a.sessionModelPersistGen[sessionID] != gen {
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

// chooseModel 是人在输入框模型菜单里选了一个模型：
// - 在空白页选择：若首句正在连接/等重试弹确认重发，否则仅记为草稿临时选择（不改全局默认）；
// - 在已有会话选择：若正连接/等待重试弹确认重发，否则记入该会话独立模型。
func (a *app) chooseModel(index int) {
	if index < 0 || index >= len(a.models) {
		return
	}
	chosen := a.models[index]
	if a.modelIdx != index && a.sessionIsConnectingOrRetrying(a.currentID) {
		a.modelSwitchConfirm = &modelSwitchConfirmState{
			sessionID: a.currentID,
			modelIdx:  index,
			modelID:   chosen.id,
			modelName: chosen.name,
		}
		return
	}
	a.modelIdx = index
	if a.currentID == "" {
		a.draftModelID = chosen.id
		return
	}
	a.persistSessionModelOrEffort(a.currentID, chosen.id, "")
}

func (a *app) chooseThinkingEffortForCurrent(nextEffort llm.ThinkingEffort) {
	if a.currentID == "" {
		a.draftThinkingEffort = string(nextEffort)
		return
	}
	a.persistSessionModelOrEffort(a.currentID, "", string(nextEffort))
}

func (a *app) confirmModelSwitchAndResend() {
	st := a.modelSwitchConfirm
	if st == nil {
		return
	}
	a.modelSwitchConfirm = nil
	idx := a.modelIndexByID(st.modelID)
	if idx < 0 {
		return
	}
	a.modelIdx = idx
	if st.sessionID == "" {
		a.draftModelID = st.modelID
	} else {
		a.persistSessionModelOrEffort(st.sessionID, st.modelID, "")
	}
	var view *sessionView
	if st.sessionID == "" {
		view = a.draft
	} else {
		view = a.views[st.sessionID]
	}
	if view == nil {
		return
	}
	// 提取当前轮最后一条用户消息（完整保留文字、图片附件与数据库 seq，避免丢附件或产生重复气泡）。
	var resend *pendingModelResend
	for i := len(view.messages) - 1; i >= 0; i-- {
		msg := view.messages[i]
		if msg.mine && (strings.TrimSpace(msg.text) != "" || len(msg.images) > 0) {
			resend = &pendingModelResend{
				msgID:   msg.id,
				seq:     msg.seq,
				text:    msg.text,
				images:  append([]llm.Content(nil), msg.images...),
				modelID: st.modelID,
			}
			break
		}
	}
	if resend == nil {
		if view.cancel != nil {
			view.cancel()
		}
		return
	}
	if view.cancel != nil {
		// 先挂起原位重发载荷再取消旧轮，待 finishReply 确认旧轮收敛后直接截断并按新模型重发。
		view.pendingResend = resend
		view.cancel()
		return
	}
	a.executeModelResend(view, resend)
}

// executeModelResend 原位截断旧轮的失败/中止消息，再用新模型重新发起该轮请求（不产生重复用户气泡）。
func (a *app) executeModelResend(view *sessionView, req *pendingModelResend) {
	if view == nil || req == nil {
		return
	}
	model, ok := a.modelForSession(view.id)
	if idx := a.modelIndexByID(req.modelID); idx >= 0 {
		model = a.models[idx]
		ok = true
	}
	if !ok {
		return
	}
	// 刷新最新 seq：连接/重试期确认时 user.seq 可能还是 -1，待旧轮取消收尾后 app_turn.go 已把真实 UserSeq 回填到该消息。
	if req.seq < 0 {
		for i := len(view.messages) - 1; i >= 0; i-- {
			msg := view.messages[i]
			if (req.msgID != 0 && msg.id == req.msgID) || (req.msgID == 0 && msg.mine) {
				if msg.seq >= 0 {
					req.seq = msg.seq
				}
				break
			}
		}
	}
	// 截断内存中旧轮用户消息及后续回复的辅助动作（仅在无持久化或 SQLite 截断成功后执行，避免失败时丢失内存状态）。
	trimLastUserTurn := func() {
		cutIdx := len(view.messages)
		for i := len(view.messages) - 1; i >= 0; i-- {
			msg := view.messages[i]
			if (req.msgID != 0 && msg.id == req.msgID) || (req.msgID == 0 && msg.mine) {
				cutIdx = i
				break
			}
		}
		view.messages = view.messages[:cutIdx]
	}
	if view.id == "" || a.store == nil || req.seq < 0 {
		trimLastUserTurn()
		a.startTurn(view, req.text, req.images, false, model)
		return
	}
	view.truncating = true
	store, update, sid, seq := a.store, a.update, view.id, req.seq
	go func() {
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		if update != nil {
			update(func() {
				view.truncating = false
				if err != nil {
					a.pushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
					return
				}
				trimLastUserTurn()
				a.replaceSessionSummary(updated)
				a.startTurn(view, req.text, req.images, false, model)
			})
		}
	}()
}

func (a *app) buildModelSwitchConfirmDialog(c *ui.Context, p palette) {
	st := a.modelSwitchConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "mswitch-backdrop",
		dialogKey:    "mswitch-dialog",
		width:        400,
		estHeight:    176,
		title:        m.ModelSwitchResendTitle(),
		detail:       m.ModelSwitchResendDetail(st.modelName),
		cancelKey:    "mswitch-cancel",
		confirmKey:   "mswitch-confirm",
		confirmLabel: m.ModelSwitchResendConfirm(),
		confirmTone:  dialogTonePrimary,
		onCancel:     func() { a.modelSwitchConfirm = nil },
		onConfirm:    a.confirmModelSwitchAndResend,
	})
}

// sessionDescendants 递归找出所有从 rootID 分叉或派生的后续会话 ID（保持拓扑子代顺序）。
func (a *app) sessionDescendants(rootID string) []string {
	if rootID == "" {
		return nil
	}
	childrenOf := map[string][]string{}
	for _, s := range a.sessions {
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

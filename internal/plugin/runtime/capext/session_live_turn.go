// session_live_turn.go 实现 SessionLiveHub 的回合执行态更新（步骤起止、流重置、50ms 文本增量合批、
// 工具槽位增改与 ID 纠偏、重试/压缩态、回合结束冲刷）及阶段优先级/UTF-8 切片辅助函数。
package capext

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/infra/redact"
)

// RecordStepStart 记录单轮内新推理步骤开始：先刷出前一步残留文本增量，再递增 streamGen 并清空上一步工具与重试态。
func (h *SessionLiveHub) RecordStepStart(sessionID, turnID string, stepIndex int) {
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		var emits []pendingLiveEmit
		if st.deltaBuf.Len() > 0 {
			emits = append(emits, h.drainDeltaLocked(sid, st)...)
		}
		if tid := strings.TrimSpace(turnID); tid != "" {
			st.turnID = tid
		}
		if stepIndex >= 0 {
			st.stepIndex = stepIndex
		}
		st.streamGen++
		st.running = true
		st.thinking = true
		st.streaming = false
		st.tools = nil
		st.toolsTotal = 0
		st.retry = nil
		st.hasStatus = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
}

// RecordStepReset 处理模型流式重试重置：立即作废待发 50ms 文本增量、递增 streamGen 并发送 Reset=true 帧。
func (h *SessionLiveHub) RecordStepReset(sessionID, turnID string, stepIndex int) {
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		st.deltaGen++
		if st.deltaTimer != nil {
			st.deltaTimer.Stop()
			st.deltaTimer = nil
		}
		st.deltaBuf.Reset()
		st.headerDirtyForNonDraft = false
		if tid := strings.TrimSpace(turnID); tid != "" {
			st.turnID = tid
		}
		if stepIndex >= 0 {
			st.stepIndex = stepIndex
		}
		st.streamGen++
		st.running = true
		st.thinking = true
		st.streaming = false
		st.tools = nil
		st.toolsTotal = 0
		st.retry = nil
		st.hasStatus = true
		return []pendingLiveEmit{{
			frame:              h.nextHeaderFrameLocked(sid, st, true),
			includeNonDraftObs: true,
		}}
	})
}

// RecordThinking 记录模型思考态进入（仅在阶段变化或重试恢复时发帧，避免思考令牌高频刷屏）。
func (h *SessionLiveHub) RecordThinking(sessionID, turnID string, stepIndex int) {
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		prevStatus := st.hasStatus
		prevPhase := computeLivePhase(st)
		hadRetry := st.retry != nil
		if tid := strings.TrimSpace(turnID); tid != "" {
			st.turnID = tid
		}
		if stepIndex >= 0 {
			st.stepIndex = stepIndex
		}
		st.running = true
		st.thinking = true
		st.retry = nil
		st.hasStatus = true
		if prevStatus && !hadRetry && computeLivePhase(st) == prevPhase {
			return nil
		}
		return []pendingLiveEmit{{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		}}
	})
}

// AppendTextDelta 追加模型流式文本增量：存在 ObserveDrafts 观察者时使用 strings.Builder 按 50ms 合批并做 UTF-8 安全切片；
// 无正文观察者时零文本缓冲，仅在阶段切换或重试恢复时发送一次状态头帧。
func (h *SessionLiveHub) AppendTextDelta(sessionID, turnID string, stepIndex int, delta string) {
	if delta == "" {
		return
	}
	if !utf8.ValidString(delta) {
		delta = strings.ToValidUTF8(delta, "")
		if delta == "" {
			return
		}
	}
	anyDraftObs := h.hasReadyDraftObservers()

	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		prevPhase := computeLivePhase(st)
		hadRetry := st.retry != nil
		if tid := strings.TrimSpace(turnID); tid != "" {
			st.turnID = tid
		}
		if stepIndex >= 0 {
			st.stepIndex = stepIndex
		}
		st.running = true
		st.streaming = true
		st.retry = nil
		st.hasStatus = true
		phaseChanged := computeLivePhase(st) != prevPhase || hadRetry

		if !anyDraftObs {
			if !phaseChanged {
				return nil
			}
			return []pendingLiveEmit{{
				frame:              h.nextHeaderFrameLocked(sid, st, false),
				includeNonDraftObs: true,
			}}
		}

		if phaseChanged {
			st.headerDirtyForNonDraft = true
		}
		st.deltaBuf.WriteString(delta)
		if st.deltaBuf.Len() >= maxLiveTextDeltaBytes {
			return h.drainDeltaLocked(sid, st)
		}
		if st.deltaTimer == nil {
			gen := st.deltaGen
			st.deltaTimer = h.clock.AfterFunc(h.interval, func() {
				h.flushDeltaTimer(sid, gen)
			})
		}
		return nil
	})
}

// UpsertTool 更新或新增当前步骤中的单条工具执行槽位，并在进入工具阶段前先刷出待发文本增量。
func (h *SessionLiveHub) UpsertTool(sessionID string, tool pluginapi.LiveToolSlot) {
	norm, ok := normalizeLiveToolSlot(tool)
	if !ok {
		return
	}
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		var emits []pendingLiveEmit
		if norm.Status == "pending" || norm.Status == "running" {
			if st.deltaBuf.Len() > 0 {
				emits = append(emits, h.drainDeltaLocked(sid, st)...)
			}
			st.streaming = false
			st.running = true
			st.retry = nil
		}
		updated := false
		for i := range st.tools {
			if st.tools[i].CallID == norm.CallID {
				if norm.Name != "" {
					st.tools[i].Name = norm.Name
				}
				st.tools[i].Status = norm.Status
				if norm.Summary != "" || norm.Status == "done" || norm.Status == "error" {
					st.tools[i].Summary = norm.Summary
				}
				updated = true
				break
			}
		}
		if !updated {
			st.tools = append(st.tools, norm)
		}
		st.toolsTotal = len(st.tools)
		st.hasStatus = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
}

// UpdateTools 以规范化后的全量工具槽位切片替换当前会话的活跃工具表并广播状态帧。
func (h *SessionLiveHub) UpdateTools(sessionID string, tools []pluginapi.LiveToolSlot, total int) {
	norm := make([]pluginapi.LiveToolSlot, 0, len(tools))
	hasActive := false
	for _, t := range tools {
		if clean, ok := normalizeLiveToolSlot(t); ok {
			norm = append(norm, clean)
			if clean.Status == "pending" || clean.Status == "running" {
				hasActive = true
			}
		}
	}
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		var emits []pendingLiveEmit
		if hasActive {
			if st.deltaBuf.Len() > 0 {
				emits = append(emits, h.drainDeltaLocked(sid, st)...)
			}
			st.streaming = false
			st.running = true
			st.retry = nil
		}
		st.tools = norm
		st.toolsTotal = max(total, len(norm))
		st.hasStatus = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
}

// ReconcileToolID 在流式工具调用 ID 纠偏时原子迁移槽位标识并同步通知观察者，防止旧 ID 残留在活跃列表中。
func (h *SessionLiveHub) ReconcileToolID(sessionID, oldID, newID string) {
	oldClean := strings.TrimSpace(oldID)
	newClean := strings.TrimSpace(newID)
	if oldClean == "" || newClean == "" || oldClean == newClean {
		return
	}
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		oldIdx, newIdx := -1, -1
		for i := range st.tools {
			switch st.tools[i].CallID {
			case oldClean:
				oldIdx = i
			case newClean:
				newIdx = i
			}
		}
		if oldIdx < 0 {
			return nil
		}
		if newIdx >= 0 {
			if st.tools[newIdx].Summary == "" {
				st.tools[newIdx].Summary = st.tools[oldIdx].Summary
			}
			st.tools = slices.Delete(st.tools, oldIdx, oldIdx+1)
		} else {
			st.tools[oldIdx].CallID = newClean
		}
		st.toolsTotal = len(st.tools)
		return []pendingLiveEmit{{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		}}
	})
}

// UpdateRetry 更新或清除会话当前模型重试状态。
func (h *SessionLiveHub) UpdateRetry(sessionID string, retry *pluginapi.LiveRetryState) {
	var clean *pluginapi.LiveRetryState
	if retry != nil {
		cp := *retry
		cp.Attempt = max(0, cp.Attempt)
		cp.MaxAttempts = max(0, cp.MaxAttempts)
		cp.DelayMs = max(0, cp.DelayMs)
		cp.Reason = clipRunes(redact.Text(strings.TrimSpace(cp.Reason)), pluginapi.MaxLiveRetryReasonRunes)
		clean = &cp
	}
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		if liveRetryEqual(st.retry, clean) {
			return nil
		}
		st.retry = clean
		st.hasStatus = true
		return []pendingLiveEmit{{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		}}
	})
}

// SetCompacting 更新会话上下文压缩阶段标记（优先级高于工具与流式阶段，低于 waiting_approval）。
func (h *SessionLiveHub) SetCompacting(sessionID string, compacting bool) {
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		if st.compacting == compacting {
			return nil
		}
		var emits []pendingLiveEmit
		if compacting && st.deltaBuf.Len() > 0 {
			emits = append(emits, h.drainDeltaLocked(sid, st)...)
		}
		st.compacting = compacting
		st.hasStatus = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
}

// FinishSession 结算回合运行态：先刷出末段未发文本增量，再作废旧 50ms 定时器并发送空闲终态帧。
func (h *SessionLiveHub) FinishSession(sessionID string) {
	h.withSession(sessionID, func(sid string, st *liveSessionState) []pendingLiveEmit {
		var emits []pendingLiveEmit
		if st.deltaBuf.Len() > 0 {
			emits = append(emits, h.drainDeltaLocked(sid, st)...)
		} else {
			st.deltaGen++
			if st.deltaTimer != nil {
				st.deltaTimer.Stop()
				st.deltaTimer = nil
			}
		}
		st.running = false
		st.streaming = false
		st.thinking = false
		st.compacting = false
		st.tools = nil
		st.toolsTotal = 0
		st.retry = nil
		st.hasStatus = true
		return append(emits, pendingLiveEmit{
			frame:              h.nextHeaderFrameLocked(sid, st, false),
			includeNonDraftObs: true,
		})
	})
}

func (h *SessionLiveHub) flushDeltaTimer(sid string, gen uint64) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	st := h.sessions[sid]
	slot := h.slots[sid]
	if st == nil || slot == nil || st.deltaGen != gen {
		h.mu.Unlock()
		return
	}
	h.mu.Unlock()

	slot.emitMu.Lock()
	defer slot.emitMu.Unlock()

	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	st = h.sessions[sid]
	if st == nil || st.deltaGen != gen || st.deltaBuf.Len() == 0 {
		h.mu.Unlock()
		return
	}
	emits := h.drainDeltaLocked(sid, st)
	h.mu.Unlock()

	h.dispatchEmits(sid, emits)
}

func (h *SessionLiveHub) drainDeltaLocked(sid string, st *liveSessionState) []pendingLiveEmit {
	st.deltaGen++
	if st.deltaTimer != nil {
		st.deltaTimer.Stop()
		st.deltaTimer = nil
	}
	text := st.deltaBuf.String()
	st.deltaBuf.Reset()
	includeNonDraft := st.headerDirtyForNonDraft
	st.headerDirtyForNonDraft = false
	if text == "" {
		return nil
	}
	chunks := splitLiveUTF8Chunks(text, maxLiveTextDeltaBytes)
	out := make([]pendingLiveEmit, 0, len(chunks))
	for i, chunk := range chunks {
		st.seq++
		out = append(out, pendingLiveEmit{
			frame:              h.buildFrameLocked(sid, st, false, chunk),
			includeNonDraftObs: includeNonDraft && i == 0,
		})
	}
	return out
}

func (h *SessionLiveHub) nextHeaderFrameLocked(sid string, st *liveSessionState, reset bool) pluginapi.SessionLiveFrame {
	st.seq++
	return h.buildFrameLocked(sid, st, reset, "")
}

func (h *SessionLiveHub) buildFrameLocked(sid string, st *liveSessionState, reset bool, textDelta string) pluginapi.SessionLiveFrame {
	var retryCopy *pluginapi.LiveRetryState
	if st.retry != nil {
		cp := *st.retry
		retryCopy = &cp
	}
	return pluginapi.SessionLiveFrame{
		SessionID:        sid,
		Seq:              st.seq,
		TurnID:           st.turnID,
		StepIndex:        st.stepIndex,
		StreamGen:        st.streamGen,
		Reset:            reset,
		Phase:            computeLivePhase(st),
		Running:          st.running,
		Done:             st.done,
		Active:           st.active,
		WaitingCount:     st.waitingCount,
		ActiveTools:      selectActiveToolSlots(st.tools),
		ActiveToolsTotal: st.toolsTotal,
		Retry:            retryCopy,
		StartedAtMs:      st.startedAtMs,
		FinishedAtMs:     st.finishedAtMs,
		ObservedAtMs:     h.clock.Now().UnixMilli(),
		TextDelta:        textDelta,
	}
}

func (h *SessionLiveHub) dispatchEmits(sid string, emits []pendingLiveEmit) {
	if len(emits) == 0 || h.readyObservers == nil || h.emit == nil {
		return
	}
	obsList := h.readyObservers()
	if len(obsList) == 0 {
		return
	}
	needOwner := slices.ContainsFunc(obsList, func(obs ReadyLiveObserver) bool {
		return obs.Observe == pluginapi.StewardObserveOwned
	})
	owner := ""
	if needOwner {
		owner = h.resolveSessionOwner(sid)
	}
	for _, item := range emits {
		for _, obs := range obsList {
			if obs.Observe == pluginapi.StewardObserveOwned && (owner == "" || !strings.EqualFold(owner, obs.PluginID)) {
				continue
			}
			if !obs.AllowDrafts {
				if !item.includeNonDraftObs {
					continue
				}
				f := item.frame
				f.TextDelta = ""
				h.emit(obs.PluginID, obs.InstGen, f, owner)
				continue
			}
			h.emit(obs.PluginID, obs.InstGen, item.frame, owner)
		}
	}
}

func computeLivePhase(st *liveSessionState) pluginapi.SessionLivePhase {
	switch {
	case st.waitingCount > 0:
		return pluginapi.LivePhaseWaitingApproval
	case st.compacting:
		return pluginapi.LivePhaseCompacting
	case hasActiveLiveTools(st.tools):
		return pluginapi.LivePhaseTools
	case st.streaming:
		return pluginapi.LivePhaseStreaming
	case st.running || st.thinking:
		return pluginapi.LivePhaseThinking
	default:
		return pluginapi.LivePhaseIdle
	}
}

func hasActiveLiveTools(tools []pluginapi.LiveToolSlot) bool {
	for _, t := range tools {
		if t.Status == "pending" || t.Status == "running" {
			return true
		}
	}
	return false
}

func selectActiveToolSlots(tools []pluginapi.LiveToolSlot) []pluginapi.LiveToolSlot {
	if len(tools) == 0 {
		return nil
	}
	if len(tools) <= pluginapi.MaxLiveActiveTools {
		return slices.Clone(tools)
	}
	// 超出 16 项上限时保留最近 16 条工具槽位，ActiveToolsTotal 仍反映完整计数。
	return slices.Clone(tools[len(tools)-pluginapi.MaxLiveActiveTools:])
}

func normalizeLiveToolSlot(in pluginapi.LiveToolSlot) (pluginapi.LiveToolSlot, bool) {
	callID := strings.TrimSpace(in.CallID)
	name := strings.TrimSpace(in.Name)
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if callID == "" || name == "" || !pluginapi.ValidLiveToolStatus(status) {
		return pluginapi.LiveToolSlot{}, false
	}
	summary := clipRunes(redact.Text(strings.TrimSpace(in.Summary)), pluginapi.MaxLiveToolSummaryRunes)
	return pluginapi.LiveToolSlot{
		CallID:  callID,
		Name:    name,
		Status:  status,
		Summary: summary,
	}, true
}

func liveRetryEqual(a, b *pluginapi.LiveRetryState) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func clipRunes(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i]
		}
		n++
	}
	return s
}

func splitLiveUTF8Chunks(text string, maxBytes int) []string {
	if len(text) <= maxBytes {
		return []string{text}
	}
	var out []string
	rem := text
	for len(rem) > maxBytes {
		cut := maxBytes
		for cut > 0 && !utf8.RuneStart(rem[cut]) {
			cut--
		}
		if cut == 0 {
			_, cut = utf8.DecodeRuneInString(rem)
		}
		out = append(out, rem[:cut])
		rem = rem[cut:]
	}
	if rem != "" {
		out = append(out, rem)
	}
	return out
}

// live_bridge.go 将单轮推演回调（切步、重置、思考/正文增量、工具状态与 callId 校正、重试、压缩）
// 统一桥接到 pluginruntime.SessionLiveHub，驱动强类型 session.live 实时状态帧推送。
package turnhost

import (
	"strings"
	"sync/atomic"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattools "plume/internal/app/chat/tools"
	statetranscript "plume/internal/app/state/interaction/transcript"

	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	pluginruntime "plume/internal/plugin/runtime"
)

type liveTurnBridge struct {
	host      *Host
	sessionID string
	turnID    string
	stepIdx   atomic.Int32
}

func (b *liveTurnBridge) hub() *pluginruntime.SessionLiveHub {
	if b == nil || b.sessionID == "" || b.host == nil || b.host.LiveHub == nil {
		return nil
	}
	return b.host.LiveHub()
}

func (b *liveTurnBridge) stepStart(step int) {
	if b == nil {
		return
	}
	idx := max(0, step)
	b.stepIdx.Store(int32(idx))
	if h := b.hub(); h != nil {
		h.RecordStepStart(b.sessionID, b.turnID, idx)
	}
}

func (b *liveTurnBridge) stepReset() {
	if h := b.hub(); h != nil {
		h.RecordStepReset(b.sessionID, b.turnID, int(b.stepIdx.Load()))
	}
}

func (b *liveTurnBridge) appendTextDelta(delta string) {
	if delta == "" {
		return
	}
	if h := b.hub(); h != nil {
		h.AppendTextDelta(b.sessionID, b.turnID, int(b.stepIdx.Load()), delta)
	}
}

func (b *liveTurnBridge) replaceText(text string) {
	b.stepReset()
	if text != "" {
		b.appendTextDelta(text)
	}
}

func (b *liveTurnBridge) recordThinking(delta string) {
	if delta == "" {
		return
	}
	if h := b.hub(); h != nil {
		h.RecordThinking(b.sessionID, b.turnID, int(b.stepIdx.Load()))
	}
}

func (b *liveTurnBridge) syncTools(entries []*statetranscript.ToolCallEntry) {
	h := b.hub()
	if h == nil {
		return
	}
	slots, total := buildLiveToolSlots(entries)
	h.UpdateTools(b.sessionID, slots, total)
}

func (b *liveTurnBridge) reconcileToolID(oldID, newID string) {
	if h := b.hub(); h != nil {
		h.ReconcileToolID(b.sessionID, oldID, newID)
	}
}

func (b *liveTurnBridge) updateRetry(notice *llm.RetryNotice) {
	h := b.hub()
	if h == nil {
		return
	}
	if notice == nil {
		h.UpdateRetry(b.sessionID, nil)
		return
	}
	h.UpdateRetry(b.sessionID, &pluginapi.LiveRetryState{
		Attempt:     max(1, notice.Attempt),
		MaxAttempts: max(0, notice.MaxAttempts),
		DelayMs:     max(int64(0), notice.Delay.Milliseconds()),
		Reason:      sanitizeLiveText(notice.Reason, pluginapi.MaxLiveRetryReasonRunes),
	})
}

func (b *liveTurnBridge) setCompacting(stage compaction.ProgressStage) {
	if h := b.hub(); h != nil {
		active := stage == compaction.ProgressRunning ||
			stage == compaction.ProgressRetrying ||
			stage == compaction.ProgressFallbackLocal
		h.SetCompacting(b.sessionID, active)
	}
}

func buildLiveToolSlots(entries []*statetranscript.ToolCallEntry) ([]pluginapi.LiveToolSlot, int) {
	total := 0
	slots := make([]pluginapi.LiveToolSlot, 0, min(len(entries), pluginapi.MaxLiveActiveTools))
	for _, tc := range entries {
		if tc == nil {
			continue
		}
		callID := strings.TrimSpace(tc.Id)
		name := sanitizeLiveText(tc.Name, 128)
		if callID == "" || name == "" {
			continue
		}
		total++
		if len(slots) >= pluginapi.MaxLiveActiveTools {
			continue
		}
		status := "running"
		switch {
		case tc.Done && tc.IsError:
			status = "error"
		case tc.Done:
			status = "done"
		case tc.Pending:
			status = "pending"
		}
		summary := strings.TrimSpace(tc.Summary)
		if summary == "" && len(tc.Input) > 0 {
			summary = strings.TrimSpace(chattools.SummarizeToolInput(tc.Name, tc.Input))
		}
		slots = append(slots, pluginapi.LiveToolSlot{
			CallID:  callID,
			Name:    name,
			Status:  status,
			Summary: sanitizeLiveText(summary, pluginapi.MaxLiveToolSummaryRunes),
		})
	}
	return slots, total
}

func sanitizeLiveText(s string, maxRunes int) string {
	if s == "" || maxRunes <= 0 {
		return ""
	}
	clean := strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", ""))
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	return string(runes[:maxRunes])
}

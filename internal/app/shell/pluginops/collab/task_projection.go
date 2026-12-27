// task_projection.go 实现面向对话流任务状态胶囊的只读 TaskLedger 投影适配器与各父会话选中任务 ID 跟踪（零锁）。
package collab

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/state"
	"plume/internal/core/agent/delivery"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
)

// IsSubagentCapsuleRecord 判断任务账本记录是否属于应在对话流任务胶囊展示的子智能体任务。
func IsSubagentCapsuleRecord(rec delivery.TaskRecord) bool {
	return rec.Origin == "" || rec.Origin == delivery.TaskOriginLocal || rec.Origin == delivery.TaskOriginProviderNative
}

// TaskProjection 将宿主 TaskLedger 以零写入窄只读契约投影给对话流 120fps 任务状态胶囊，
// 并以纯 string 键 sync.Map 跟踪各父会话当前选中的子智能体任务 ID。
type TaskProjection struct {
	rt            *state.Runtime
	selectedTasks sync.Map // parentSessionID(string) -> taskID(string)
}

var _ chattranscript.TaskProjectionProvider = (*TaskProjection)(nil)

// NewTaskProjection 构造只读任务投影适配器。
func NewTaskProjection(rt *state.Runtime) *TaskProjection {
	return &TaskProjection{rt: rt}
}

func (p *TaskProjection) ledger() *delivery.TaskLedger {
	if p == nil || p.rt == nil || p.rt.Collab == nil {
		return nil
	}
	return p.rt.Collab.Tasks()
}

// Version 返回指定父会话在任务账本中的单调递增版本号。
func (p *TaskProjection) Version(parentID string) uint64 {
	return p.ledger().ParentVersion(parentID)
}

// ListTasks 返回指定父会话应渲染在对话流胶囊中的只读子智能体任务快照列表。
func (p *TaskProjection) ListTasks(parentID string) []chattranscript.TaskCapsuleItem {
	records := p.ledger().ListForParent(parentID)
	if len(records) == 0 {
		return nil
	}
	out := make([]chattranscript.TaskCapsuleItem, 0, len(records))
	for _, rec := range records {
		if !IsSubagentCapsuleRecord(rec) {
			continue
		}
		origin := ""
		if rec.IsProviderNative() {
			origin = chattranscript.TaskCapsuleOriginProviderNative
		}
		agentName := strings.TrimSpace(rec.Agent)
		if strings.HasPrefix(strings.ToLower(agentName), "eng-") {
			prov := strings.TrimSpace(rec.Provider)
			if prov != "" && !strings.HasPrefix(strings.ToLower(prov), "eng-") {
				agentName = prov
			} else if idx := strings.LastIndex(agentName, "-"); idx > 0 && idx+1 < len(agentName) {
				agentName = agentName[idx+1:]
			} else {
				agentName = "subagent"
			}
		}
		out = append(out, chattranscript.TaskCapsuleItem{
			ID:              rec.ID,
			ParentID:        rec.ParentSessionID,
			ChildSessionID:  rec.ChildSessionID,
			ToolCallID:      rec.ToolCallID,
			Origin:          origin,
			Provider:        rec.Provider,
			Agent:           agentName,
			Description:     rec.Description,
			State:           chattranscript.TaskCapsuleState(rec.State),
			Error:           rec.Error,
			CurrentActivity: rec.CurrentActivity,
			ToolCallCount:   rec.ToolCallCount,
			CanStop:         !rec.IsProviderNative() && rec.State.IsActive(),
			CreatedAt:       rec.CreatedAt,
			StartedAt:       rec.StartedAt,
			UpdatedAt:       rec.UpdatedAt,
			FinishedAt:      rec.FinishedAt,
		})
	}
	return out
}

// Subscribe 订阅任务账本变更并返回幂等取消函数。
func (p *TaskProjection) Subscribe(fn func(parentID string)) func() {
	if l := p.ledger(); l != nil {
		return l.Subscribe(fn)
	}
	return func() {}
}

// SelectedTaskID 返回指定父会话当前选中的子智能体任务 ID。
func (p *TaskProjection) SelectedTaskID(parentID string) string {
	if pid := strings.TrimSpace(parentID); p != nil && pid != "" {
		raw, _ := p.selectedTasks.Load(pid)
		tid, _ := raw.(string)
		return tid
	}
	return ""
}

// SetSelectedTaskID 更新指定父会话当前选中的子智能体任务 ID，返回选中值是否发生变化。
func (p *TaskProjection) SetSelectedTaskID(parentID, taskID string) bool {
	if pid := strings.TrimSpace(parentID); p != nil && pid != "" {
		tid := strings.TrimSpace(taskID)
		prev, _ := p.selectedTasks.Swap(pid, tid)
		return prev != tid
	}
	return false
}

// SelectedSubagentTaskID 返回指定父会话当前高亮选中的子智能体任务 ID。
func (h *Host) SelectedSubagentTaskID(parentID string) string {
	if h == nil || h.projection == nil {
		return ""
	}
	return h.projection.SelectedTaskID(parentID)
}

// SetSelectedSubagentTaskID 同步更新子智能体标签绑定器与对话流任务胶囊的选中任务 ID，变化时经 PostUI 通知对话域重绘。
func (h *Host) SetSelectedSubagentTaskID(parentID, taskID string) {
	if h == nil {
		return
	}
	pid, tid := strings.TrimSpace(parentID), strings.TrimSpace(taskID)
	if pid == "" {
		return
	}
	if h.subagentTabs != nil {
		h.subagentTabs.SetSelectedTask(pid, tid)
	}
	if h.projection != nil && h.projection.SetSelectedTaskID(pid, tid) {
		// 因为 OpenSubagentTask 可在非渲染期回调中触发，所以经 RT.PostUI 切回主线程通知，避免裸调 ui.Current() panic。
		bump := func() {
			if h.app != nil {
				if sig := h.app.SessionSignal(pid); sig != nil {
					sig.BumpMeta()
				}
				h.app.PanelSignals().BumpFrame()
			}
		}
		if h.rt != nil {
			h.rt.PostUI(bump)
		} else {
			bump()
		}
	}
}

// attachNativeSubagentRefresh 订阅 TaskLedger，在存在外部引擎原生子任务（provider_native）更新时
// 以无锁合并方式通知运行中的 plume.subagents 刷新已挂载的右侧面板与内联任务卡，避免高频 delta 产生 RPC 风暴。
func (h *Host) attachNativeSubagentRefresh(rt *state.Runtime) func() {
	if h == nil || rt == nil || rt.Collab == nil || rt.Collab.Tasks() == nil {
		return func() {}
	}
	ledger := rt.Collab.Tasks()
	var (
		dirtyParents sync.Map // parentSessionID(string) -> struct{}
		pumping      atomic.Bool
		stopped      atomic.Bool
	)
	var schedulePump func()
	schedulePump = func() {
		if stopped.Load() || !pumping.CompareAndSwap(false, true) {
			return
		}
		h.spawnOp(5*time.Second, func(ctx context.Context, _ *state.Runtime) {
			for !stopped.Load() {
				var batch []string
				dirtyParents.Range(func(k, _ any) bool {
					if pid, ok := k.(string); ok {
						dirtyParents.Delete(k)
						batch = append(batch, pid)
					}
					return true
				})
				for _, pid := range batch {
					if stopped.Load() || ctx.Err() != nil {
						break
					}
					h.InvokeRunningPluginUIRPC(ctx, collabsubagents.PluginID, collabsubagents.PanelSlotID, pid, "slot.invoke", map[string]any{
						"slotId":    collabsubagents.PanelSlotID,
						"slotKind":  string(pluginapi.UISlotPanel),
						"actionId":  "refresh_session",
						"sessionId": pid,
						"payload":   map[string]any{"parentSessionId": pid},
					})
				}
				pumping.Store(false)
				// 释放 pumping 标志后再复核一次脏集，防止写入与退出之间的竞态丢通知。
				hasMore := false
				dirtyParents.Range(func(_, _ any) bool {
					hasMore = true
					return false
				})
				if !hasMore || stopped.Load() || ctx.Err() != nil {
					return
				}
				if !pumping.CompareAndSwap(false, true) {
					return
				}
			}
			pumping.Store(false)
		})
	}
	unsub := ledger.Subscribe(func(parentID string) {
		pid := strings.TrimSpace(parentID)
		if pid == "" || stopped.Load() || !h.isPluginEnabled(collabsubagents.PluginID) {
			return
		}
		hasNative := false
		for _, rec := range ledger.ListForParent(pid) {
			if rec.IsProviderNative() {
				hasNative = true
				break
			}
		}
		if !hasNative {
			return
		}
		dirtyParents.Store(pid, struct{}{})
		schedulePump()
	})
	return func() {
		stopped.Store(true)
		unsub()
	}
}

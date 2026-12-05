// todo_card_extract.go 负责从会话消息流缓存解码 todo_write 清单、计算滚动高度上限与同会话实时弹出动效轨迹。
package cards

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/theme"
)

type todoCardMotionState struct {
	lastSID    string
	hadOpen    bool
	positioned bool
	enterTrack theme.DialogMotionTrack
}

// ExtractSessionTodos 从当前会话消息流逆序提取最新一次成功 todo_write 写入的任务清单。
func ExtractSessionTodos(view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc == nil || tc.Name != "todo_write" || tc.IsError || !tc.Done {
				continue
			}
			if items := decodeTodoToolCall(tc); items != nil {
				return items
			}
		}
	}
	return nil
}

// ExtractSessionTodosCached 带消息签名缓存提取待办清单，避免 60fps 渲染热路径每帧重复 json.Unmarshal。
func ExtractSessionTodosCached(a *state.App, view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	var latest *state.ToolCallEntry
	latestMsgIdx := -1
	latestCallIdx := -1
	for i := len(view.Messages) - 1; i >= 0 && latest == nil; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && tc.Name == "todo_write" && !tc.IsError && tc.Done {
				latest = tc
				latestMsgIdx = i
				latestCallIdx = j
				break
			}
		}
	}
	var sig string
	if latest == nil {
		sig = fmt.Sprintf("n:%d", len(view.Messages))
	} else {
		sig = fmt.Sprintf("m:%d:%d:%d:%s:%d:%d",
			len(view.Messages), latestMsgIdx, latestCallIdx, latest.Id, len(latest.Details), len(latest.Input))
	}
	sid := view.UiKey()
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		if cached, ok := a.AgentRuntime.Workflow.TodoCache[sid]; ok && cached.Signature == sig {
			return cached.Items
		}
	}
	var items []workflow.TodoItem
	if latest != nil {
		items = decodeTodoToolCall(latest)
	}
	if a != nil {
		a.AgentRuntime.Workflow.TodoCache[sid] = statewf.TodoCacheEntry{
			Signature: sig,
			Items:     items,
		}
	}
	return items
}

func decodeTodoToolCall(tc *state.ToolCallEntry) []workflow.TodoItem {
	if len(tc.Details) > 0 {
		var det workflow.TodoDetails
		if json.Unmarshal(tc.Details, &det) == nil && det.Todos != nil {
			return det.Todos
		}
	}
	if len(tc.Input) > 0 {
		var in struct {
			Todos []workflow.TodoItem `json:"todos"`
		}
		if json.Unmarshal(tc.Input, &in) == nil && in.Todos != nil {
			return in.Todos
		}
	}
	return nil
}

// syncTodoEnterEffect 仅在同一会话从无待办变为有待办时播放 150ms 微缩放淡入，
// 切入已有待办的会话或减少动态效果时直接进入稳态零离屏开销。
func syncTodoEnterEffect(c *ui.Context, mst *todoCardMotionState, sid string, reduced bool, originX, originY float32) ui.Effect {
	liveAppear := mst.lastSID == sid && !mst.hadOpen && !reduced
	if liveAppear {
		// 先重置到闭合起点，再启动 150ms 入场轨迹。
		mst.enterTrack.SyncWithDuration(c.Now(), false, true, theme.CardEnterDuration, theme.CardExitDuration)
	}
	instant := reduced || (mst.lastSID != sid && !mst.hadOpen)
	progress, moving, rem := mst.enterTrack.SyncWithDuration(c.Now(), true, instant, theme.CardEnterDuration, theme.CardExitDuration)
	if moving && rem > 0 {
		c.After(rem)
	}
	if !moving && progress >= 0.999 {
		return nil
	}
	return theme.DialogScaleFadeEffectAt(&mst.enterTrack, originX, originY, ui.Point{X: 16, Y: 16})
}

func clampTodoListMaxH(viewportH, availH float32) float32 {
	capH := todoCardListMaxHeight
	if viewportH > 0 {
		capH = min(capH, max(float32(88), viewportH*todoCardListVHFraction))
		if availH > 0 {
			capH = min(capH, max(float32(88), availH))
		}
	}
	return capH
}

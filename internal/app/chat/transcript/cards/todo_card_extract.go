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
	lastSID       string
	hadOpen       bool
	pendingAppear bool
	enterTrack    theme.DialogMotionTrack
}

func (m *todoCardMotionState) recordEmpty(sid string) {
	m.lastSID = sid
	m.hadOpen = false
	m.pendingAppear = false
}

func (m *todoCardMotionState) recordVisible(sid string) {
	if !m.hadOpen {
		m.pendingAppear = m.lastSID == sid
	}
	m.lastSID = sid
	m.hadOpen = true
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

// ExtractSessionTodosCached 带消息签名缓存提取待办清单，避免渲染热路径重复 json.Unmarshal。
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

func todoCacheSignature(a *state.App, sid string) string {
	if a == nil {
		return ""
	}
	if cached, ok := a.AgentRuntime.Workflow.TodoCache[sid]; ok {
		return cached.Signature
	}
	return ""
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

// attachTodoEnterEffect 仅在同一会话从无待办变为有待办时播放 150ms 微缩放淡入，
// 切入已有待办的会话或减少动态效果时直接进入稳态零离屏开销。
func attachTodoEnterEffect(card ui.Element, mst *todoCardMotionState, reduced bool, originX, originY float32) {
	if mst == nil || !mst.pendingAppear || reduced {
		if mst != nil {
			mst.pendingAppear = false
		}
		return
	}
	mst.pendingAppear = false
	c := ui.Current()
	now := c.Now()
	mst.enterTrack.SyncWithDuration(now, false, true, theme.CardEnterDuration, theme.CardExitDuration)
	_, moving, rem := mst.enterTrack.SyncWithDuration(now, true, false, theme.CardEnterDuration, theme.CardExitDuration)
	if !moving || rem <= 0 {
		return
	}
	card.Effect(theme.DialogScaleFadeEffectAt(&mst.enterTrack, originX, originY, ui.Point{X: 16, Y: 16}))
	cancel := c.After(rem, func() {
		if card.Valid() {
			card.Effect(nil)
		}
	})
	ui.OnCleanup(cancel)
}

type todoFloatSnap struct {
	visible  bool
	sid      string
	top      float32
	right    float32
	width    float32
	listMaxH float32
}

type todoContentKey struct {
	sid       string
	todoSig   string
	step      todoStepState
	hasAction bool
	listMaxH  float32
}

// TodoPlacement 枚举待办清单卡的唯一合法落位，架构层保证同屏严格互斥（至多显示 1 张）。
type TodoPlacement uint8

const (
	TodoPlacementNone TodoPlacement = iota
	TodoPlacementTranscript
	TodoPlacementDocked
	TodoPlacementFloating
	TodoPlacementInline
)

// ResolveTodoPlacement 按偏好设置、环境停靠态与实时主列宽唯一判定待办卡归属位。
func ResolveTodoPlacement(a *state.App, envDocked bool, colWidth float32) TodoPlacement {
	if a == nil {
		return TodoPlacementNone
	}
	if a.Prefs.TodoInTranscript() {
		return TodoPlacementTranscript
	}
	if envDocked {
		return TodoPlacementDocked
	}
	if colWidth >= TodoFloatMinColumnWidth {
		return TodoPlacementFloating
	}
	if colWidth > 0 {
		return TodoPlacementInline
	}
	return TodoPlacementNone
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

func computeFloatingTodoGeom(envVisible bool, envH float32, sid string, colHeight float32) todoFloatSnap {
	targetW, targetRight, targetTop := todoCardFloatWidth, todoCardFloatRight, todoCardFloatTop
	listMaxH := clampTodoListMaxH(colHeight, colHeight-targetTop-todoCardHeadHeight-16)
	if envVisible {
		if envH <= 0 {
			envH = 210
		}
		belowTop := todoCardFloatTop + envH + todoCardEnvGap
		availBelow := colHeight - belowTop - todoCardFloatTop
		if colHeight > 0 && availBelow < 136 {
			// 环境卡较高时左移至环境卡左侧并列展示，避免被底边输入框区域裁切。
			targetW, targetRight, targetTop = 260, todoCardFloatTop+todoCardDockWidth+10, todoCardFloatTop
			listMaxH = clampTodoListMaxH(colHeight, colHeight-72)
		} else {
			targetW, targetRight, targetTop = todoCardDockWidth, todoCardFloatTop, belowTop
			if colHeight > 0 {
				listMaxH = clampTodoListMaxH(colHeight, availBelow-todoCardHeadHeight-8)
			}
		}
	}
	return todoFloatSnap{visible: true, sid: sid, top: targetTop, right: targetRight, width: targetW, listMaxH: listMaxH}
}

// todo_timeline_sig.go 定义待办时间线推导的零分配只读消息源接口与抗碰撞 FNV-64a 缓存签名计算，
// 核心入口为 TodoTimelineSource 与 ComputeTodoTimelineSignature。
package workflow

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	todoSafetyMaxSubsteps = 200
	todoMaxGoalRunes      = 64
	todoMaxErrRunes       = 140
	todoMaxSummaryRunes   = 420
)

// TodoMessageSnapshot 描述参与待办时间线签名与推导的单条只读消息快照（按值返回避免切片分配）。
type TodoMessageSnapshot struct {
	Valid       bool
	ID          int
	Mine        bool
	Steered     bool
	HasDelivery bool
	HasPeer     bool
	Done        bool
	Stopped     bool
	Text        string
	ModelID     string
	Failed      string
	CreatedAt   time.Time
	StartedAt   time.Time
	FinishedAt  time.Time
}

// TodoToolCallSnapshot 描述参与待办时间线签名与子活动推导的单次工具调用只读快照。
type TodoToolCallSnapshot struct {
	Valid           bool
	ID              string
	Name            string
	Status          string
	Summary         string
	StreamedPath    string
	DiffPath        string
	PartialInput    string
	Result          string
	Input           json.RawMessage
	Details         json.RawMessage
	Done            bool
	IsError         bool
	Pending         bool
	RealFailure     bool
	DurationMs      int64
	StartedAt       time.Time
	FinishedAt      time.Time
	ParsedPartial   int
	ParsedDesc      string
	ParsedPath      string
	ParsedCommand   string
	ParsedBashSum   string
	ParsedPattern   string
	ParsedQuery     string
	ParsedURL       string
	ParsedEffective json.RawMessage
}

// TodoTimelineSource 为时间线推导引擎提供零堆分配的会话消息流只读视图。
type TodoTimelineSource interface {
	CacheKey() string
	SessionTitle() string
	FallbackModel() (modelID, modelName string)
	ResolveModelName(modelID string) string
	MessageCount() int
	MessageAt(msgIdx int) TodoMessageSnapshot
	MessageSpokenText(msgIdx int) string
	ToolCallCount(msgIdx int) int
	ToolCallAt(msgIdx, callIdx int) TodoToolCallSnapshot
}

type todoSigAcc struct {
	h           *TodoSigHasher
	latestTodo  bool
	latestID    string
	todoMsgIdx  int
	todoCallIdx int
	hasLastAsst bool
	lastAsst    TodoMessageSnapshot
	toolCount   int
	doneCount   int
	errCount    int
	lastModelID string
}

// ComputeTodoTimelineSignature 对会话消息与并发工具调用状态计算抗碰撞 FNV-64a 缓存签名。
func ComputeTodoTimelineSignature(src TodoTimelineSource) string {
	if src == nil {
		return "n:0"
	}
	acc := todoSigAcc{
		h:           NewTodoSigHasher(),
		todoMsgIdx:  -1,
		todoCallIdx: -1,
	}
	msgCount := src.MessageCount()
	for mi := 0; mi < msgCount; mi++ {
		acc.feedMessage(src, mi)
	}
	if !acc.latestTodo {
		return fmt.Sprintf("n:%d", msgCount)
	}
	failSig := ""
	if acc.hasLastAsst {
		failSig = fmt.Sprintf("%d:%t:%d:%t", acc.lastAsst.ID, acc.lastAsst.Done, len(acc.lastAsst.Failed), acc.lastAsst.Stopped)
	}
	lastModelID := acc.lastModelID
	if lastModelID == "" {
		lastModelID, _ = src.FallbackModel()
	}
	return fmt.Sprintf(
		"t:%d:%d:%d:%s:%x:%d:%d:%d|%s|%s",
		msgCount, acc.todoMsgIdx, acc.todoCallIdx, acc.latestID,
		acc.h.Sum64(), acc.toolCount, acc.doneCount, acc.errCount, failSig, lastModelID,
	)
}

func (acc *todoSigAcc) feedMessage(src TodoTimelineSource, mi int) {
	m := src.MessageAt(mi)
	if !m.Valid {
		return
	}
	if m.Mine {
		if !m.Steered && !m.HasDelivery && !m.HasPeer {
			acc.h.WriteInt(4)
			acc.h.WriteInt(int64(mi))
			acc.h.WriteInt(int64(len(m.Text)))
		}
		return
	}
	acc.hasLastAsst = true
	acc.lastAsst = m
	if m.ModelID != "" {
		acc.lastModelID = m.ModelID
	}
	if m.Done {
		if len(m.Text) > 0 {
			acc.h.WriteInt(int64(len(m.Text)))
		}
	} else if len(m.Text) > 0 {
		acc.h.WriteInt(-1)
	}
	callCount := src.ToolCallCount(mi)
	for ci := 0; ci < callCount; ci++ {
		acc.feedToolCall(mi, ci, src.ToolCallAt(mi, ci))
	}
}

func (acc *todoSigAcc) feedToolCall(mi, ci int, tc TodoToolCallSnapshot) {
	if !tc.Valid {
		return
	}
	if tc.Name == "todo_write" && !tc.IsError && tc.Done {
		acc.latestTodo = true
		acc.latestID = tc.ID
		acc.todoMsgIdx = mi
		acc.todoCallIdx = ci
		for _, n := range [5]int64{1, int64(mi), int64(ci), tc.StartedAt.UnixMilli(), tc.FinishedAt.UnixMilli()} {
			acc.h.WriteInt(n)
		}
		acc.h.WriteStr(tc.ID)
		acc.h.WriteBytes(tc.Details)
		acc.h.WriteBytes(tc.Input)
		return
	}
	if tc.Name == "submit_plan" && tc.Done && !tc.IsError {
		acc.h.WriteInt(2)
		acc.h.WriteBytes(tc.Details)
		return
	}
	if tc.Name == "todo_write" {
		// 因为未完成的 todo_write 会作为栅栏阻断其后并发工具归入上一活跃步，所以需写入签名触发刷新。
		if !tc.Done && !tc.IsError {
			acc.h.WriteInt(5)
			acc.h.WriteInt(int64(mi))
			acc.h.WriteInt(int64(ci))
		}
		return
	}
	if tc.Name == "ask_user" {
		return
	}
	acc.toolCount++
	var flags int64
	if tc.Done {
		acc.doneCount++
		flags |= 1
	}
	if tc.IsError {
		acc.errCount++
		flags |= 2
	}
	if tc.Pending {
		flags |= 4
	}
	for _, n := range [9]int64{3, int64(mi), int64(ci), flags, int64(tc.ParsedPartial), int64(len(tc.Result)), tc.DurationMs, tc.StartedAt.Unix(), tc.FinishedAt.Unix()} {
		acc.h.WriteInt(n)
	}
	for _, str := range [7]string{tc.ID, tc.Name, tc.Status, tc.Summary, tc.StreamedPath, tc.ParsedDesc, tc.PartialInput} {
		acc.h.WriteStr(str)
	}
	acc.h.WriteBytes(tc.Input)
	if tc.IsError && len(tc.Result) > 0 {
		acc.h.WriteStr(TrimTodoLine(TodoFirstNonEmptyLine(tc.Result), todoMaxErrRunes))
	}
}

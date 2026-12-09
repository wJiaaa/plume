// todo_timeline.go 提供待办时间线纯 Go 原语：FNV-64a 并发工具状态签名哈希器、多步工具区间追踪器、
// todo_write / submit_plan JSON 解码与子活动动词前缀去重判断。
package workflow

import (
	"encoding/binary"
	"encoding/json"
	"hash"
	"hash/fnv"
	"strings"

	"plume/internal/core/agent/workflow"
)

// TodoToolPos 表示某次工具调用在消息流中的位置索引。
type TodoToolPos struct {
	Msg  int
	Call int
}

// TodoToolSpan 表示某个步骤从进入 in_progress 到切出/完结之间涵盖的工具调用区间。
type TodoToolSpan struct {
	Start TodoToolPos // 不含 Start 本身（从触发该步的 todo_write 之后开始）
	End   TodoToolPos // 不含 End 本身（到切出该步的 todo_write 之前结束；Msg < 0 表示延续至末尾）
}

// StepSpanTracker 追踪每个步骤 ID 历次进入 in_progress 的全部工具区间，支持历史轨迹完整留存。
type StepSpanTracker struct {
	ActiveID string
	Spans    map[string][]TodoToolSpan
}

// NewStepSpanTracker 初始化步骤区间追踪器。
func NewStepSpanTracker() *StepSpanTracker {
	return &StepSpanTracker{Spans: map[string][]TodoToolSpan{}}
}

// Advance 根据本轮 todo_write 的唯一活跃步骤 ID 更新区间开闭状态。
func (t *StepSpanTracker) Advance(roundActive string, pos TodoToolPos) {
	if roundActive == t.ActiveID {
		return
	}
	if t.ActiveID != "" {
		spans := t.Spans[t.ActiveID]
		if n := len(spans); n > 0 && spans[n-1].End.Msg < 0 {
			spans[n-1].End = pos
			t.Spans[t.ActiveID] = spans
		}
	}
	if roundActive != "" {
		t.Spans[roundActive] = append(t.Spans[roundActive], TodoToolSpan{
			Start: pos,
			End:   TodoToolPos{Msg: -1, Call: -1},
		})
	}
	t.ActiveID = roundActive
}

// TodoSigHasher 封装零额外分配的 FNV-64a 哈希写入，用于对并发工具状态变动生成抗碰撞签名。
type TodoSigHasher struct {
	h   hash.Hash64
	buf [8]byte
}

// NewTodoSigHasher 创建时间线签名哈希器。
func NewTodoSigHasher() *TodoSigHasher {
	return &TodoSigHasher{h: fnv.New64a()}
}

// WriteInt 写入 64 位小端整数。
func (w *TodoSigHasher) WriteInt(v int64) {
	binary.LittleEndian.PutUint64(w.buf[:], uint64(v))
	_, _ = w.h.Write(w.buf[:])
}

// WriteStr 写入带长度前缀的字符串，避免字段边界粘连冲突。
func (w *TodoSigHasher) WriteStr(v string) {
	w.WriteInt(int64(len(v)))
	if len(v) > 0 {
		_, _ = w.h.Write([]byte(v))
	}
}

// WriteBytes 写入带长度前缀的原始字节切片。
func (w *TodoSigHasher) WriteBytes(b []byte) {
	w.WriteInt(int64(len(b)))
	if len(b) > 0 {
		_, _ = w.h.Write(b)
	}
}

// Sum64 返回当前 64 位 FNV-1a 摘要值。
func (w *TodoSigHasher) Sum64() uint64 {
	return w.h.Sum64()
}

// DecodeTodoItems 优先从 tool_result.details 解码待办清单，缺失时回退解码 tool_use.input。
func DecodeTodoItems(details, input json.RawMessage) []workflow.TodoItem {
	if len(details) > 0 {
		var det workflow.TodoDetails
		if json.Unmarshal(details, &det) == nil && det.Todos != nil {
			return det.Todos
		}
	}
	if len(input) > 0 {
		var in struct {
			Todos []workflow.TodoItem `json:"todos"`
		}
		if json.Unmarshal(input, &in) == nil && in.Todos != nil {
			return in.Todos
		}
	}
	return nil
}

// DecodeApprovedPlanTitle 从已批准的 submit_plan 详情中提取计划标题（优先 Title，其次首级 Markdown 标题）。
func DecodeApprovedPlanTitle(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var det workflow.PlanDetails
	if json.Unmarshal(raw, &det) != nil || det.Status != "approved" {
		return ""
	}
	if t := strings.TrimSpace(det.Title); t != "" {
		return t
	}
	for _, line := range strings.Split(det.Plan, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			if heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); heading != "" {
				return heading
			}
		}
	}
	return ""
}

// HasSubstepVerbPrefix 判断目标短语是否已带该门类的语义动词前缀，避免本地化拼接成「运行 运行单测」等重复句式。
func HasSubstepVerbPrefix(kind, target string) bool {
	var prefixes []string
	switch kind {
	case "agent":
		prefixes = []string{"派发", "Delegated ", "Delegate "}
	case "test":
		prefixes = []string{"运行", "测试", "执行", "Ran ", "Run ", "Tested ", "Test "}
	case "web":
		prefixes = []string{"浏览", "打开", "抓取", "Browsed ", "Fetched "}
	case "run":
		prefixes = []string{"运行", "执行", "Ran ", "Run "}
	default:
		return false
	}
	for _, p := range prefixes {
		if strings.HasPrefix(target, p) {
			return true
		}
	}
	return false
}

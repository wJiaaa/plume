// todo_timeline_extract_test.go 验证共享待办时间线推导引擎的签名缓存命中、消息变动失效重算、
// 未完成 todo_write 栅栏隔离、步骤耗时推导与交付摘要/产出文件汇总。
package workflow

import (
	"encoding/json"
	"testing"
	"time"

	corewf "plume/internal/core/agent/workflow"
)

type stubTimelineMsg struct {
	snap   TodoMessageSnapshot
	spoken string
	calls  []TodoToolCallSnapshot
}

type stubTimelineSource struct {
	key          string
	sessionTitle string
	fallbackID   string
	fallbackName string
	modelNames   map[string]string
	msgs         []stubTimelineMsg
	spokenReads  int
}

func (s *stubTimelineSource) CacheKey() string     { return s.key }
func (s *stubTimelineSource) SessionTitle() string { return s.sessionTitle }
func (s *stubTimelineSource) FallbackModel() (string, string) {
	return s.fallbackID, s.fallbackName
}
func (s *stubTimelineSource) ResolveModelName(id string) string { return s.modelNames[id] }
func (s *stubTimelineSource) MessageCount() int                 { return len(s.msgs) }
func (s *stubTimelineSource) MessageAt(i int) TodoMessageSnapshot {
	return s.msgs[i].snap
}
func (s *stubTimelineSource) MessageSpokenText(i int) string {
	s.spokenReads++
	return s.msgs[i].spoken
}
func (s *stubTimelineSource) ToolCallCount(i int) int { return len(s.msgs[i].calls) }
func (s *stubTimelineSource) ToolCallAt(i, j int) TodoToolCallSnapshot {
	return s.msgs[i].calls[j]
}

func TestExtractTodoTimelineCachedHitsCacheAndInvalidatesOnChange(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	d1, _ := json.Marshal(corewf.TodoDetails{
		Goal: "完成共享时间线下沉",
		Todos: []corewf.TodoItem{
			{ID: "s1", Content: "提取引擎", Status: corewf.TodoInProgress},
			{ID: "s2", Content: "验证缓存", Status: corewf.TodoPending},
		},
	})
	d2, _ := json.Marshal(corewf.TodoDetails{
		Goal: "完成共享时间线下沉",
		Todos: []corewf.TodoItem{
			{ID: "s1", Content: "提取引擎", Status: corewf.TodoCompleted},
			{ID: "s2", Content: "验证缓存", Status: corewf.TodoCompleted},
		},
	})
	src := &stubTimelineSource{
		key:          "sess-tl",
		sessionTitle: "默认标题",
		modelNames:   map[string]string{"gpt-5": "GPT-5"},
		msgs: []stubTimelineMsg{
			{
				snap:   TodoMessageSnapshot{Valid: true, ID: 1, ModelID: "gpt-5", Done: true, Text: "已完成引擎提取"},
				spoken: "已完成共享时间线引擎提取并生成产出文件。",
				calls: []TodoToolCallSnapshot{
					{Valid: true, ID: "tw1", Name: "todo_write", Done: true, Details: d1, FinishedAt: t0},
					{Valid: true, ID: "e1", Name: "edit", Done: true, DurationMs: 1400, ParsedPath: "todo_timeline_extract.go", Input: json.RawMessage(`{"path":"todo_timeline_extract.go"}`)},
					{Valid: true, ID: "tw2", Name: "todo_write", Done: false, Details: d2},
					{Valid: true, ID: "e2", Name: "edit", Done: true, ParsedPath: "after_fence.go", Input: json.RawMessage(`{"path":"after_fence.go"}`)},
				},
			},
		},
	}

	cache := map[string]TodoCacheEntry{}
	snap1 := ExtractTodoTimelineCached(cache, src)
	if len(snap1.Items) != 2 || snap1.FullGoal != "完成共享时间线下沉" || snap1.ModelName != "GPT-5" {
		t.Fatalf("首次推导基础字段异常: %+v", snap1)
	}
	// 未完成 todo_write 后的 after_fence.go 不得归入 s1。
	if got := snap1.StepMeta["s1"].Files; len(got) != 1 || got[0] != "todo_timeline_extract.go" {
		t.Fatalf("未完成 todo_write 栅栏后工具不应归入 s1，got=%v", got)
	}
	readsAfterFirst := src.spokenReads

	// 再次读取同一消息流必须命中缓存，零重复正文扫描。
	snap2 := ExtractTodoTimelineCached(cache, src)
	if snap2.Signature != snap1.Signature || src.spokenReads != readsAfterFirst {
		t.Fatalf("同签名热路径应直接命中缓存：reads %d->%d", readsAfterFirst, src.spokenReads)
	}

	// 完成 tw2 后签名变化，自动失效并重算最后一步耗时与摘要。
	src.msgs[0].calls[2].Done = true
	src.msgs[0].calls[2].FinishedAt = t0.Add(2600 * time.Millisecond)
	snap3 := ExtractTodoTimelineCached(cache, src)
	if snap3.Signature == snap1.Signature {
		t.Fatal("消息流状态变化后缓存签名必须更新")
	}
	if snap3.StepMeta["s1"].DurationSec != 3 || snap3.StepMeta["s2"].DurationSec != 3 {
		t.Fatalf("完成态应准确推导各步耗时 3s，got s1=%d s2=%d", snap3.StepMeta["s1"].DurationSec, snap3.StepMeta["s2"].DurationSec)
	}
	if snap3.StepMeta["s1"].Summary != "已完成共享时间线引擎提取并生成产出文件。" {
		t.Fatalf("应保留该步骤交付摘要，got=%q", snap3.StepMeta["s1"].Summary)
	}
}

// chat_message_footer_locale_test.go 验证消息底部未完成待办续跑提示在中文与英文语言下正确切换且英文态零中文残留。
package transcript

import (
	"encoding/json"
	"testing"
	"unicode"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestResumeIncompleteTodosLocaleRoundTrip(t *testing.T) {
	det, err := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "1", Content: "Done step", Status: workflow.TodoCompleted},
			{ID: "2", Content: "Pending step A", Status: workflow.TodoPending},
			{ID: "3", Content: "Pending step B", Status: workflow.TodoInProgress},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sv := &state.SessionView{
		Id: "sess-footer-locale",
		Messages: []*statetranscript.ChatMessage{
			{
				Id:   1,
				Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "tc-1", Name: "todo_write", Done: true, Details: det},
				},
			},
		},
	}
	last := sv.Messages[0]

	zh := locales.In("zh-Hans")
	en := locales.In("en")
	gotZh := resumeNoteForStoppedTurn(zh, sv, last, false, false)
	if gotZh != zh.ResumeIncompleteTodos(2) {
		t.Fatalf("中文态未完成待办提示不符：got=%q want=%q", gotZh, zh.ResumeIncompleteTodos(2))
	}
	gotEn := resumeNoteForStoppedTurn(en, sv, last, false, false)
	if gotEn != en.ResumeIncompleteTodos(2) {
		t.Fatalf("英文态未完成待办提示不符：got=%q want=%q", gotEn, en.ResumeIncompleteTodos(2))
	}
	for _, r := range gotEn {
		if unicode.Is(unicode.Han, r) {
			t.Fatalf("英文态未完成待办提示残留中文字符: %q", gotEn)
		}
	}
	if gotBack := resumeNoteForStoppedTurn(zh, sv, last, false, false); gotBack != zh.ResumeIncompleteTodos(2) {
		t.Fatalf("切回中文后未完成待办提示未恢复：got=%q", gotBack)
	}
}

func TestReopenedLegacyTodoHidesDuplicateNoticeAndKeepsRealStopReason(t *testing.T) {
	det, err := json.Marshal(workflow.TodoDetails{
		Todos: []workflow.TodoItem{
			{ID: "p1", Content: "步骤一", Status: workflow.TodoCompleted},
			{ID: "p2", Content: "步骤二", Status: workflow.TodoInProgress},
			{ID: "p3", Content: "步骤三", Status: workflow.TodoPending},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sv := &state.SessionView{
		Id: "sess-reopened-todo",
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "继续", Done: true},
			{
				Id: 2, Seq: 1, Mine: false, Text: "等待确认", Done: true,
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Id: "tc-todo-reopen", Name: "todo_write", Done: true, Details: det},
				},
			},
		},
	}
	a := &state.App{CurrentID: sv.Id, Views: map[string]*state.SessionView{sv.Id: sv}}
	a.AgentRuntime.Workflow.EnsureInit()

	hasTail := func(list []statetranscript.TranscriptItem) bool {
		for _, it := range list {
			if it.Kind == statetranscript.ItemTail || it.HasTail {
				return true
			}
		}
		return false
	}

	items := SessionTranscriptItemsCachedForApp(a, sv, false, false, false)
	if hasTail(items) {
		t.Fatalf("重开纯 todo_write 会话在主窗格正常收尾时不应为重复提示行挂载尾槽：items=%+v", items)
	}

	childItems := SessionTranscriptItemsCachedForApp(a, sv, false, false, true)
	if !hasTail(childItems) {
		t.Fatalf("子窗格无主计划卡时应保留未完成待办尾槽：items=%+v", childItems)
	}

	sv.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	stoppedItems := SessionTranscriptItemsCachedForApp(a, sv, false, false, false)
	if !hasTail(stoppedItems) {
		t.Fatalf("存在真实停机原因（StopReasonAborted）时主窗格仍应保留尾槽：items=%+v", stoppedItems)
	}
}

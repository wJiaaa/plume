// callbacks_test.go 验证外部引擎工具完成携带 DiffPath 或 Changes 时自动触发工作区刷新。
package turnhost

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestApplyToolDoneRefreshesWorkspaceForExternalDiffAndChanges(t *testing.T) {
	cwd := t.TempDir()

	newDeps := func(onSync func(force bool)) (CallbackDeps, *state.App, *state.ChatMessage) {
		view := &state.SessionView{Id: "s-1"}
		reply := &state.ChatMessage{Id: 1}
		curReply := reply
		app := &state.App{
			CurrentID: "s-1",
			Sessions:  []session.Summary{{ID: "s-1", CWD: cwd}},
			Views:     map[string]*state.SessionView{"s-1": view},
			Composer: state.ComposerUIState{
				FileExistCWD: cwd,
			},
		}
		deps := CallbackDeps{
			App:             app,
			Host:            &Host{SyncOpenPanelsWorkspace: onSync},
			View:            view,
			CurReply:        &curReply,
			ScopeCWD:        cwd,
			SessionID:       "s-1",
			Update:          func(fn func()) { fn() },
			UpdateAndNotify: func(fn func()) { fn() },
			NewMessage: func(mine bool, text string, at time.Time) *state.ChatMessage {
				return &state.ChatMessage{Mine: mine, Text: text}
			},
			MarkWaitingRetries: func(*state.ChatMessage, string) {},
			RecordRetryWaiting: func(*state.ChatMessage, llm.RetryNotice, time.Time) {},
			RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
		}
		return deps, app, reply
	}

	t.Run("external tool with DiffPath triggers workspace refresh", func(t *testing.T) {
		syncCount := 0
		gotForce := false
		deps, _, reply := newDeps(func(force bool) {
			syncCount++
			gotForce = force
		})
		cb := BuildTurnCallbacks(deps)
		cb.OnToolDone(
			llm.Content{ID: "tc-1", Name: "edit_file", Input: json.RawMessage(`{"path":"src/main.go"}`)},
			llm.Content{
				ToolUseID: "tc-1",
				Name:      "edit_file",
				DiffPath:  "src/main.go",
				DiffOld:   "old\n",
				DiffNew:   "new\nline2\n",
			},
		)
		if syncCount != 1 || !gotForce {
			t.Fatalf("携带 DiffPath 的外部工具完成应强制刷新工作区面板: syncCount=%d force=%v", syncCount, gotForce)
		}
		if len(reply.ToolCalls) != 1 || reply.ToolCalls[0].DiffAdded != 2 || reply.ToolCalls[0].DiffRemoved != 1 {
			t.Fatalf("应记录 Diff 增删统计: got=%+v", reply.ToolCalls)
		}
	})

	t.Run("external tool with Changes triggers workspace refresh", func(t *testing.T) {
		syncCount := 0
		deps, app, _ := newDeps(func(force bool) {
			if force {
				syncCount++
			}
		})
		cb := BuildTurnCallbacks(deps)
		cb.OnToolDone(
			llm.Content{ID: "tc-2", Name: "apply_patch", Input: json.RawMessage(`{"path":"README.md"}`)},
			llm.Content{
				ToolUseID: "tc-2",
				Name:      "apply_patch",
				Changes:   &llm.FileChangeRef{IDs: []string{"chg-1"}},
			},
		)
		if syncCount != 1 {
			t.Fatalf("携带非空 Changes 的外部工具完成应刷新工作区面板: syncCount=%d", syncCount)
		}
		if app.AgentRuntime.Workflow.Delivery == nil {
			t.Fatal("携带 Changes 时应初始化并推进交付版本")
		}
	})

	t.Run("errored or readonly external tools do not refresh workspace", func(t *testing.T) {
		syncCount := 0
		deps, _, _ := newDeps(func(bool) { syncCount++ })
		cb := BuildTurnCallbacks(deps)

		// 失败工具不刷新。
		cb.OnToolDone(
			llm.Content{ID: "tc-err", Name: "edit_file"},
			llm.Content{ToolUseID: "tc-err", Name: "edit_file", DiffPath: "src/main.go", IsError: true},
		)
		// 只读工具且无 DiffPath/Changes 不刷新。
		cb.OnToolDone(
			llm.Content{ID: "tc-ro", Name: "read_file", Input: json.RawMessage(`{"path":"src/main.go"}`)},
			llm.Content{ToolUseID: "tc-ro", Name: "read_file", Result: "ok"},
		)
		// 空 Changes 切片不刷新。
		cb.OnToolDone(
			llm.Content{ID: "tc-empty-chg", Name: "apply_patch"},
			llm.Content{ToolUseID: "tc-empty-chg", Name: "apply_patch", Changes: &llm.FileChangeRef{}},
		)
		if syncCount != 0 {
			t.Fatalf("失败/只读/空 Changes 的外部工具不应触发工作区刷新: syncCount=%d", syncCount)
		}
	})

	t.Run("tool_done updates delayed input and name on existing tool entry", func(t *testing.T) {
		deps, _, reply := newDeps(func(bool) {})
		cb := BuildTurnCallbacks(deps)
		cb.OnToolStart(llm.Content{ID: "tc-delay", Name: "", Input: json.RawMessage(`{}`)})
		if len(reply.ToolCalls) != 1 || string(reply.ToolCalls[0].Input) != `{}` {
			t.Fatalf("OnToolStart 初始状态不符: %+v", reply.ToolCalls)
		}
		cb.OnToolDone(
			llm.Content{ID: "tc-delay", Name: "edit_file", Input: json.RawMessage(`{"path":"foo.go"}`)},
			llm.Content{ToolUseID: "tc-delay", Name: "edit_file", Result: "ok"},
		)
		if string(reply.ToolCalls[0].Input) != `{"path":"foo.go"}` {
			t.Fatalf("OnToolDone 必须实时回填延迟到达的 Input，got=%s", string(reply.ToolCalls[0].Input))
		}
		if reply.ToolCalls[0].Name != "edit_file" {
			t.Fatalf("OnToolDone 必须实时更新延迟到达的 Name，got=%q", reply.ToolCalls[0].Name)
		}
	})

	t.Run("cross_step_tool_output_and_done_update_original_step_in_place", func(t *testing.T) {
		deps, _, step1 := newDeps(func(bool) {})
		step1.Seq = 1
		step2 := &state.ChatMessage{Id: 2, Text: "后续正文"}
		deps.View.Messages = []*state.ChatMessage{
			{Id: 0, Seq: 0, Mine: true, Text: "提问", Done: true},
			step1,
			step2,
		}
		cb := BuildTurnCallbacks(deps)
		cb.OnToolStart(llm.Content{ID: "tc-bg", Name: "bash", Input: json.RawMessage(`{"command":"sleep 1"}`)})
		// 切到第 2 步正文消息后，再收到原第 1 步工具的输出与完成事件。
		*deps.CurReply = step2
		cb.OnToolOutputDelta("tc-bg", "running...\n")
		cb.OnToolDone(
			llm.Content{ID: "tc-bg", Name: "bash", Input: json.RawMessage(`{"command":"sleep 1"}`)},
			llm.Content{ToolUseID: "tc-bg", Name: "bash", Result: "all done"},
		)
		if len(step1.ToolCalls) != 1 || !step1.ToolCalls[0].Done || step1.ToolCalls[0].LiveOutput != "running...\n" || step1.ToolCalls[0].Result != "all done" {
			t.Fatalf("跨步事件应回填到原工具步: got=%+v", step1.ToolCalls)
		}
		if len(step2.ToolCalls) != 0 {
			t.Fatalf("跨步事件不得污染当前正文步: got=%+v", step2.ToolCalls)
		}
	})

	t.Run("on_warning_dedups_truncates_and_suppresses_subsession", func(t *testing.T) {
		deps, app, _ := newDeps(func(bool) {})
		cb := BuildTurnCallbacks(deps)
		longMsg := "line1\n" + strings.Repeat("警", 220)
		cb.OnWarning(longMsg)
		cb.OnWarning(longMsg)
		if len(app.PendingToasts) != 1 {
			t.Fatalf("重复告警应按去重 ID 合并，got=%d toasts", len(app.PendingToasts))
		}
		if gotRunes := len([]rune(app.PendingToasts[0].Title)); gotRunes > 180 || strings.Contains(app.PendingToasts[0].Title, "\n") {
			t.Fatalf("告警 Toast 应压单行且截断至 180 字符内，got len=%d title=%q", gotRunes, app.PendingToasts[0].Title)
		}
		// 后台子会话不得弹全局 Toast。
		subDeps, subApp, _ := newDeps(func(bool) {})
		subDeps.SessionID = "sub-1"
		subApp.Sessions = append(subApp.Sessions, session.Summary{ID: "sub-1", ParentSessionID: "s-1", Owner: "subagents"})
		BuildTurnCallbacks(subDeps).OnWarning("background warning")
		if len(subApp.PendingToasts) != 0 {
			t.Fatalf("后台子会话告警不应弹出全局 Toast，got=%+v", subApp.PendingToasts)
		}
	})
}

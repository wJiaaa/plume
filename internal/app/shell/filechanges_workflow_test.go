// filechanges_workflow_test.go 端到端验证 P4-05 文件交付卡渲染、右侧审核面板、交付卡单文件撤销与连文件撤回全有或全无语义。
package shell

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func seedSessionWithFileChange(t *testing.T, h *harness, cwd, relPath, beforeContent, afterContent string) (string, *state.SessionView, string, int) {
	t.Helper()
	absPath := filepath.Join(cwd, relPath)
	if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(absPath, []byte(beforeContent), 0o644); err != nil {
		t.Fatalf("write before: %v", err)
	}
	sess, err := h.app.RT.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	sess.CWD = cwd
	sess.Title = "交付测试"
	h.app.Sessions = []session.Summary{sess}

	mgr := h.app.AgentRuntime.Workflow.FileChanges
	rel, beforePtr, beforeStat, warn, err := mgr.CaptureBeforeToolWrite(absPath, "")
	if err != nil {
		t.Fatalf("capture before: %v", err)
	}
	if err := os.WriteFile(absPath, []byte(afterContent), 0o644); err != nil {
		rel()
		t.Fatalf("write after: %v", err)
	}
	ref := mgr.RecordAfterToolWrite(sess.ID, cwd, absPath, beforePtr, beforeStat, afterContent, warn)
	rel()
	if ref == nil || len(ref.IDs) == 0 {
		t.Fatalf("expected recorded FileChangeRef, got %+v", ref)
	}

	if err := h.app.RT.Store.Append(context.Background(), sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "请修改配置文件"}},
	}); err != nil {
		t.Fatalf("append user: %v", err)
	}
	if err := h.app.RT.Store.Append(context.Background(), sess.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_use", ID: "call-1", Name: "write", Input: []byte(`{"path":"` + relPath + `"}`)},
		},
	}); err != nil {
		t.Fatalf("append asst: %v", err)
	}
	if err := h.app.RT.Store.Append(context.Background(), sess.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call-1", Text: "ok", Changes: ref},
		},
	}); err != nil {
		t.Fatalf("append tool_result: %v", err)
	}
	if err := h.app.RT.Store.Append(context.Background(), sess.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "已经修改完成。"}},
	}); err != nil {
		t.Fatalf("append final: %v", err)
	}

	view := &state.SessionView{
		Id: sess.ID,
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请修改配置文件", Done: true},
			{
				Id:   2,
				Seq:  1,
				Text: "已经修改完成。",
				Done: true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "call-1", Name: "write", Done: true, Changes: ref},
				},
			},
			{Id: 3, Seq: 3, Text: "全部就绪。", Done: true},
		},
	}
	h.app.Views[sess.ID] = view
	h.app.CurrentID = sess.ID
	return sess.ID, view, absPath, 0
}

func TestDeliveryCardRenderAndReviewPanelOpen(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	cwd := t.TempDir()

	_, view, absPath, _ := seedSessionWithFileChange(t, h, cwd, "cfg/app.toml", "mode = 'dev'\n", "mode = 'prod'\n")
	h.settle()
	h.applyUntil("等待异步交付卡摘要加载", func() bool {
		if h.app.AgentRuntime.Workflow.Delivery == nil {
			return false
		}
		for _, e := range h.app.AgentRuntime.Workflow.Delivery.Entries {
			if e != nil && len(e.Summary.Files) > 0 && e.PendingSig == "" {
				return true
			}
		}
		return false
	})
	h.settle()

	if !h.tester.HasText("已修改 1 个文件") {
		t.Fatalf("轮末应渲染文件交付卡标题，当前画面文本：%q", h.tester.Texts())
	}
	if !h.tester.HasText("app.toml") {
		t.Fatalf("文件交付卡应展示修改后的文件名 app.toml，当前画面文本：%q", h.tester.Texts())
	}

	// 点击交付卡「审核」打开隐藏的 PanelReview 面板。
	if err := h.tester.Click("审核"); err != nil {
		t.Fatalf("应能点击交付卡「审核」按钮: %v，当前画面文本：%q", err, h.tester.Texts())
	}
	h.settle()

	if !h.app.Panels.PanelOpen {
		t.Fatalf("点击审核后应展开右侧面板")
	}
	revTab := h.app.FindPanelTabByKind(state.PanelReview)
	if revTab == nil || revTab.Review == nil || len(revTab.Review.Summary.Files) != 1 {
		t.Fatalf("应打开隐藏 PanelReview 审核标签并含 1 个变更文件，实际=%+v", revTab)
	}

	// 验证单文件撤销流程：请求确认 -> 确认执行 -> 磁盘回滚。
	f := revTab.Review.Summary.Files[0]
	turnhost.RequestDeliveryUndo(&h.app.App, view.Id, cwd, revTab.Review.TurnKey, f.DisplayPath, f.ChangeIDs)
	h.settle()
	if h.app.AgentRuntime.Workflow.UndoConfirm == nil {
		t.Fatalf("应弹出交付卡撤销确认框")
	}
	turnhost.ExecuteDeliveryUndo(&h.app.App, &h.app.turnHost, nil)
	h.applyUntil("交付卡单文件撤销完成", func() bool {
		got, err := os.ReadFile(absPath)
		return err == nil && string(got) == "mode = 'dev'\n"
	})
}

func TestRevertWithFilesAllOrNothingAndRestore(t *testing.T) {
	t.Run("blocked_external_edit_keeps_messages", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		cwd := t.TempDir()

		_, view, absPath, _ := seedSessionWithFileChange(t, h, cwd, "main.go", "package main\n// v1\n", "package main\n// v2\n")
		if err := os.WriteFile(absPath, []byte("package main\n// edited externally\n"), 0o644); err != nil {
			t.Fatalf("external edit: %v", err)
		}
		turnhost.RequestRevertWithFiles(&h.app.App, nil, view.Messages[0], true, nil)
		h.applyUntil("外部修改预演完成", func() bool {
			return h.app.AgentRuntime.Workflow.RevertModal != nil && !h.app.AgentRuntime.Workflow.RevertModal.Checking
		})
		st := h.app.AgentRuntime.Workflow.RevertModal
		if st == nil || st.Plan.AllSafe() {
			t.Fatalf("外部修改后预演不应判定为 AllSafe，实际=%+v", st)
		}
		turnhost.ExecuteRevertWithFiles(&h.app.App, &h.app.turnHost, nil, true, nil)
		h.applyUntil("拒绝连文件撤回回写完成", func() bool {
			return !view.Truncating && h.app.AgentRuntime.Workflow.RevertModal != nil && !h.app.AgentRuntime.Workflow.RevertModal.Submitting
		})
		if len(view.Messages) != 3 {
			t.Fatalf("连文件撤回失败时严禁截断对话消息，剩余=%d", len(view.Messages))
		}
		if h.app.AgentRuntime.Workflow.RevertModal == nil {
			t.Fatalf("连文件撤回失败时应保留弹窗以便用户改选「仅撤回消息」")
		}
	})

	t.Run("safe_revert_restores_disk_and_draft", func(t *testing.T) {
		h := newHarness(t)
		h.app.setGateway(testGateway)
		cwd := t.TempDir()

		sid, view, absPath, userSeq := seedSessionWithFileChange(t, h, cwd, "main.go", "package main\n// v1\n", "package main\n// v2\n")
		turnhost.RequestRevertWithFiles(&h.app.App, nil, view.Messages[0], true, nil)
		h.applyUntil("全安全预演完成", func() bool {
			return h.app.AgentRuntime.Workflow.RevertModal != nil && !h.app.AgentRuntime.Workflow.RevertModal.Checking
		})
		st := h.app.AgentRuntime.Workflow.RevertModal
		if st == nil || !st.Plan.AllSafe() {
			t.Fatalf("干净文件预演应判定 AllSafe=true，实际=%+v", st)
		}
		h.settle()
		if !h.tester.HasText("连文件一起撤回") || !h.tester.HasText("仅撤回消息") {
			t.Fatalf("双按钮确认框应同时渲染「连文件一起撤回」与「仅撤回消息」，当前画面=%q", h.tester.Texts())
		}

		turnhost.ExecuteRevertWithFiles(&h.app.App, &h.app.turnHost, nil, true, nil)
		h.applyUntil("连文件撤回执行完成", func() bool {
			return h.app.AgentRuntime.Workflow.RevertModal == nil && len(view.Messages) == 0
		})
		got, err := os.ReadFile(absPath)
		if err != nil {
			t.Fatalf("read reverted file: %v", err)
		}
		if string(got) != "package main\n// v1\n" {
			t.Fatalf("连文件撤回后磁盘应回到 v1，实际=%q", string(got))
		}
		if len(view.Messages) != 0 {
			t.Fatalf("截断 userSeq=%d 后应移除该消息及后续回复，实际剩余=%d", userSeq, len(view.Messages))
		}
		if !strings.Contains(h.app.Composer.Input, "请修改配置文件") && !strings.Contains(h.app.Composer.PendingDraft, "请修改配置文件") {
			t.Fatalf("撤回后应恢复原用户草稿，input=%q pending=%q", h.app.Composer.Input, h.app.Composer.PendingDraft)
		}
		msgs, err := h.app.RT.Store.Messages(context.Background(), sid)
		if err != nil || len(msgs) != 0 {
			t.Fatalf("数据库记录应同步截断，err=%v len=%d", err, len(msgs))
		}
	})
}

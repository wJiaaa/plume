// inline_edit_test.go 验证原地编辑提交的窗格会话锁定、同步/异步展开退编辑态、@session 授权、空草稿附件重发与文件变更确认。
package turnctl

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestSubmitInlineEditLocksPaneSessionAndResendsSync(t *testing.T) {
	ctx := context.Background()
	runner := newMockActionResetEngineRunner()
	reqCh := make(chan pluginapi.EngineTurnRequest, 4)
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		reqCh <- req
		return pluginapi.EngineTurnResult{StopReason: "done", Text: "已按 B 会话重发"}, nil
	}
	tc, _, a, store, updates, modelA := newEngineTestHarness(t, runner)
	modelB := modelA
	modelB.Id = "eng-prov/model-b"
	modelB.ModelID = "model-b"
	a.ReplaceModels([]pane.ComposerModel{modelA, modelB})

	sA, err := store.CreateWithOptions(ctx, session.CreateOptions{Model: modelA.Id, HarnessID: modelA.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	sB, err := store.CreateWithOptions(ctx, session.CreateOptions{Model: modelB.Id, HarnessID: modelB.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	seqA, err := store.AppendReturningSeq(ctx, sA.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "原始 A"}}})
	if err != nil {
		t.Fatal(err)
	}
	seqB, err := store.AppendReturningSeq(ctx, sB.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "原始 B"}}})
	if err != nil {
		t.Fatal(err)
	}

	msgA := &statetranscript.ChatMessage{Id: 1, Seq: seqA, Mine: true, Text: "原始 A", Done: true}
	msgB := &statetranscript.ChatMessage{
		Id: 2, Seq: seqB, Mine: true, Text: "原始 B", Done: true,
		InlineEditing: true, InlineEditDraft: "  修改后的 B  ",
	}
	viewA := &state.SessionView{Id: sA.ID, Messages: []*statetranscript.ChatMessage{msgA}}
	viewB := &state.SessionView{Id: sB.ID, Messages: []*statetranscript.ChatMessage{msgB}}
	a.ReplaceSessionList([]session.Summary{sA, sB})
	a.Views[sA.ID] = viewA
	a.Views[sB.ID] = viewB
	a.CurrentID = sA.ID

	cpB := pane.NewChatPane("right", pane.ModeFull)
	cpB.SessionID = sB.ID

	tc.SubmitInlineEdit(cpB, msgB)

	if msgB.InlineEditing || msgB.InlineEditDraft != "" {
		t.Fatalf("提交原地编辑后应立即退出编辑态并清空草稿：editing=%v draft=%q", msgB.InlineEditing, msgB.InlineEditDraft)
	}
	waitCond(t, updates, "B 会话原地编辑同步重发完成", func() bool {
		return !viewB.Truncating && viewB.Cancel == nil && len(viewB.Messages) == 2 && viewB.Messages[1].Done
	})
	select {
	case req := <-reqCh:
		if req.SessionID != sB.ID || req.ModelID != modelB.ModelID || req.Text != "修改后的 B" {
			t.Fatalf("应严格按 B 窗格会话与模型重发，got session=%q model=%q text=%q", req.SessionID, req.ModelID, req.Text)
		}
	default:
		t.Fatal("未观察到外部引擎收到 B 会话重发请求")
	}
	if len(viewA.Messages) != 1 || viewA.Messages[0].Text != "原始 A" {
		t.Fatalf("非目标激活会话 A 不得受影响：%+v", viewA.Messages)
	}
}

func TestSubmitInlineEditAsyncExpansionExitsEditLocksSessionAndGrantsPeer(t *testing.T) {
	ctx := context.Background()
	runner := newMockActionResetEngineRunner()
	reqCh := make(chan pluginapi.EngineTurnRequest, 4)
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, _ func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		reqCh <- req
		return pluginapi.EngineTurnResult{StopReason: "done", Text: "异步展开重发完成"}, nil
	}
	tc, _, a, store, updates, model := newEngineTestHarness(t, runner)

	ws := t.TempDir()
	sTarget, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: ws, Model: model.Id, HarnessID: model.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	sPeer, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: ws, Title: "参考对话", Model: model.Id, HarnessID: model.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	sOther, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: ws, Model: model.Id, HarnessID: model.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	seqTarget, err := store.AppendReturningSeq(ctx, sTarget.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "旧提问"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendReturningSeq(ctx, sPeer.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "同伴会话的关键上下文"}}}); err != nil {
		t.Fatal(err)
	}

	msg := &statetranscript.ChatMessage{
		Id: 1, Seq: seqTarget, Mine: true, Text: "旧提问", Done: true,
		InlineEditing: true, InlineEditDraft: "请结合 @session:" + sPeer.ID + " 重新处理",
	}
	viewTarget := &state.SessionView{Id: sTarget.ID, Messages: []*statetranscript.ChatMessage{msg}}
	a.ReplaceSessionList([]session.Summary{sTarget, sPeer, sOther})
	a.Views[sTarget.ID] = viewTarget
	a.CurrentID = sTarget.ID

	cp := pane.NewChatPane("primary", pane.ModeFull)
	cp.SessionID = sTarget.ID

	tc.SubmitInlineEdit(cp, msg)

	// 异步展开完成前即须退出编辑态，防止用户重复触发提交。
	if msg.InlineEditing || msg.InlineEditDraft != "" {
		t.Fatalf("进入异步展开前应立即退出编辑态：editing=%v draft=%q", msg.InlineEditing, msg.InlineEditDraft)
	}
	// 异步期间切换主窗口激活会话，不应把提交偏移到新激活会话。
	a.CurrentID = sOther.ID

	waitCond(t, updates, "异步展开并重发完成", func() bool {
		return !viewTarget.Truncating && viewTarget.Cancel == nil && len(viewTarget.Messages) == 2 && viewTarget.Messages[1].Done
	})
	a.RT.FlushDB()

	gotSum, ok := a.FindSession(sTarget.ID)
	if !ok || !slices.Contains(gotSum.PeerGrants, sPeer.ID) {
		t.Fatalf("@session 引用提交后应授予目标会话单跳 PeerGrants，got=%v", gotSum.PeerGrants)
	}
	select {
	case req := <-reqCh:
		if req.SessionID != sTarget.ID {
			t.Fatalf("异步回包必须锁定发起时的目标会话 %q，实际 %q", sTarget.ID, req.SessionID)
		}
		if !strings.Contains(req.Text, "@session:"+sPeer.ID) || !strings.Contains(req.Text, "<referenced_sessions>") {
			t.Fatalf("异步展开后的正文应保留原引用并附加会话引用块，got=%q", req.Text)
		}
	default:
		t.Fatal("未观察到异步展开后的外部引擎重发请求")
	}
}

func TestSubmitInlineEditEmptyDraftWithFileRefAndFileChangeConfirm(t *testing.T) {
	ctx := context.Background()
	runner := newMockActionResetEngineRunner()
	tc, _, a, store, updates, model := newEngineTestHarness(t, runner)

	// nil 消息安全空操作。
	tc.SubmitInlineEdit(nil, nil)

	ws := t.TempDir()
	target := filepath.Join(ws, "main.go")
	if err := os.WriteFile(target, []byte("package main\n// v0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{CWD: ws, Model: model.Id, HarnessID: model.AgentID})
	if err != nil {
		t.Fatal(err)
	}
	seq0, err := store.AppendReturningSeq(ctx, sum.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "修改文件"}}})
	if err != nil {
		t.Fatal(err)
	}
	seq1, err := store.AppendReturningSeq(ctx, sum.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "已修改"}}})
	if err != nil {
		t.Fatal(err)
	}

	fcMgr := a.RT.Data.FileChanges
	a.AgentRuntime.Workflow.FileChanges = fcMgr
	rel, beforePtr, beforeStat, warn, err := fcMgr.CaptureBeforeToolWrite(target, a.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("package main\n// v1\n"), 0o644); err != nil {
		rel()
		t.Fatal(err)
	}
	ref := fcMgr.RecordAfterToolWrite(sum.ID, ws, target, beforePtr, beforeStat, "package main\n// v1\n", warn)
	rel()

	userMsg := &statetranscript.ChatMessage{
		Id: 1, Seq: seq0, Mine: true, Text: "修改文件", Done: true,
		FileRefs:      []llm.FileAttachment{{Name: "spec.md", Path: filepath.Join(ws, "spec.md")}},
		InlineEditing: true, InlineEditDraft: "   ",
	}
	replyMsg := &statetranscript.ChatMessage{
		Id: 2, Seq: seq1, Mine: false, Text: "已修改", Done: true,
		ToolCalls: []*statetranscript.ToolCallEntry{{Id: "call-1", Name: "write", Done: true, Changes: ref}},
	}
	view := &state.SessionView{Id: sum.ID, Messages: []*statetranscript.ChatMessage{userMsg, replyMsg}}
	a.ReplaceSessionList([]session.Summary{sum})
	a.Views[sum.ID] = view
	a.CurrentID = sum.ID

	tc.SubmitInlineEdit(nil, userMsg)

	waitCond(t, updates, "带文件变更的空草稿附件重发打开确认框", func() bool {
		return a.AgentRuntime.Workflow.RevertModal != nil && !a.AgentRuntime.Workflow.RevertModal.Checking
	})
	modal := a.AgentRuntime.Workflow.RevertModal
	if modal.SessionID != sum.ID || !modal.IsEditResend || len(modal.EditedFileRefs) != 1 || modal.EditedFileRefs[0].Name != "spec.md" {
		t.Fatalf("应进入目标会话的编辑重发文件确认框并保留附件：%+v", modal)
	}
}

// callbacks_test.go 验证外部引擎工具完成携带 DiffPath 或 Changes 时自动触发工作区刷新。
package turnhost

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	pluginruntime "plume/internal/plugin/runtime"
)

func TestApplyToolDoneRefreshesWorkspaceForExternalDiffAndChanges(t *testing.T) {
	cwd := t.TempDir()

	newDeps := func(onSync func(force bool)) (CallbackDeps, *state.App, *statetranscript.ChatMessage) {
		view := &state.SessionView{Id: "s-1"}
		reply := &statetranscript.ChatMessage{Id: 1}
		curReply := reply
		app := &state.App{
			CurrentID: "s-1",
			Sessions:  []session.Summary{{ID: "s-1", CWD: cwd}},
			Views:     map[string]*state.SessionView{"s-1": view},
		}
		deps := CallbackDeps{
			App: app,
			Host: &Host{
				WorkspaceOps: WorkspaceOps{
					SyncOpenPanelsWorkspace: onSync,
				},
			},
			View:            view,
			CurReply:        &curReply,
			ScopeCWD:        cwd,
			SessionID:       "s-1",
			Update:          func(fn func()) { fn() },
			UpdateAndNotify: func(fn func()) { fn() },
			NewMessage: func(mine bool, text string, at time.Time) *statetranscript.ChatMessage {
				return &statetranscript.ChatMessage{Mine: mine, Text: text}
			},
			MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
			RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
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
		cb, _ := BuildTurnCallbacks(deps)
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
		cb, _ := BuildTurnCallbacks(deps)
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
		cb, _ := BuildTurnCallbacks(deps)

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
		cb, _ := BuildTurnCallbacks(deps)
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
		step2 := &statetranscript.ChatMessage{Id: 2, Text: "后续正文"}
		deps.View.Messages = []*statetranscript.ChatMessage{
			{Id: 0, Seq: 0, Mine: true, Text: "提问", Done: true},
			step1,
			step2,
		}
		cb, _ := BuildTurnCallbacks(deps)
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
		cb, _ := BuildTurnCallbacks(deps)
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
		subApp.ReplaceSessionList(append(subApp.Sessions, session.Summary{ID: "sub-1", ParentSessionID: "s-1", Owner: "subagents"}))
		subCB, _ := BuildTurnCallbacks(subDeps)
		subCB.OnWarning("background warning")
		if len(subApp.PendingToasts) != 0 {
			t.Fatalf("后台子会话告警不应弹出全局 Toast，got=%+v", subApp.PendingToasts)
		}
	})
}

func TestStreamCallbacksSyncStreamAndChatSignals(t *testing.T) {
	view := &state.SessionView{Id: "s-stream"}
	reply := &statetranscript.ChatMessage{Id: 1}
	stream := reply.EnsureStream()
	curReply := reply
	app := &state.App{
		CurrentID: "s-stream",
		Views:     map[string]*state.SessionView{"s-stream": view},
	}
	msgSig := app.ViewSignal("s-stream", view).MessagesRev
	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:             app,
		View:            view,
		CurReply:        &curReply,
		SessionID:       "s-stream",
		Update:          func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) { fn() },
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			return &statetranscript.ChatMessage{Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnThinking("step-1")
	if stream.Thinking.Peek() != "step-1" || !stream.HasThinking.Peek() || stream.Progress.Peek() == 0 {
		t.Fatalf("OnThinking 应同步流式思考信号: thinking=%q hasThinking=%v progress=%d", stream.Thinking.Peek(), stream.HasThinking.Peek(), stream.Progress.Peek())
	}
	afterFirstThink := msgSig.Peek()
	cb.OnThinking(" more")
	if stream.Thinking.Peek() != "step-1 more" || msgSig.Peek() != afterFirstThink {
		t.Fatalf("连续思考增量应走 StreamSignals 热路径，不触发无关会话消息修订: rev=%d->%d", afterFirstThink, msgSig.Peek())
	}

	cb.OnText("hello")
	afterFirstWord := msgSig.Peek()
	if stream.Text.Peek() != "hello" || !stream.HasText.Peek() || afterFirstWord <= afterFirstThink {
		t.Fatalf("首字应同步 StreamSignals 并推进会话 MessagesRev: text=%q hasText=%v rev=%d->%d", stream.Text.Peek(), stream.HasText.Peek(), afterFirstThink, afterFirstWord)
	}
	cb.OnText(" world")
	if stream.Text.Peek() != "hello world" || msgSig.Peek() != afterFirstWord {
		t.Fatalf("中间文本增量应仅推 StreamSignals: text=%q rev=%d->%d", stream.Text.Peek(), afterFirstWord, msgSig.Peek())
	}

	// 验证工具参数与实时输出增量仅推 tc.DeltaRev，不推 MessagesRev；write 首次解析到 path 时才补推一次 MessagesRev。
	cb.OnToolUseStart("tc-stream", "write")
	afterToolStart := msgSig.Peek()
	tc := curReply.ToolCalls[0]
	deltaSig := tc.EnsureDeltaRev()
	cb.OnToolUseDelta("tc-stream", `{"content":"a",`)
	if deltaSig.Peek() == 0 || msgSig.Peek() != afterToolStart {
		t.Fatalf("普通工具参数增量应仅推进 DeltaRev 而不推进 MessagesRev: delta=%d msgRev=%d->%d", deltaSig.Peek(), afterToolStart, msgSig.Peek())
	}
	beforePathDelta := deltaSig.Peek()
	cb.OnToolUseDelta("tc-stream", `"path":"main.go"}`)
	if deltaSig.Peek() <= beforePathDelta || msgSig.Peek() <= afterToolStart {
		t.Fatalf("首次提取到工具路径时应推进 DeltaRev 并补推一次 MessagesRev: delta=%d->%d msgRev=%d->%d", beforePathDelta, deltaSig.Peek(), afterToolStart, msgSig.Peek())
	}
	afterPath := msgSig.Peek()
	tc.LastDeltaNotifyAt = time.Time{}
	beforeOutDelta := deltaSig.Peek()
	cb.OnToolOutputDelta("tc-stream", "stdout line\n")
	if deltaSig.Peek() <= beforeOutDelta || msgSig.Peek() != afterPath {
		t.Fatalf("工具实时输出增量应仅推进 DeltaRev 而不推进 MessagesRev: delta=%d->%d msgRev=%d->%d", beforeOutDelta, deltaSig.Peek(), afterPath, msgSig.Peek())
	}

	cb.OnStepStart(1, 2)
	if !stream.Done.Peek() || msgSig.Peek() <= afterPath || curReply == reply {
		t.Fatalf("OnStepStart 应将旧步流式信号置 Done 并切换新步推进 MessagesRev: done=%v rev=%d->%d", stream.Done.Peek(), afterPath, msgSig.Peek())
	}
}

func TestBackgroundSubagentStreamDeltasDoNotSpamMessagesSignal(t *testing.T) {
	parentView := &state.SessionView{Id: "parent-sess"}
	app := &state.App{
		CurrentID: "parent-sess",
		Views:     map[string]*state.SessionView{"parent-sess": parentView},
	}
	parentSig := app.ViewSignal("parent-sess", parentView)
	baseParentMsg := parentSig.MessagesRev.Peek()
	baseParentRun := parentSig.RunningRev.Peek()

	type subFixture struct {
		view    *state.SessionView
		reply   *statetranscript.ChatMessage
		cb      agent.TurnCallbacks
		baseRev uint64
	}
	subs := make([]subFixture, 4)
	for i := range subs {
		sid := "sub-bg-" + string(rune('1'+i))
		v := &state.SessionView{Id: sid}
		r := &statetranscript.ChatMessage{Id: 100 + i}
		cur := r
		app.Views[sid] = v
		baseRev := app.ViewSignal(sid, v).MessagesRev.Peek()
		cb, _ := BuildTurnCallbacks(CallbackDeps{
			App:             app,
			View:            v,
			CurReply:        &cur,
			SessionID:       sid,
			Update:          func(fn func()) { fn() },
			UpdateAndNotify: func(fn func()) { fn() },
			NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
				return &statetranscript.ChatMessage{Mine: mine, Text: text}
			},
			MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
			RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
			RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
		})
		subs[i] = subFixture{view: v, reply: r, cb: cb, baseRev: baseRev}
	}

	// 4 个后台不可见子代理（cur.Stream == nil）并发各推 500 思考 + 500 正文 + 200 工具参数 + 200 工具输出（共 5600 次 delta）。
	for idx := range subs {
		s := &subs[idx]
		s.cb.OnToolUseStart("tc-1", "write")
		for k := 0; k < 500; k++ {
			s.cb.OnThinking("思")
		}
		for k := 0; k < 500; k++ {
			s.cb.OnText("文")
		}
		for k := 0; k < 200; k++ {
			s.cb.OnToolUseDelta("tc-1", `{"content":"x"}`)
			s.cb.OnToolOutputDelta("tc-1", "line\n")
		}
	}

	if parentSig.MessagesRev.Peek() != baseParentMsg || parentSig.RunningRev.Peek() != baseParentRun {
		t.Fatalf("后台不可见子代理流式 delta 绝不可扰动父会话信号：msg=%d->%d run=%d->%d",
			baseParentMsg, parentSig.MessagesRev.Peek(), baseParentRun, parentSig.RunningRev.Peek())
	}
	var notifies uint64
	for _, s := range subs {
		notifies += app.ViewSignal(s.view.Id, s.view).MessagesRev.Peek() - s.baseRev
	}
	// 每个子代理仅 OnToolUseStart(1) + firstThink(1) + firstWord(1) = 3 次，4 个共 12 次；绝不可随 5600 次 delta 线性放大。
	if notifies > 16 {
		t.Fatalf("后台不可见子代理 5600 次流式 delta 绝不可轰炸会话 MessagesRev：实际通知 %d 次", notifies)
	}
	for idx, s := range subs {
		if len([]rune(s.reply.Thinking)) != 500 || len([]rune(s.reply.Text)) != 500 {
			t.Fatalf("子代理 %d 内存内容必须完整无损：think=%d text=%d", idx, len([]rune(s.reply.Thinking)), len([]rune(s.reply.Text)))
		}
		if len(s.reply.ToolCalls) != 1 || s.reply.ToolCalls[0].LiveOutput == "" {
			t.Fatalf("子代理 %d 工具输出应完整保留在内存", idx)
		}
	}
}

func TestBuildApproverTimeoutWrapsDeadlineExceeded(t *testing.T) {
	var canceledID string
	app := &state.App{}
	approver := BuildApprover(CallbackDeps{
		App:             app,
		SessionID:       "s-timeout",
		ApprovalTimeout: 20 * time.Millisecond,
		Host: &Host{
			CancelApproval: func(id string) {
				canceledID = id
			},
		},
		UpdateAndNotify: func(fn func()) { fn() },
	})

	dec, err := approver(context.Background(), agent.ApprovalRequest{
		ID:       "apr-timeout-1",
		ToolName: "bash",
	})
	if dec.Verdict != agent.VerdictDeny || dec.Source != agent.SourceUnavailable {
		t.Fatalf("expected VerdictDeny+SourceUnavailable on approval timeout, got %+v", dec)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("approval timeout must wrap context.DeadlineExceeded, got %v", err)
	}
	if canceledID != "apr-timeout-1" {
		t.Fatalf("expected CancelApproval called for apr-timeout-1, got %q", canceledID)
	}
}

func TestBuildApproverUnifiedTimeoutAndNoUIRace(t *testing.T) {
	ctx := context.Background()

	// 1. 审批卡统一设置非零超时截止时间，超时自动撤卡并返回包装 context.DeadlineExceeded 的 VerdictDeny；人工拍板则立即放行。
	var notified atomic.Int32
	app := &state.App{}
	app.Host.NotifyDesktop = func(_, _, _ string) {
		notified.Add(1)
	}
	enqueued := make(chan *state.PendingApproval, 1)
	approver := BuildApprover(CallbackDeps{
		App:             app,
		SessionID:       "s-interactive",
		ApprovalTimeout: 500 * time.Millisecond,
		UpdateAndNotify: func(fn func()) {
			fn()
			if approvals := app.AgentRuntime.Approvals(); len(approvals) > 0 {
				select {
				case enqueued <- approvals[len(approvals)-1]:
				default:
				}
			}
		},
	})
	type aprRes struct {
		dec agent.ApprovalDecision
		err error
	}
	outCh := make(chan aprRes, 1)
	go func() {
		dec, err := approver(ctx, agent.ApprovalRequest{
			ID:          "apr-interactive-1",
			SessionID:   "s-interactive",
			ToolName:    "bash",
			Title:       "运行命令",
			AllowAlways: true,
		})
		outCh <- aprRes{dec, err}
	}()

	var pa *state.PendingApproval
	select {
	case pa = <-enqueued:
	case <-time.After(2 * time.Second):
		t.Fatal("等待审批卡入队超时")
	}
	if pa.ExpiresAt.IsZero() {
		t.Fatalf("统一超时契约下审批卡 ExpiresAt 不得为零值")
	}
	if got := notified.Load(); got != 1 {
		t.Fatalf("入队审批应仅触发 1 次桌面通知，got=%d", got)
	}
	pa.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}
	select {
	case res := <-outCh:
		if res.err != nil || res.dec.Verdict != agent.VerdictAllowOnce {
			t.Fatalf("人工拍板后应返回 VerdictAllowOnce，got=%+v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待人工拍板返回超时")
	}

	// 2. 并发改写主线程 UI Steward.Active 横幅态时，后台 BuildApprover 绝不得触碰 UI 字段导致 -race 竞态。
	store2, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions2.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store2.Close() })
	plainSes, err := store2.CreateWithOptions(ctx, session.CreateOptions{Title: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	app2 := &state.App{
		RT: &state.Runtime{
			Data: &state.DataHub{Store: store2},
			Ext:  &state.ExtensionHub{},
		},
	}
	uiCh := make(chan func(), 16)
	stopUI := make(chan struct{})
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-stopUI:
				return
			default:
				// 模拟主线程持续刷新 Steward 横幅 UI 字段。
				app2.AgentRuntime.Steward.Active = !app2.AgentRuntime.Steward.Active
			}
		}
	}()
	approver2 := BuildApprover(CallbackDeps{
		App:             app2,
		SessionID:       plainSes.ID,
		ApprovalTimeout: time.Second,
		UpdateAndNotify: func(fn func()) {
			uiCh <- func() {
				fn()
				if approvals := app2.AgentRuntime.Approvals(); len(approvals) > 0 {
					pa := approvals[len(approvals)-1]
					pa.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictAllowAlways, Source: agent.SourceHuman}
				}
			}
		},
	})
	for i := 0; i < 10; i++ {
		if _, err := approver2(ctx, agent.ApprovalRequest{
			ID:          "apr-norace",
			SessionID:   plainSes.ID,
			ToolName:    "bash",
			AllowAlways: true,
		}); err != nil {
			close(stopUI)
			<-uiDone
			t.Fatalf("approver2 failed: %v", err)
		}
	}
	close(stopUI)
	<-uiDone
}

func TestToolCallIDReconcileUpdatesEntryInPlaceBeforeToolDone(t *testing.T) {
	app := &state.App{}
	view := &state.SessionView{Id: "sess-side"}
	reply := &statetranscript.ChatMessage{}
	view.Messages = []*statetranscript.ChatMessage{reply}
	cur := reply

	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:       app,
		SessionID: view.Id,
		View:      view,
		CurReply:  &cur,
		Update:    func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) {
			fn()
		},
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			return &statetranscript.ChatMessage{Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnToolUseStart("eng-tmp-1", "plume.side-chat/dispatch_task")
	cb.OnToolCallIDReconcile("eng-tmp-1", "mcp-call-7")
	det := json.RawMessage(`{"taskId":"sctask-7","callId":"mcp-call-7","title":"交接主会话"}`)
	cb.OnToolDone(
		llm.Content{Type: "tool_use", ID: "mcp-call-7", Name: "plume.side-chat/dispatch_task"},
		llm.Content{Type: "tool_result", ToolUseID: "mcp-call-7", Name: "plume.side-chat/dispatch_task", Summary: "交接主会话", Details: det},
	)

	if len(reply.ToolCalls) != 1 {
		t.Fatalf("expected 1 reconciled ToolCallEntry, got %d", len(reply.ToolCalls))
	}
	tc := reply.ToolCalls[0]
	if tc.Id != "mcp-call-7" || tc.StableKey() != "eng-tmp-1" || !tc.Done || tc.Summary != "交接主会话" || string(tc.Details) != string(det) {
		t.Fatalf("reconciled ToolCallEntry mismatch: id=%q stableKey=%q entry=%+v", tc.Id, tc.StableKey(), tc)
	}
}

func TestTurnCallbacksForwardLiveHubAndReconcileToolID(t *testing.T) {
	ctx := context.Background()
	pluginRT := pluginruntime.New(t.TempDir(), nil)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	frameCh := make(chan pluginapi.SessionLiveFrame, 128)
	if err := pluginRT.RegisterTestInProcessPlugin(pluginruntime.TestInProcessPluginSpec{
		Manifest: pluginapi.Manifest{
			ManifestVersion: pluginapi.ManifestVersion,
			ID:              "plume.turnhost-live-probe",
			Version:         "1.0.0",
			DisplayName:     "Turnhost Live Probe",
			API:             pluginapi.V2_15Range,
			Runtime:         pluginapi.RuntimeNativeBin,
			Activation:      pluginapi.ActivationSpec{Mode: pluginapi.ActivationOnStartup},
			Observe:         pluginapi.StewardObserveAll,
			ObserveDrafts:   true,
			Capabilities: []pluginapi.CapabilityGrant{
				{Name: pluginapi.CapSessionObserveAll},
				{Name: pluginapi.CapSessionsRead},
			},
		},
		RunStream: func(_ context.Context, in io.Reader, out io.Writer) error {
			okTrue := true
			br := bufio.NewReader(in)
			for {
				env, err := pluginapi.ReadFrame(br)
				if err != nil {
					return err
				}
				switch env.Op {
				case pluginapi.OpHello:
					req, derr := pluginapi.DecodeHelloRequest(env.Body)
					if derr != nil {
						return derr
					}
					resp, _ := json.Marshal(pluginapi.HelloResponse{
						PluginID: req.PluginID, PluginVersion: req.PluginVersion, ManifestSHA256: req.ManifestSHA256,
						Selected: pluginapi.Version{Major: 2, Minor: 15}, Nonce: req.Nonce, Concurrency: req.Concurrency,
					})
					if werr := pluginapi.WriteFrame(out, pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: resp,
					}); werr != nil {
						return werr
					}
				case pluginapi.OpPing, pluginapi.OpShutdown:
					_ = pluginapi.WriteFrame(out, pluginapi.Envelope{
						V: pluginapi.ProtocolVersion, ID: env.ID, Kind: pluginapi.KindResponse, OK: &okTrue, Body: json.RawMessage(`{}`),
					})
					if env.Op == pluginapi.OpShutdown {
						return nil
					}
				case pluginapi.OpSessionLive:
					if frame, derr := pluginapi.DecodeSessionLiveFrame(env.Body); derr == nil {
						frameCh <- frame
					}
				}
			}
		},
	}); err != nil {
		t.Fatalf("register live probe plugin: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !pluginRT.HasReadyLiveObservers() {
		time.Sleep(10 * time.Millisecond)
	}
	if !pluginRT.HasReadyLiveObservers() {
		t.Fatal("timed out waiting for ready live observer")
	}

	app := &state.App{}
	view := &state.SessionView{Id: "sess-live-cb"}
	reply := &statetranscript.ChatMessage{}
	view.Messages = []*statetranscript.ChatMessage{reply}
	cur := reply
	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:       app,
		Host:      &Host{TurnOps: TurnOps{LiveHub: pluginRT.LiveHub}},
		SessionID: view.Id,
		TurnID:    "turn-live-1",
		View:      view,
		CurReply:  &cur,
		Update:    func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) {
			fn()
		},
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			return &statetranscript.ChatMessage{Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnStepStart(1, 2)
	cb.OnThinking("plan step")
	cb.OnText("draft output")
	cb.OnToolUseStart("eng-tmp-1", "plume.side-chat/dispatch_task")
	cb.OnToolStart(llm.Content{ID: "eng-tmp-1", Name: "plume.side-chat/dispatch_task", Input: json.RawMessage(`{"title":"交接"}`)})
	cb.OnToolCallIDReconcile("eng-tmp-1", "mcp-call-7")
	cb.OnToolDone(
		llm.Content{ID: "mcp-call-7", Name: "plume.side-chat/dispatch_task"},
		llm.Content{ToolUseID: "mcp-call-7", Name: "plume.side-chat/dispatch_task", Summary: "交接主会话"},
	)
	cb.OnRetry(llm.RetryNotice{Attempt: 2, MaxAttempts: 3, Delay: 500 * time.Millisecond, Reason: "rate limited"})
	cb.OnCompactionProgress(agent.CompactionProgress{Stage: compaction.ProgressRunning})
	cb.OnCompactionProgress(agent.CompactionProgress{Stage: compaction.ProgressDone})
	cb.OnReset()
	pluginRT.LiveHub().FinishSession(view.Id)

	var (
		sawDraft      bool
		sawReconciled bool
		sawRetry      bool
		sawCompacting bool
		sawReset      bool
		sawFinish     bool
		lastSeq       uint64
	)
	waitUntil := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitUntil) && !sawFinish {
		select {
		case f := <-frameCh:
			if f.SessionID != view.Id {
				continue
			}
			if f.Seq <= lastSeq {
				t.Fatalf("live frame seq must strictly increase: prev=%d cur=%d frame=%+v", lastSeq, f.Seq, f)
			}
			lastSeq = f.Seq
			if f.TextDelta == "draft output" {
				sawDraft = true
			}
			for _, slot := range f.ActiveTools {
				if slot.CallID == "mcp-call-7" {
					sawReconciled = true
				}
			}
			if f.Retry != nil && f.Retry.Attempt == 2 && f.Retry.Reason == "rate limited" {
				sawRetry = true
			}
			if f.Phase == pluginapi.LivePhaseCompacting {
				sawCompacting = true
			}
			if f.Reset && f.StreamGen > 0 {
				sawReset = true
			}
			if f.Phase == pluginapi.LivePhaseIdle && !f.Running && sawReset {
				sawFinish = true
			}
		case <-time.After(20 * time.Millisecond):
		}
	}
	if !sawDraft || !sawReconciled || !sawRetry || !sawCompacting || !sawReset || !sawFinish {
		t.Fatalf("missing expected live frames: draft=%v reconciled=%v retry=%v compacting=%v reset=%v finish=%v",
			sawDraft, sawReconciled, sawRetry, sawCompacting, sawReset, sawFinish)
	}
}

func TestOnStepSavedPopulatesUsageAndProviderAcrossSteps(t *testing.T) {
	step0 := &statetranscript.ChatMessage{Id: 1, ProviderID: "anthropic", ModelID: "claude-sonnet-4-6"}
	view := &state.SessionView{Id: "s-usage", Messages: []*statetranscript.ChatMessage{step0}}
	curReply := step0
	app := &state.App{
		CurrentID: "s-usage",
		Views:     map[string]*state.SessionView{"s-usage": view},
	}
	nextID := 1
	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:             app,
		View:            view,
		CurReply:        &curReply,
		ProviderID:      "anthropic",
		ModelID:         "claude-sonnet-4-6",
		SessionID:       "s-usage",
		Update:          func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) { fn() },
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			nextID++
			return &statetranscript.ChatMessage{Id: nextID, Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnStepSaved(0, 10, &llm.Usage{Input: 1000, Output: 200, CacheRead: 5000, Total: 6200})
	if step0.Seq != 10 || step0.OutputTokens != 200 || step0.Usage == nil || step0.Usage.CacheRead != 5000 {
		t.Fatalf("第 0 步落盘回调未实时回写 Usage：seq=%d out=%d usage=%+v", step0.Seq, step0.OutputTokens, step0.Usage)
	}

	cb.OnStepStart(1, -1)
	step1 := curReply
	if step1 == step0 || step1.ProviderID != "anthropic" || step1.ModelID != "claude-sonnet-4-6" {
		t.Fatalf("第 1 步应继承 ProviderID 与 ModelID：%+v", step1)
	}
	cb.OnStepSaved(1, 12, &llm.Usage{Input: 500, Output: 350, CacheRead: 9000, Total: 9850})
	if step1.Seq != 12 || step1.OutputTokens != 350 || step1.Usage == nil || step1.Usage.Total != 9850 {
		t.Fatalf("第 1 步落盘回调未实时回写 Usage：seq=%d out=%d usage=%+v", step1.Seq, step1.OutputTokens, step1.Usage)
	}
	if step0.Usage.Total != 6200 {
		t.Fatalf("第 1 步回写不应覆盖第 0 步 Usage：%+v", step0.Usage)
	}
}

func TestOnTextReplacePreservesThinkingAndClearsTools(t *testing.T) {
	reply := &statetranscript.ChatMessage{Id: 1}
	view := &state.SessionView{Id: "s-repeat", Messages: []*statetranscript.ChatMessage{reply}}
	curReply := reply
	app := &state.App{
		CurrentID: "s-repeat",
		Views:     map[string]*state.SessionView{"s-repeat": view},
	}
	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:             app,
		View:            view,
		CurReply:        &curReply,
		SessionID:       "s-repeat",
		Update:          func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) { fn() },
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			return &statetranscript.ChatMessage{Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnThinking("先想一下")
	cb.OnText("正常前缀。\n好。\n执行。\n写。\n调用。\n")
	cb.OnToolUse(llm.Content{ID: "tc-pending", Name: "read"})
	firstWord := reply.FirstWordAt

	cb.OnTextReplace("正常前缀。\n好。\n执行。\n写。")

	if reply.Text != "正常前缀。\n好。\n执行。\n写。" {
		t.Fatalf("OnTextReplace 未同步替换正文，got=%q", reply.Text)
	}
	if reply.Thinking != "先想一下" {
		t.Fatalf("OnTextReplace 不得清空思考内容，got=%q", reply.Thinking)
	}
	if !reply.FirstWordAt.Equal(firstWord) {
		t.Fatalf("OnTextReplace 不得重置首字时间")
	}
	if len(reply.ToolCalls) != 0 {
		t.Fatalf("OnTextReplace 应清除未执行的工具调用，got=%+v", reply.ToolCalls)
	}
}

func TestOnToolStartReleasesPartialBufWithoutOnToolUse(t *testing.T) {
	reply := &statetranscript.ChatMessage{Id: 1}
	view := &state.SessionView{Id: "s-ext", Messages: []*statetranscript.ChatMessage{reply}}
	curReply := reply
	app := &state.App{
		CurrentID: "s-ext",
		Views:     map[string]*state.SessionView{"s-ext": view},
	}
	cb, _ := BuildTurnCallbacks(CallbackDeps{
		App:             app,
		View:            view,
		CurReply:        &curReply,
		SessionID:       "s-ext",
		Update:          func(fn func()) { fn() },
		UpdateAndNotify: func(fn func()) { fn() },
		NewMessage: func(mine bool, text string, _ time.Time) *statetranscript.ChatMessage {
			return &statetranscript.ChatMessage{Mine: mine, Text: text}
		},
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
		RecordRetryWaiting: func(*statetranscript.ChatMessage, llm.RetryNotice, time.Time) {},
		RecordTouchedFile:  func(*state.SessionView, string, string, json.RawMessage, string) {},
	})

	cb.OnToolUseStart("call-ext-1", "bash")
	cb.OnToolUseDelta("call-ext-1", `{"command":"echo streaming"}`)
	if len(reply.ToolCalls) != 1 {
		t.Fatalf("应存在 1 条工具调用，got=%d", len(reply.ToolCalls))
	}
	tc := reply.ToolCalls[0]
	if bLen, _ := tc.PartialInputMetrics(); bLen == 0 {
		t.Fatal("OnToolUseDelta 后 partialBuf 应记录流式参数")
	}

	// 外部执行引擎跳过 OnToolUse 直接发 OnToolStart：必须落定终态 Input 并释放 partialBuf。
	finalInput := json.RawMessage(`{"command":"echo final_expanded_command_text"}`)
	cb.OnToolStart(llm.Content{ID: "call-ext-1", Name: "bash", Input: finalInput})

	if string(tc.Input) != string(finalInput) {
		t.Fatalf("OnToolStart 后 Input 未落定：got=%q want=%q", string(tc.Input), string(finalInput))
	}
	if bLen, rLen := tc.PartialInputMetrics(); bLen != 0 || rLen != 0 {
		t.Fatalf("OnToolStart 后应释放 partialBuf 避免常驻双份内存并遮蔽终态字数：bytes=%d runes=%d", bLen, rLen)
	}
	if got := tc.PartialInputText(); got != "" {
		t.Fatalf("OnToolStart 后 PartialInputText 应为空，got=%q", got)
	}
}

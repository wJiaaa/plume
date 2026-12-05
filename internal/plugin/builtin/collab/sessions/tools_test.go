package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestToolsSendMessageGuardsPacerAndCommitOnlyOnSuccess(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	ledger := delivery.NewLetterLedger()
	ledger.SetClock(clock)
	causes := delivery.NewCauseTracker()
	pacer := guard.NewPeerPacerWithClock(clock)
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Ledger: ledger,
		Clock:  clock,
		Window: time.Hour, // 避免后台计时器干扰确定性断言
	})
	t.Cleanup(hub.Close)

	origin := session.Summary{
		ID:        "s-origin",
		Title:     "主协调会话",
		ProjectID: "proj-1",
		CreatedAt: 100,
	}
	worker := session.Summary{
		ID:        "s-worker",
		Title:     "实现子任务",
		ProjectID: "proj-1",
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID:  "s-origin",
			ToolCallID: "tc-spawn-1",
			Name:       "worker-1",
			ReportBack: true,
		},
		CreatedAt: 200,
	}
	workerWithCallIn := session.Summary{
		ID:        "s-worker-callin",
		Title:     "侧聊派发会话",
		ProjectID: "proj-1",
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID:  "s-origin",
			ToolCallID: "tc-spawn-2",
			CallIn:     "s-sidechat-1",
			Name:       "worker-side",
			ReportBack: true,
		},
		CreatedAt: 220,
	}
	sibling := session.Summary{
		ID:        "s-sibling",
		Title:     "测试会话",
		ProjectID: "proj-1",
		SpawnedFromMeta: &session.SpawnedFromInfo{
			SessionID: "s-origin",
			Name:      "tester",
		},
		CreatedAt: 240,
	}
	archived := session.Summary{
		ID:        "s-arch",
		Title:     "归档发件人",
		ProjectID: "proj-1",
		Archived:  true,
		CreatedAt: 260,
	}
	all := []session.Summary{origin, worker, workerWithCallIn, sibling, archived}

	var failDeliver atomic.Bool
	svc := NewService(HostDeps{
		ListSessions: func(context.Context) ([]session.Summary, error) { return all, nil },
		GetRecords: func(_ context.Context, sid string) ([]session.Record, error) {
			if sid == sibling.ID {
				det, _ := json.Marshal(workflow.TodoDetails{
					Todos: []workflow.TodoItem{
						{ID: "t1", Content: "搭建测试夹具", Status: workflow.TodoCompleted},
						{ID: "t2", Content: "补充竞态单测", Status: workflow.TodoInProgress},
					},
				})
				return []session.Record{{
					Seq: 0,
					Message: llm.Message{
						Role:    llm.RoleUser,
						Content: []llm.Content{{Type: "tool_result", Name: "todo_write", Details: det}},
					},
				}}, nil
			}
			return nil, nil
		},
		Hub:    hub,
		Ledger: ledger,
		Causes: causes,
		Pacer:  pacer,
		LiveStatus: func(sid string) SessionLiveInfo {
			switch sid {
			case worker.ID:
				return SessionLiveInfo{Running: true}
			case sibling.ID:
				return SessionLiveInfo{Running: true, WaitingApproval: true, WaitingReason: "bash"}
			default:
				return SessionLiveInfo{}
			}
		},
		DeliverLetter: func(_ context.Context, letter delivery.PeerLetter) error {
			if failDeliver.Load() {
				return errors.New("simulated transport error")
			}
			ledger.Record(letter, delivery.LetterQueued)
			hub.EnqueueLetter(letter)
			return nil
		},
		Clock: clock,
	})

	tools := svc.Tools()
	if len(tools) != 3 {
		t.Fatalf("expected 3 tools, got=%d", len(tools))
	}
	toolByName := map[string]agent.Tool{}
	for _, tl := range tools {
		def := tl.Definition()
		toolByName[def.Name] = tl
		if tlo, ok := tl.(agent.TopLevelOnlyTool); !ok || !tlo.TopLevelOnly() {
			t.Fatalf("tool %s must implement TopLevelOnlyTool=true", def.Name)
		}
		if mp, ok := tl.(agent.ToolMetadataProvider); !ok || mp.Meta().Plugin != PluginID || !mp.Meta().Builtin {
			t.Fatalf("tool %s must declare ToolMeta{Plugin:%q, Builtin:true}", def.Name, PluginID)
		}
	}
	if !toolByName[ToolListSessions].ReadOnly() || !toolByName[ToolReadSession].ReadOnly() || toolByName[ToolSendMessage].ReadOnly() {
		t.Fatal("unexpected ReadOnly flags on sessions tools")
	}

	// 1. 验证 list_sessions 输出地址、状态（干活/等人/闲着）与当前 todo 步。
	listOut := toolByName[ToolListSessions].Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"linked":true}`))
	if listOut.IsError {
		t.Fatalf("list_sessions failed: %s", listOut.Content)
	}
	for _, want := range []string{"worker-1 [s-worker]", "干活", "tester [s-sibling]", "等人", "补充竞态单测 (1/2)"} {
		if !strings.Contains(listOut.Content, want) {
			t.Fatalf("list_sessions missing %q in:\n%s", want, listOut.Content)
		}
	}

	sendTool := toolByName[ToolSendMessage]

	// 2. 汇报防双份守卫：worker 带 ReportBack && CallIn=="" 且本轮起因是来处信 CausePeer -> 禁止重复回寄来处且不扣令牌。
	causes.SetCause(worker.ID, delivery.TurnCause{By: delivery.CausePeer, SourceID: origin.ID})
	blockedOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: worker.ID}, json.RawMessage(`{"to":"s-origin","message":"任务完成汇报"}`))
	if !blockedOut.IsError || !strings.Contains(blockedOut.Content, "reportBack") {
		t.Fatalf("expected reportBack duplicate guard block, got=%+v", blockedOut)
	}
	if pacer.PairCount() != 0 {
		t.Fatalf("blocked send must not commit PeerPacer, pairs=%d", pacer.PairCount())
	}

	// 同一轮给兄弟会话发信仍放行；带 CallIn 的会话由来处信唤醒回寄 origin 也放行；人类触发轮次不受拦截。
	sibOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: worker.ID}, json.RawMessage(`{"to":"tester","message":"帮我跑一下集成测试"}`))
	if sibOut.IsError {
		t.Fatalf("sending to sibling should succeed, got=%+v", sibOut)
	}
	causes.SetCause(workerWithCallIn.ID, delivery.TurnCause{By: delivery.CausePeer, SourceID: origin.ID})
	callInOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: workerWithCallIn.ID}, json.RawMessage(`{"to":"s-origin","message":"来自 callIn 会话的说明"}`))
	if callInOut.IsError {
		t.Fatalf("worker with CallIn != '' should not be blocked by reportsTo, got=%+v", callInOut)
	}
	causes.SetCause(worker.ID, delivery.TurnCause{By: delivery.CauseHuman})

	// 3. 归档发送方禁止发信。
	archOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: archived.ID}, json.RawMessage(`{"to":"s-origin","message":"hello"}`))
	if !archOut.IsError {
		t.Fatal("archived sender must be rejected")
	}

	// 4. 投递失败时绝不调用 PeerPacer.Commit：后续重试同一原文必须直接成功。
	failDeliver.Store(true)
	failOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"to":"worker-1","message":"请先核对接口"}`))
	if !failOut.IsError {
		t.Fatal("expected delivery error when DeliverLetter fails")
	}
	if err := pacer.Check(origin.ID, worker.ID, "请先核对接口"); err != nil {
		t.Fatalf("failed delivery must NOT commit dedup/token in PeerPacer: %v", err)
	}

	// 恢复投递后同一原文立即成功，并进入 30s 去重窗口。
	failDeliver.Store(false)
	okOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"to":"worker-1","message":"请先核对接口"}`))
	if okOut.IsError {
		t.Fatalf("retry after failed delivery should succeed, got=%+v", okOut)
	}
	var det SendMessageDetails
	if err := json.Unmarshal(okOut.Details, &det); err != nil || det.LetterID == "" || det.Fate != delivery.LetterQueued {
		t.Fatalf("unexpected SendMessageDetails: det=%+v err=%v", det, err)
	}

	// 30s 内重复发送同一原文被去重拦截。
	dupOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"to":"worker-1","message":"请先核对接口"}`))
	if !dupOut.IsError || !strings.Contains(dupOut.Content, "duplicate") {
		t.Fatalf("duplicate within 30s must be rejected, got=%+v", dupOut)
	}

	// 推进 30s 后允许再次发送。
	now = now.Add(guard.PeerDedupWindow)
	afterDedup := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"to":"worker-1","message":"请先核对接口"}`))
	if afterDedup.IsError {
		t.Fatalf("resend after 30s window should succeed, got=%+v", afterDedup)
	}

	// 超过 20000 字被拒。
	tooLongInput, _ := json.Marshal(map[string]string{
		"to":      "worker-1",
		"message": strings.Repeat("a", guard.PeerMaxChars+1),
	})
	longOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, tooLongInput)
	if !longOut.IsError {
		t.Fatal("message exceeding 20000 chars must be rejected")
	}

	// 5. 对方（worker）回信给 origin 后，origin 发给 worker 的未终结信自动标为 LetterReplied。
	replyOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: worker.ID}, json.RawMessage(`{"to":"s-origin","message":"接口已核对完成"}`))
	if replyOut.IsError {
		t.Fatalf("worker reply should succeed, got=%+v", replyOut)
	}
	rec, ok := ledger.Get(det.LetterID)
	if !ok || rec.Fate != delivery.LetterReplied {
		t.Fatalf("expected original letter marked LetterReplied after peer reply, got=%+v ok=%v", rec, ok)
	}

	// 6. 目标会话处于 stopped 状态时，发信立即返回 held 状态而不丢信。
	hub.SetStopped(sibling.ID, true)
	heldOut := sendTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID}, json.RawMessage(`{"to":"tester","message":"停下后补发的说明"}`))
	if heldOut.IsError {
		t.Fatalf("sending to stopped session should hold without error, got=%+v", heldOut)
	}
	var heldDet SendMessageDetails
	if err := json.Unmarshal(heldOut.Details, &heldDet); err != nil || heldDet.Fate != delivery.LetterHeld {
		t.Fatalf("expected held fate for stopped target, got=%+v err=%v", heldDet, err)
	}

	// 7. 令牌桶耗尽校验（桶容 30）：连续发完剩余令牌后下一封触发 rate limit。
	rateLimited := false
	for i := 0; i < 35; i++ {
		body, _ := json.Marshal(map[string]string{
			"to":      "s-origin",
			"message": fmt.Sprintf("burst message #%d", i),
		})
		res := sendTool.Execute(ctx, &agent.ToolContext{SessionID: sibling.ID}, body)
		if res.IsError && strings.Contains(res.Content, "rate limit") {
			rateLimited = true
			break
		}
	}
	if !rateLimited {
		t.Fatal("expected PeerPacer token bucket to rate-limit burst > 30 messages")
	}
}

func TestServiceConcurrentRaceSafety(t *testing.T) {
	ctx := context.Background()
	ledger := delivery.NewLetterLedger()
	causes := delivery.NewCauseTracker()
	pacer := guard.NewPeerPacer()
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{Ledger: ledger, Window: time.Hour})
	t.Cleanup(hub.Close)

	s1 := session.Summary{ID: "s1", Title: "Alpha", ProjectID: "p1", CreatedAt: 10}
	s2 := session.Summary{ID: "s2", Title: "Beta", ProjectID: "p1", CreatedAt: 20, SpawnedFromMeta: &session.SpawnedFromInfo{SessionID: "s1", Name: "beta"}}
	all := []session.Summary{s1, s2}

	svc := NewService(HostDeps{
		ListSessions: func(context.Context) ([]session.Summary, error) { return all, nil },
		GetRecords: func(context.Context, string) ([]session.Record, error) {
			return []session.Record{{Seq: 0, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "concurrent note"}}}}}, nil
		},
		Hub:    hub,
		Ledger: ledger,
		Causes: causes,
		Pacer:  pacer,
	})
	tools := svc.Tools()
	hook := svc.PromptHook()

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		gid := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 8; i++ {
				_ = tools[0].Execute(ctx, &agent.ToolContext{SessionID: "s1"}, json.RawMessage(`{}`))
				_ = tools[1].Execute(ctx, &agent.ToolContext{SessionID: "s1"}, json.RawMessage(`{"to":"beta"}`))
				body, _ := json.Marshal(map[string]string{
					"to":      "beta",
					"message": fmt.Sprintf("msg-%d-%d", gid, i),
				})
				_ = tools[2].Execute(ctx, &agent.ToolContext{SessionID: "s1"}, body)
				_ = hook.StaticPromptSections(agent.PromptHookContext{SessionID: "s2"})
				_ = hook.DynamicPromptSections(agent.PromptHookContext{SessionID: "s2"})
				MarkLettersReplied(ledger, "s2", "s1", fmt.Sprintf("rep-%d-%d", gid, i))
			}
		}()
	}
	wg.Wait()
}

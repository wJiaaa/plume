// human_request_test.go 回归验证计划审批权限覆写，以及提问/计划/审批卡在流式播尾期间的快收尾交接门控。
package turnhost

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/project"
)

func TestResolvePlanApprovalHandoffEnableAutoEmptyCWDAndProjectLock(t *testing.T) {
	t.Run("empty_cwd_no_panic_and_applies_auto_override", func(t *testing.T) {
		a := &state.App{
			CurrentID: "sess-empty-cwd",
			Prefs:     stateprefs.NewStore(stateprefs.Preferences{PermissionMode: string(agent.PermissionAsk)}),
			Sessions:  []session.Summary{{ID: "sess-empty-cwd", CWD: ""}},
			Views:     map[string]*state.SessionView{"sess-empty-cwd": {Id: "sess-empty-cwd"}},
		}
		respCh := make(chan workflow.HumanResponse, 1)
		a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
			Kind:        statewf.RequestKindPlan,
			Req:         agent.ApprovalRequest{ID: "plan-empty-cwd", SessionID: "sess-empty-cwd"},
			HumanRespCh: respCh,
		})

		ResolvePlanApproval(a, nil, "plan-empty-cwd", statewf.PlanReply{
			Action:     workflow.PlanDecisionApprove,
			Handoff:    true,
			EnableAuto: true,
		})

		select {
		case <-respCh:
		default:
			t.Fatal("ResolvePlanApproval 应将结果写入 HumanRespCh")
		}
		if len(a.Workspace.WorkspaceCache) != 0 {
			t.Fatalf("空 cwd 查询项目配置不得污染 WorkspaceCache，got=%+v", a.Workspace.WorkspaceCache)
		}
		if got := sessionops.ResolveSessionPermission(a, "sess-empty-cwd").Mode; got != agent.PermissionAuto {
			t.Fatalf("空 cwd 会话批准自动执行交接后应升档为 auto，got=%q", got)
		}
	})

	t.Run("project_ask_lock_blocks_auto_override", func(t *testing.T) {
		cwd := t.TempDir()
		a := &state.App{
			CurrentID: "sess-locked",
			Prefs:     stateprefs.NewStore(stateprefs.Preferences{PermissionMode: string(agent.PermissionAsk)}),
			Sessions:  []session.Summary{{ID: "sess-locked", CWD: cwd}},
			Views:     map[string]*state.SessionView{"sess-locked": {Id: "sess-locked"}},
		}
		e := a.WorkspaceCacheEntryFor(cwd)
		e.HasCfg = true
		e.ProjectCfg = project.ProjectConfig{PermissionMode: string(agent.PermissionAsk)}

		respCh := make(chan workflow.HumanResponse, 1)
		a.AgentRuntime.EnqueueApproval(&state.PendingApproval{
			Kind:        statewf.RequestKindPlan,
			Req:         agent.ApprovalRequest{ID: "plan-locked", SessionID: "sess-locked"},
			HumanRespCh: respCh,
		})

		ResolvePlanApproval(a, nil, "plan-locked", statewf.PlanReply{
			Action:     workflow.PlanDecisionApprove,
			Handoff:    true,
			EnableAuto: true,
		})
		<-respCh

		if got := sessionops.ResolveSessionPermission(a, "sess-locked").Mode; got != agent.PermissionAsk {
			t.Fatalf("项目级 ask 锁生效时不得覆写为 auto，got=%q", got)
		}
	})
}

func newMountedPacingReplyForTest(text string) *statetranscript.ChatMessage {
	m := &statetranscript.ChatMessage{
		Id:             2,
		Mine:           false,
		Text:           text,
		Streamed:       true,
		RevealedPrefix: 12,
		Pace:           &anim.StreamPace{},
	}
	m.AcquireLiveRevealMount()
	return m
}

func drainUIUntil(t *testing.T, uiCh <-chan func(), desc string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for !cond() {
		select {
		case fn := <-uiCh:
			fn()
		case <-deadline.C:
			t.Fatalf("等待超时: %s", desc)
		}
	}
}

func drainPendingUI(uiCh <-chan func()) {
	for {
		select {
		case fn := <-uiCh:
			fn()
		default:
			return
		}
	}
}

func TestBuildHumanRequesterAndApproverWaitForMountedReplyReveal(t *testing.T) {
	newEnv := func(sid string, reduceMotion string, mounted bool) (*state.App, *state.SessionView, *statetranscript.ChatMessage, chan func()) {
		uiCh := make(chan func(), 64)
		rt := state.NewRuntime(state.RuntimeOptions{
			DataDir:  t.TempDir(),
			Dispatch: func(fn func()) { uiCh <- fn },
		})
		t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
		prefs := stateprefs.DefaultPreferences()
		prefs.ReduceMotion = reduceMotion
		reply := &statetranscript.ChatMessage{
			Id:             2,
			Mine:           false,
			Text:           strings.Repeat("先说明背景信息，随后再等待用户确认，", 24),
			Streamed:       true,
			RevealedPrefix: 12,
			Pace:           &anim.StreamPace{},
		}
		if mounted {
			reply.AcquireLiveRevealMount()
		}
		view := &state.SessionView{
			Id: sid,
			Messages: []*statetranscript.ChatMessage{
				{Id: 1, Mine: true, Done: true, Text: "请帮我确认"},
				reply,
			},
		}
		a := &state.App{
			RT:        rt,
			CurrentID: sid,
			Prefs:     stateprefs.NewStore(prefs),
			Views:     map[string]*state.SessionView{sid: view},
		}
		return a, view, reply, uiCh
	}

	t.Run("ask_user_waits_for_reveal_then_enqueues_and_resolves", func(t *testing.T) {
		a, _, reply, uiCh := newEnv("sess-ask-reveal", "off", true)
		requester := BuildHumanRequester(a, nil, "sess-ask-reveal")
		payload, _ := json.Marshal(workflow.AskUserInput{
			Questions: []workflow.AskQuestion{{
				Question: "采用哪一种方案？",
				Options:  []workflow.AskOption{{Label: "方案 A"}, {Label: "方案 B"}},
			}},
		})
		type askOut struct {
			resp workflow.HumanResponse
			err  error
		}
		doneCh := make(chan askOut, 1)
		go func() {
			resp, err := requester(context.Background(), workflow.HumanRequest{
				ID:        "ask-reveal-1",
				SessionID: "sess-ask-reveal",
				Kind:      workflow.HumanKindQuestion,
				Title:     "采用哪一种方案？",
				Payload:   payload,
			})
			doneCh <- askOut{resp, err}
		}()

		drainUIUntil(t, uiCh, "等待提问卡触发快收尾", func() bool {
			return reply.RevealGate.FastTail
		})
		drainPendingUI(uiCh)
		if len(a.AgentRuntime.Approvals()) != 0 {
			t.Fatalf("流式正文尚未播完前提问卡不应提前入队，got=%d", len(a.AgentRuntime.Approvals()))
		}
		if reply.Done {
			t.Fatal("等待提问卡播尾期间不应提前将回复置为 Done")
		}

		reply.Pace = nil
		reply.RevealedPrefix = len(reply.Text)
		reply.SetLiveRevealSettled(true, nil)

		drainUIUntil(t, uiCh, "等待播完后提问卡入队", func() bool {
			return len(a.AgentRuntime.Approvals()) == 1
		})
		ResolveAskUser(a, nil, "ask-reveal-1", workflow.AskUserReply{
			Outcome: workflow.AskOutcomeAnswered,
			Answers: []workflow.AskAnswer{{CustomText: "方案 A"}},
		})

		select {
		case out := <-doneCh:
			if out.err != nil {
				t.Fatalf("提问卡应正常返回用户作答，err=%v", out.err)
			}
			var got workflow.AskUserReply
			if err := json.Unmarshal(out.resp.Payload, &got); err != nil || len(got.Answers) != 1 || got.Answers[0].CustomText != "方案 A" {
				t.Fatalf("返回作答不符，got=%+v err=%v", got, err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("等待提问卡响应超时")
		}
	})

	t.Run("submit_plan_waits_for_reveal_before_loading_draft_and_enqueueing", func(t *testing.T) {
		a, _, reply, uiCh := newEnv("sess-plan-reveal", "off", true)
		requester := BuildHumanRequester(a, nil, "sess-plan-reveal")
		payload, _ := json.Marshal(statewf.PlanPayload{
			Title: "重构方案",
			Goal:  "对齐门控",
			Plan:  "## 步骤\n1. 对齐门控",
			Steps: []workflow.PlanStep{{ID: "step-1", Title: "对齐门控"}},
		})
		doneCh := make(chan error, 1)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			_, err := requester(ctx, workflow.HumanRequest{
				ID:        "plan-reveal-1",
				SessionID: "sess-plan-reveal",
				Kind:      workflow.HumanKindPlan,
				Title:     "重构方案",
				Payload:   payload,
			})
			doneCh <- err
		}()

		drainUIUntil(t, uiCh, "等待计划卡触发快收尾", func() bool {
			return reply.RevealGate.FastTail
		})
		drainPendingUI(uiCh)
		if len(a.AgentRuntime.Approvals()) != 0 {
			t.Fatalf("流式正文尚未播完前计划审批卡不应提前入队，got=%d", len(a.AgentRuntime.Approvals()))
		}
		if a.AgentRuntime.Workflow.Plans != nil && a.AgentRuntime.Workflow.Plans.Get("sess-plan-reveal") != nil {
			t.Fatal("流式正文尚未播完前不应提前载入计划草案")
		}

		reply.Pace = nil
		reply.RevealedPrefix = len(reply.Text)
		reply.SetLiveRevealSettled(true, nil)

		drainUIUntil(t, uiCh, "等待播完后计划卡入队", func() bool {
			return len(a.AgentRuntime.Approvals()) == 1 && a.AgentRuntime.Workflow.Plans.Get("sess-plan-reveal") != nil
		})
		cancel()
		drainUIUntil(t, uiCh, "等待取消后清理计划卡", func() bool {
			return len(a.AgentRuntime.Approvals()) == 0
		})
		select {
		case err := <-doneCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("取消后应返回 context.Canceled，got=%v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("等待计划卡退出超时")
		}
	})

	t.Run("approval_card_waits_for_reveal_and_cancels_cleanly", func(t *testing.T) {
		a, view, reply, uiCh := newEnv("sess-apr-reveal", "off", true)
		approver := BuildApprover(CallbackDeps{
			App:             a,
			View:            view,
			SessionID:       "sess-apr-reveal",
			ApprovalTimeout: 5 * time.Second,
			Update:          a.RT.Dispatch,
			UpdateAndNotify: a.RT.Dispatch,
		})
		type aprOut struct {
			dec agent.ApprovalDecision
			err error
		}
		doneCh := make(chan aprOut, 1)
		go func() {
			dec, err := approver(context.Background(), agent.ApprovalRequest{
				ID:        "apr-reveal-1",
				SessionID: "sess-apr-reveal",
				ToolName:  "bash",
				Title:     "执行命令",
			})
			doneCh <- aprOut{dec, err}
		}()

		drainUIUntil(t, uiCh, "等待审批卡触发快收尾", func() bool {
			return reply.RevealGate.FastTail
		})
		drainPendingUI(uiCh)
		if len(a.AgentRuntime.Approvals()) != 0 {
			t.Fatalf("流式正文尚未播完前审批卡不应提前入队，got=%d", len(a.AgentRuntime.Approvals()))
		}

		reply.Pace = nil
		reply.RevealedPrefix = len(reply.Text)
		reply.SetLiveRevealSettled(true, nil)

		drainUIUntil(t, uiCh, "等待播完后审批卡入队", func() bool {
			return len(a.AgentRuntime.Approvals()) == 1
		})
		a.AgentRuntime.Approvals()[0].RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}

		select {
		case out := <-doneCh:
			if out.err != nil || out.dec.Verdict != agent.VerdictAllowOnce {
				t.Fatalf("播完后审批卡应正常返回放行结果，got dec=%+v err=%v", out.dec, out.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("等待审批卡响应超时")
		}

		// 等待播尾期间上下文取消不得遗留幽灵审批卡。
		reply2 := newMountedPacingReplyForTest(strings.Repeat("第二段说明，", 24))
		view.Messages = append(view.Messages, reply2)
		a.AgentRuntime.ClearApprovals()
		ctx, cancel := context.WithCancel(context.Background())
		cancelOut := make(chan aprOut, 1)
		go func() {
			dec, err := approver(ctx, agent.ApprovalRequest{
				ID:        "apr-reveal-cancel",
				SessionID: "sess-apr-reveal",
				ToolName:  "bash",
			})
			cancelOut <- aprOut{dec, err}
		}()
		drainUIUntil(t, uiCh, "等待第二段进入播尾等待", func() bool {
			return reply2.RevealGate.FastTail
		})
		cancel()
		select {
		case out := <-cancelOut:
			if out.dec.Verdict != agent.VerdictDeny || !errors.Is(out.err, context.Canceled) {
				t.Fatalf("等待播尾期间取消审批应返回 VerdictDeny+Canceled，got dec=%+v err=%v", out.dec, out.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("取消审批等待超时")
		}
		drainPendingUI(uiCh)
		if len(a.AgentRuntime.Approvals()) != 0 {
			t.Fatalf("等待播尾期间取消绝不可弹出幽灵审批卡，got=%d", len(a.AgentRuntime.Approvals()))
		}
	})

	t.Run("cancel_unmount_background_and_reduced_motion_never_stall", func(t *testing.T) {
		// 1. 提问等待期间取消上下文直接退出且不留幽灵卡。
		aCancel, _, replyCancel, uiCancel := newEnv("sess-ask-cancel", "off", true)
		reqCancel := BuildHumanRequester(aCancel, nil, "sess-ask-cancel")
		ctx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := reqCancel(ctx, workflow.HumanRequest{
				ID:        "ask-cancel-1",
				SessionID: "sess-ask-cancel",
				Kind:      workflow.HumanKindQuestion,
				Title:     "取消测试",
			})
			errCh <- err
		}()
		drainUIUntil(t, uiCancel, "等待取消用例触发快收尾", func() bool {
			return replyCancel.RevealGate.FastTail
		})
		cancel()
		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("等待播尾期间取消提问应返回 context.Canceled，got=%v", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("取消提问等待超时")
		}
		drainPendingUI(uiCancel)
		if len(aCancel.AgentRuntime.Approvals()) != 0 {
			t.Fatalf("取消后不应残留提问卡，got=%d", len(aCancel.AgentRuntime.Approvals()))
		}

		// 2. 切走会话卸载（ReleaseLiveRevealMount）立即释放，卡片正常入队。
		aUnmount, _, replyUnmount, uiUnmount := newEnv("sess-ask-unmount", "off", true)
		reqUnmount := BuildHumanRequester(aUnmount, nil, "sess-ask-unmount")
		uCtx, uCancel := context.WithCancel(context.Background())
		defer uCancel()
		go func() {
			_, _ = reqUnmount(uCtx, workflow.HumanRequest{
				ID:        "ask-unmount-1",
				SessionID: "sess-ask-unmount",
				Kind:      workflow.HumanKindQuestion,
				Title:     "卸载测试",
			})
		}()
		drainUIUntil(t, uiUnmount, "等待卸载用例触发快收尾", func() bool {
			return replyUnmount.RevealGate.FastTail
		})
		replyUnmount.ReleaseLiveRevealMount(nil)
		drainUIUntil(t, uiUnmount, "卸载后提问卡应立即入队", func() bool {
			return len(aUnmount.AgentRuntime.Approvals()) == 1
		})
		uCancel()

		// 3. 后台未挂载与开启减少动效均零等待直接入队。
		for _, tc := range []struct {
			name    string
			reduce  string
			mounted bool
		}{
			{name: "background_unmounted", reduce: "off", mounted: false},
			{name: "reduced_motion", reduce: "on", mounted: true},
		} {
			aFast, _, replyFast, uiFast := newEnv("sess-"+tc.name, tc.reduce, tc.mounted)
			reqFast := BuildHumanRequester(aFast, nil, "sess-"+tc.name)
			fCtx, fCancel := context.WithCancel(context.Background())
			go func() {
				_, _ = reqFast(fCtx, workflow.HumanRequest{
					ID:        "ask-" + tc.name,
					SessionID: "sess-" + tc.name,
					Kind:      workflow.HumanKindQuestion,
					Title:     tc.name,
				})
			}()
			drainUIUntil(t, uiFast, tc.name+" 应直接入队", func() bool {
				return len(aFast.AgentRuntime.Approvals()) == 1
			})
			if replyFast.RevealGate.FastTail {
				fCancel()
				t.Fatalf("%s 不应触发快收尾等待", tc.name)
			}
			fCancel()
		}

		// 4. 兜底超时保护：即使前台帧循环暂停未触发 settle，超时后也必须放行弹卡防卡死。
		prevMaxWait := RevealHandoffMaxWait
		RevealHandoffMaxWait = 30 * time.Millisecond
		t.Cleanup(func() { RevealHandoffMaxWait = prevMaxWait })
		aTimeout, _, replyTimeout, uiTimeout := newEnv("sess-ask-fallback-timeout", "off", true)
		reqTimeout := BuildHumanRequester(aTimeout, nil, "sess-ask-fallback-timeout")
		tCtx, tCancel := context.WithCancel(context.Background())
		defer tCancel()
		go func() {
			_, _ = reqTimeout(tCtx, workflow.HumanRequest{
				ID:        "ask-fallback-timeout",
				SessionID: "sess-ask-fallback-timeout",
				Kind:      workflow.HumanKindQuestion,
				Title:     "兜底超时测试",
			})
		}()
		drainUIUntil(t, uiTimeout, "等待兜底超时后提问卡自动入队", func() bool {
			return len(aTimeout.AgentRuntime.Approvals()) == 1
		})
		if !replyTimeout.RevealGate.FastTail {
			t.Fatal("兜底超时路径前应已触发快收尾")
		}
		tCancel()
	})

	t.Run("mcp_elicitation_waits_for_reveal_before_enqueueing", func(t *testing.T) {
		a, _, reply, uiCh := newEnv("sess-elicit-reveal", "off", true)
		type elicitOut struct {
			ans mcp.ElicitAnswer
			err error
		}
		doneCh := make(chan elicitOut, 1)
		go func() {
			ans, err := handleMCPElicitation(a, context.Background(), mcp.ElicitContext{
				ServerID:   "srv-reveal",
				ServerName: "Reveal Server",
				SessionID:  "sess-elicit-reveal",
				Request: content.FormRequest{
					Message: "请输入部署环境",
					Fields:  []content.FormField{{Name: "env", Label: "环境", Type: "string", Required: true}},
				},
			})
			doneCh <- elicitOut{ans, err}
		}()

		drainUIUntil(t, uiCh, "等待 MCP 表单卡触发快收尾", func() bool {
			return reply.RevealGate.FastTail
		})
		drainPendingUI(uiCh)
		if len(a.AgentRuntime.Approvals()) != 0 {
			t.Fatal("流式正文尚未播完前 MCP Elicitation 表单卡不应提前弹出")
		}

		reply.Pace = nil
		reply.RevealedPrefix = len(reply.Text)
		reply.SetLiveRevealSettled(true, nil)

		drainUIUntil(t, uiCh, "等待播完后 MCP 表单卡入队", func() bool {
			approvals := a.AgentRuntime.Approvals()
			return len(approvals) == 1 &&
				approvals[0].Kind == statewf.RequestKindElicitation &&
				approvals[0].Elicit != nil &&
				approvals[0].Elicit.Req.ServerID == "srv-reveal"
		})
		pa := a.AgentRuntime.Approvals()[0]
		pa.Elicit.SetTextDraft("env", "staging")
		ans, ok := pa.Elicit.TryAccept()
		if !ok {
			t.Fatal("MCP 表单卡 TryAccept 失败")
		}
		if err := ResolveElicitation(a, nil, pa.Req.ID, ans); err != nil {
			t.Fatalf("ResolveElicitation 失败: %v", err)
		}

		select {
		case out := <-doneCh:
			if out.err != nil || out.ans.Action != mcp.ElicitAccept || out.ans.Content["env"] != "staging" {
				t.Fatalf("MCP 表单卡播完后应正常接收提交结果，got=%+v err=%v", out.ans, out.err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("等待 MCP 表单卡响应超时")
		}
	})
}

func TestAskUserUnifiedTimeoutAutoExpires(t *testing.T) {
	prevTimeout := AskUserTimeout
	AskUserTimeout = 30 * time.Millisecond
	t.Cleanup(func() {
		AskUserTimeout = prevTimeout
	})

	newAskApp := func(sid string, mode approval.PermissionMode, notified *atomic.Int32) (*state.App, chan func()) {
		uiCh := make(chan func(), 32)
		rt := state.NewRuntime(state.RuntimeOptions{
			DataDir:  t.TempDir(),
			Dispatch: func(fn func()) { uiCh <- fn },
		})
		t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
		a := &state.App{
			RT:        rt,
			CurrentID: sid,
			Prefs:     stateprefs.NewStore(stateprefs.Preferences{PermissionMode: string(mode)}),
			Views:     map[string]*state.SessionView{sid: {Id: sid}},
		}
		a.Host.NotifyDesktop = func(_, _, _ string) {
			if notified != nil {
				notified.Add(1)
			}
		}
		return a, uiCh
	}

	// 全档位（ask/auto/bypass）ask_user 卡片均使用统一 5 分钟有界倒计时，超时后自动移除卡片并返回 Expired=true。
	for _, mode := range []approval.PermissionMode{approval.PermissionAsk, approval.PermissionAuto, approval.PermissionBypass} {
		t.Run("mode_"+string(mode)+"_auto_expires", func(t *testing.T) {
			var notified atomic.Int32
			sid := "sess-ask-" + string(mode)
			a, uiCh := newAskApp(sid, mode, &notified)
			req := BuildHumanRequester(a, nil, sid)
			payload, _ := json.Marshal(workflow.AskUserInput{
				Questions: []workflow.AskQuestion{{Question: "确认默认？", Kind: workflow.AskKindText}},
			})
			resCh := make(chan workflow.HumanResponse, 1)
			go func() {
				resp, _ := req(context.Background(), workflow.HumanRequest{
					ID: "q-" + string(mode), SessionID: sid, Kind: workflow.HumanKindQuestion, Title: "确认默认？", Payload: payload,
				})
				resCh <- resp
			}()

			drainUIUntil(t, uiCh, "提问卡入队", func() bool { return len(a.AgentRuntime.Approvals()) == 1 })
			if a.AgentRuntime.Approvals()[0].ExpiresAt.IsZero() {
				t.Fatalf("%s 提问卡必须带非零超时截止时间", mode)
			}
			select {
			case resp := <-resCh:
				if !resp.Expired {
					t.Fatalf("%s 超时后应返回 Expired=true，got=%+v", mode, resp)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("%s 等待超时返回失败", mode)
			}
			drainUIUntil(t, uiCh, "超时后移除提问卡", func() bool { return len(a.AgentRuntime.Approvals()) == 0 })
			if got := notified.Load(); got != 1 {
				t.Fatalf("%s 提问卡应仅发 1 次入队通知，got=%d", mode, got)
			}
		})
	}
}

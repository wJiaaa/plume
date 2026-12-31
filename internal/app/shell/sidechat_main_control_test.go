// sidechat_main_control_test.go 在真实壳层中验证侧聊对主会话的两条边界：等用户批准时不能替用户停掉主会话；
// 主会话计划模式下，侧聊能用的工具和主会话完全一致。
package shell

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/shell/turnctl/collab/sidechat"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func seedSideChat(t *testing.T, h *harness, parentID string) session.Summary {
	t.Helper()
	side, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		ParentID: parentID, Owner: sidechat.ModuleID, Title: "侧聊",
	})
	if err != nil {
		t.Fatal(err)
	}
	reloadHarnessSessions(t, h)
	return side
}

// seedRunningSubagent 给主会话挂一个正在跑的本地子智能体，返回它有没有被停掉。
func seedRunningSubagent(t *testing.T, h *harness, parentID string) (stopped func() bool) {
	t.Helper()
	ctx := context.Background()
	child, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parentID, Owner: "plume.subagents", Title: "子智能体"})
	if err != nil {
		t.Fatal(err)
	}
	reloadHarnessSessions(t, h)
	canceled := false
	attachTestSessionView(&h.app.App, child.ID, &state.SessionView{Id: child.ID, Cancel: func() { canceled = true }})
	if _, _, err := h.app.nativeCollab.RegisterTask(ctx, "plume.subagents", delivery.TaskRecord{
		ID: "task-running", ParentSessionID: parentID, ChildSessionID: child.ID,
		Owner: "plume.subagents", Origin: delivery.TaskOriginLocal, State: delivery.TaskRunning,
	}); err != nil {
		t.Fatal(err)
	}
	return func() bool { return canceled }
}

func pauseMainFromSideChat(t *testing.T, h *harness, sideID string) agent.ToolOutput {
	t.Helper()
	tool, ok := h.app.RT.Agent.Registry().Lookup(sidechat.ToolControlMain)
	if !ok {
		t.Fatal("侧聊的主会话控制工具没有注册")
	}
	var out agent.ToolOutput
	h.runOffUI(func() {
		out = tool.Execute(context.Background(), &agent.ToolContext{SessionID: sideID}, json.RawMessage(`{"action":"pause"}`))
	})
	return out
}

// TestSideChatCannotPauseMainWhileApprovalPending 主会话的批准卡还没答时，侧聊暂停被拒：卡片还在、子智能体没停；
// 答完之后再跑一轮，侧聊照常能暂停，并连带停掉子智能体。
func TestSideChatCannotPauseMainWhileApprovalPending(t *testing.T) {
	c := openModeChat(t, agent.PermissionAsk)
	h := c.h
	side := seedSideChat(t, h, c.sid)
	subagentStopped := seedRunningSubagent(t, h, c.sid)
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model {
		return &approvalTestModel{command: "echo hi && touch x", reply: ranReply}
	}
	h.app.turns.StartTurn(h.app.Views[c.sid], "跑一下", nil, false, h.app.Models()[0])
	h.applyUntil("主会话弹出批准卡", func() bool {
		h.tester.Frame()
		return len(h.app.AgentRuntime.Approvals()) == 1
	})
	reqID := h.app.AgentRuntime.Approvals()[0].Req.ID

	out := pauseMainFromSideChat(t, h, side.ID)
	if !out.IsError || !strings.Contains(out.Content, "waiting for human approval") {
		t.Fatalf("等批准时侧聊暂停应被拒绝：%+v", out)
	}
	if approvals := h.app.AgentRuntime.Approvals(); len(approvals) != 1 || approvals[0].Req.ID != reqID {
		t.Fatalf("被拒后批准卡应还在：%+v", approvals)
	}
	if !h.app.IsRunning(c.sid) || subagentStopped() {
		t.Fatalf("被拒后主会话和子智能体都不应停下：main=%v subagentStopped=%v", h.app.IsRunning(c.sid), subagentStopped())
	}

	chattools.ResolveApproval(&h.app.App, reqID, agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman})
	h.applyUntil("拒批后这一轮收尾", func() bool {
		h.tester.Frame()
		return !h.app.IsRunning(c.sid)
	})
	model := &gatedCommandModel{started: make(chan struct{}), release: make(chan struct{})}
	h.app.NewProviderModel = func(pane.ComposerModel) agent.Model { return model }
	h.app.turns.StartTurn(h.app.Views[c.sid], "再跑一下", nil, false, h.app.Models()[0])
	h.applyUntil("下一轮已经在跑", func() bool {
		select {
		case <-model.started:
			return true
		default:
			return false
		}
	})
	if out := pauseMainFromSideChat(t, h, side.ID); out.IsError {
		t.Fatalf("没有待批准卡时侧聊应能照常暂停：%+v", out)
	}
	h.applyUntil("主会话停下", func() bool { return !h.app.IsRunning(c.sid) })
	if !subagentStopped() {
		t.Fatal("暂停主会话应连带停掉它的子智能体")
	}
}

// TestSideChatReadOnlyMatchesMainPlanMode 主会话开着计划模式时，逐个对比全部内置工具：
// 主会话能用的侧聊就能用，主会话不能用的侧聊也不能用。
func TestSideChatReadOnlyMatchesMainPlanMode(t *testing.T) {
	h := newHarness(t)
	main := seedTestSession(t, h, "主会话", nil)
	side := seedSideChat(t, h, main.ID)
	turnhost.SetSessionPlanMode(&h.app.App, main.ID, true)
	h.app.RT.WaitTurns()

	reg := h.app.RT.Agent.Registry()
	var hook agent.Hook
	for _, hk := range reg.Hooks() {
		if hk.PluginID == sidechat.ModuleID && hk.BeforeTool != nil {
			hook = hk
		}
	}
	if hook.BeforeTool == nil {
		t.Fatal("没找到侧聊的工具前置钩子")
	}
	inputs := map[string][]string{
		"bash":                   {`{"command":"git status"}`, `{"command":"rm -rf tmp"}`},
		sidechat.ToolControlMain: {`{"action":"status"}`, `{"action":"pause"}`, `{"action":"clear_queue"}`},
		sidechat.ToolDispatchTask: {
			`{"title":"a","instruction":"b"}`, `{"title":"a","instruction":"b","direct":true}`,
		},
	}
	allowed := 0
	defs := reg.Definitions()
	for _, def := range defs {
		tool, ok := reg.Lookup(def.Name)
		if !ok {
			t.Fatalf("工具 %s 注册后查不到", def.Name)
		}
		cases := inputs[def.Name]
		if len(cases) == 0 {
			cases = []string{`{}`}
		}
		for _, in := range cases {
			raw := json.RawMessage(in)
			want := agent.IsAllowedInPlanReadOnly(def.Name, tool, raw)
			tc := &agent.ToolContext{SessionID: side.ID}
			blocked := hook.BeforeTool(context.Background(), tc, llm.Content{Name: def.Name, Input: raw})
			if got := blocked == nil; got != want {
				t.Errorf("%s %s：主会话计划模式放行=%v，侧聊放行=%v", def.Name, in, want, got)
			}
			if !tc.EffectiveReadOnly {
				t.Errorf("%s：侧聊应同步成只读", def.Name)
			}
			if want {
				allowed++
			}
		}
	}
	// 防止注册表意外变空或统一判断全放行，让逐个对比失去意义。
	if len(defs) < 40 || allowed == 0 || allowed >= len(defs) {
		t.Fatalf("对比样本不对：内置工具 %d 个，放行 %d 个", len(defs), allowed)
	}
	for _, name := range []string{"web_fetch", "recall", "read_session", "ask_user"} {
		if _, ok := reg.Lookup(name); !ok {
			t.Errorf("对比样本里应包含 %s", name)
		}
	}
}

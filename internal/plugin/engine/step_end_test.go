// step_end_test.go 用假引擎验证外部引擎写完后的检查与续画：画不出来的界面在同一回合里重写，次数有上限，且不留下多余的用户消息。
package engine

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/ui/engines/nativeui"
)

const (
	brokenLoopUI = "先看图。\n\n```ui\n<Figure label=\"曲线\" x={[-1,1]} y={[-1,1]}>\n<Each items={range(0,499)} as=\"i\"><Each items={range(0,20)} as=\"j\"><Point at={[0,0]}/></Each></Each>\n</Figure>\n```"
	goodCurveUI  = "```ui\n<Figure label=\"曲线\" x={[-1,1]} y={[-1,1]}><Curve fn=\"sin(x)\" color=\"blue\"/></Figure>\n```"
)

type redrawRun struct {
	reqs    []pluginapi.EngineTurnRequest
	bubbles int
	result  agent.TurnResult
	err     error
	msgs    []string
	users   int
}

// runRedraw 依次用 replies 回答每一轮；用完后重复最后一条。
func runRedraw(t *testing.T, enabled bool, planMode bool, replies ...pluginapi.EngineTurnResult) redrawRun {
	t.Helper()
	ctx := context.Background()
	st := openTestStore(t)
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reg := agent.NewRegistry()
	reg.RegisterHook(agent.NewNativeUIHook(agent.NewNativeUIDiagnostics(), func() bool { return enabled },
		func(_, reply string) []string { return nativeui.ReplyProblems(reply) }))
	kernel := agent.NewKernel(st, reg)

	var (
		out redrawRun
		mu  sync.Mutex
	)
	runner := newTestRunner()
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		mu.Lock()
		defer mu.Unlock()
		out.reqs = append(out.reqs, req)
		res := replies[min(len(out.reqs), len(replies))-1]
		if planMode && len(out.reqs) == 1 {
			runner.mu.Lock()
			tc := runner.boundTC[req.TurnID]
			runner.mu.Unlock()
			tc.OnPlanApproved(false)
		}
		if res.StopReason == "error" {
			return res, errors.New("engine failed")
		}
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: res.Text})
		return pluginapi.EngineTurnResult{StopReason: res.StopReason}, nil
	}
	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner: runner, AgentID: "eng-a", Model: ModelSpec{ProviderID: "eng-a", ModelID: "m1"}, Deps: Deps{Store: st},
	})
	out.result, out.err = eng.RunTurn(ctx, kernel, agent.TurnRequest{
		SessionID: sum.ID, Text: "做一个可视化给我看看", Scope: workspace.Scope{CWD: t.TempDir()}, Permission: agent.PermissionAsk,
		Prompt: agent.PromptConfig{ReadOnly: planMode},
	}, agent.TurnCallbacks{OnStepStart: func(int, int) { out.bubbles++ }})
	msgs, err := st.Messages(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.Role == "user" {
			out.users++
			continue
		}
		out.msgs = append(out.msgs, m.Text())
	}
	return out
}

func done(text string) pluginapi.EngineTurnResult {
	return pluginapi.EngineTurnResult{Text: text, StopReason: "done"}
}

func TestExternalEngineRedrawsBrokenBlockInSameTurn(t *testing.T) {
	got := runRedraw(t, true, false, done(brokenLoopUI), done(goodCurveUI))
	if got.err != nil || len(got.reqs) != 2 {
		t.Fatalf("画不出来应自动重画一次：轮数=%d err=%v", len(got.reqs), got.err)
	}
	redo := got.reqs[1]
	if !redo.Continue || redo.TurnID == got.reqs[0].TurnID || redo.PermissionMode != got.reqs[0].PermissionMode {
		t.Fatalf("重画应是同一回合的续跑且权限不变：%+v", redo)
	}
	if !strings.Contains(redo.Text, "limit_nodes") || !strings.Contains(redo.Text, "corrected ```ui block") || redo.DisplayText != "" {
		t.Fatalf("重画要告诉引擎错在哪、只重写那一块：%q", redo.Text)
	}
	if got.users != 1 {
		t.Fatalf("重画不应多出用户消息，实际=%d", got.users)
	}
	if len(got.msgs) != 2 || !strings.Contains(got.msgs[1], "<Curve") || got.bubbles != 1 {
		t.Fatalf("重写稿应另存成一条回复：条数=%d 新气泡=%d", len(got.msgs), got.bubbles)
	}
	if got.result.Stop.Reason != session.StopReasonDone || !strings.Contains(got.result.Reply.Text(), "<Curve") {
		t.Fatalf("回合应以重写稿正常结束：%+v", got.result.Stop)
	}
}

func TestExternalEngineRedrawLimits(t *testing.T) {
	for _, tc := range []struct {
		name    string
		off     bool
		plan    bool
		replies []pluginapi.EngineTurnResult
		rounds  int
	}{
		{"一次就画对", false, false, []pluginapi.EngineTurnResult{done(goodCurveUI)}, 1},
		{"没有界面", false, false, []pluginapi.EngineTurnResult{done("只是文字")}, 1},
		{"总也画不对时最多重画两次", false, false, []pluginapi.EngineTurnResult{done(brokenLoopUI)}, 3},
		{"关掉智能界面后不检查", true, false, []pluginapi.EngineTurnResult{done(brokenLoopUI)}, 1},
		{"计划获批后的续跑里画错也能重画", false, true, []pluginapi.EngineTurnResult{done("计划好了"), done(brokenLoopUI), done(goodCurveUI)}, 3},
		{"用户停下后不再重画", false, false, []pluginapi.EngineTurnResult{{Text: brokenLoopUI, StopReason: "aborted"}}, 1},
		{"出错后不再重画", false, false, []pluginapi.EngineTurnResult{{StopReason: "error"}}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runRedraw(t, !tc.off, tc.plan, tc.replies...)
			if len(got.reqs) != tc.rounds {
				t.Fatalf("轮数=%d，应为 %d", len(got.reqs), tc.rounds)
			}
			if got.users != 1 {
				t.Fatalf("用户消息应只有一条，实际=%d", got.users)
			}
		})
	}
}

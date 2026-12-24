// delta_delivery_test.go 验证侧聊主会话增量水位与父会话取消通知必须采用两阶段送达确认，
// 避免在 model.context 内提前消费导致轮中快路径丢弃或未受理请求永久吞掉更新。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestSidechatDeltaWatermarkWaitsForDeliveryConfirmation(t *testing.T) {
	t.Parallel()

	env := newSideChatTestEnv()
	seedParentAndSideSessions(env)
	env.messages["parent-1"] = []chatMessage{
		{Role: "user", TextField: "initial main message"},
	}

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv, env.harnessOpts()...)

	// 第 1 次拦截（模拟首步）：返回首条增量。
	firstIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("initial model.context intercept failed: %v", err)
	}
	if !strings.Contains(string(firstIC.Patch), "initial main message") {
		t.Fatalf("first intercept should include initial main message, got %s", string(firstIC.Patch))
	}

	// 在工具循环期间，主会话产生关键新进展。
	env.mu.Lock()
	env.messages["parent-1"] = append(env.messages["parent-1"], chatMessage{
		Role:      "user",
		TextField: "CRITICAL_MAIN_CHAT_DELTA",
	})
	env.mu.Unlock()

	// 第 2 次拦截（模拟多步工具循环的轮中步或将被重试/丢弃的请求）：
	// 在没有收到宿主送达确认（accepted）前，仅构造补丁绝不能提前推进已读水位。
	midIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("mid-turn model.context intercept failed: %v", err)
	}
	if !strings.Contains(string(midIC.Patch), "CRITICAL_MAIN_CHAT_DELTA") {
		t.Fatalf("mid-turn intercept expected CRITICAL_MAIN_CHAT_DELTA, got %s", string(midIC.Patch))
	}

	// 因为前一步的段补丁在轮中快路径被丢弃（或请求未获模型受理），未触发任何送达确认；
	// 下一次模型请求必须仍然能拿到 CRITICAL_MAIN_CHAT_DELTA，而不是被提前推进的水位永久吞掉。
	retryIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "side-1",
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("next turn model.context intercept failed: %v", err)
	}
	if !strings.Contains(string(retryIC.Patch), "CRITICAL_MAIN_CHAT_DELTA") {
		t.Fatalf("unconfirmed main-chat delta was permanently lost due to premature watermark advance: got patch=%s", string(retryIC.Patch))
	}
}

func TestSidechatCancelNoticeWaitsForDeliveryConfirmation(t *testing.T) {
	t.Parallel()

	env := newSideChatTestEnv()
	seedParentAndSideSessions(env)

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv, env.harnessOpts()...)

	// 侧聊通过 control_main(action=pause, discardPlan=true) 登记父会话取消通知。
	rawIn, _ := json.Marshal(map[string]any{
		"action":      "pause",
		"discardPlan": true,
	})
	out, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		Tool:      ToolControlMain,
		SessionID: "side-1",
		Input:     rawIn,
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("control_main pause(discardPlan=true) failed: out=%+v err=%v", out, err)
	}

	// 第一次父会话 model.context 拦截（例如轮中快路径丢弃或发送失败重试前）收到取消说明。
	firstParentIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "parent-1",
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("first parent model.context intercept failed: %v", err)
	}
	if !strings.Contains(string(firstParentIC.Patch), sectionCancelNoticeID) {
		t.Fatalf("first parent intercept expected cancel notice section, got %s", string(firstParentIC.Patch))
	}

	// 在尚未确认送达前再次拦截，取消说明必须仍被保留而不能提前删除。
	secondParentIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "parent-1",
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("second parent model.context intercept failed: %v", err)
	}
	if !strings.Contains(string(secondParentIC.Patch), sectionCancelNoticeID) {
		t.Fatalf("unconfirmed parent cancel notice was prematurely deleted on first model.context intercept: got patch=%s", string(secondParentIC.Patch))
	}
}

func TestSidechatTwoPhaseDeliveryCommitAndDiscardLifecycle(t *testing.T) {
	t.Parallel()

	env := newSideChatTestEnv()
	seedParentAndSideSessions(env)
	env.messages["parent-1"] = []chatMessage{
		{Seq: 1, Role: "user", TextField: "DELTA_ONE"},
	}

	srv, _ := NewServer(pluginapi.Identity{})
	h := plugintest.New(t, srv, env.harnessOpts()...)

	// 1. model.context 暂存水位，turn.finished(failed) 必须丢弃暂存并保留原水位供下轮重试。
	ic1, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || !strings.Contains(string(ic1.Patch), "DELTA_ONE") {
		t.Fatalf("expected DELTA_ONE on first intercept, got patch=%s err=%v", string(ic1.Patch), err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, EventID: "ev-fail-1", SessionID: "side-1", TurnID: "t-1", Outcome: pluginapi.OutcomeFailed,
	}); err != nil {
		t.Fatalf("emit failed turn.finished: %v", err)
	}
	icRetry, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || !strings.Contains(string(icRetry.Patch), "DELTA_ONE") {
		t.Fatalf("failed turn must discard pending mark and retain DELTA_ONE, got patch=%s err=%v", string(icRetry.Patch), err)
	}

	// 2. step.end(after) 确认送达后，水位落盘且下次无新消息不再重复注入 DELTA_ONE。
	if _, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptStepEnd, Phase: pluginapi.PhaseAfter, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("step.end commit failed: %v", err)
	}
	if _, hasMarks := h.StoreValue(kvKeyMarks); !hasMarks {
		t.Fatal("expected marks persisted to KV after step.end confirmation")
	}
	icAfterCommit, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || strings.Contains(string(icAfterCommit.Patch), "DELTA_ONE") {
		t.Fatalf("confirmed delta must not be re-injected, got patch=%s err=%v", string(icAfterCommit.Patch), err)
	}

	// 3. 外部 CLI 无 step.end 路径：turn.finished(completed) 作为兜底确认提交新增量与父会话取消通知。
	env.mu.Lock()
	env.messages["parent-1"] = append(env.messages["parent-1"], chatMessage{Seq: 2, Role: "user", TextField: "DELTA_TWO"})
	env.mu.Unlock()

	ic2, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || !strings.Contains(string(ic2.Patch), "DELTA_TWO") {
		t.Fatalf("expected DELTA_TWO before completed turn commit, got patch=%s err=%v", string(ic2.Patch), err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name: pluginapi.EventTurnFinished, EventID: "ev-ok-2", SessionID: "side-1", TurnID: "t-2", Outcome: pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("emit completed turn.finished: %v", err)
	}
	ic3, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "side-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || strings.Contains(string(ic3.Patch), "DELTA_TWO") {
		t.Fatalf("turn.finished(completed) must commit pending mark so DELTA_TWO is not duplicated, got patch=%s err=%v", string(ic3.Patch), err)
	}

	// 4. 在途期间新写入的 parentCancelNotes 世代号更大，提交旧世代绝不误删新取消说明。
	rawPause, _ := json.Marshal(map[string]any{"action": "pause", "discardPlan": true})
	if out, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		Tool: ToolControlMain, SessionID: "side-1", Input: rawPause,
	}); err != nil || out.Result.IsError {
		t.Fatalf("first control_main pause failed: out=%+v err=%v", out, err)
	}
	if _, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "parent-1", Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("parent model.context #1 failed: %v", err)
	}
	if out, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		Tool: ToolControlMain, SessionID: "side-1", Input: rawPause,
	}); err != nil || out.Result.IsError {
		t.Fatalf("second control_main pause failed: out=%+v err=%v", out, err)
	}
	if _, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptStepEnd, Phase: pluginapi.PhaseAfter, SessionID: "parent-1", Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("parent step.end #1 failed: %v", err)
	}
	parentNextIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "parent-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || !strings.Contains(string(parentNextIC.Patch), sectionCancelNoticeID) {
		t.Fatalf("committing older cancel note gen must preserve newer cancel note, got patch=%s err=%v", string(parentNextIC.Patch), err)
	}
	if _, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptStepEnd, Phase: pluginapi.PhaseAfter, SessionID: "parent-1", Payload: json.RawMessage(`{}`),
	}); err != nil {
		t.Fatalf("parent step.end #2 failed: %v", err)
	}
	parentDoneIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook: pluginapi.InterceptModelContext, Phase: pluginapi.PhaseBefore, SessionID: "parent-1", Payload: json.RawMessage(`{}`),
	})
	if err != nil || strings.Contains(string(parentDoneIC.Patch), sectionCancelNoticeID) {
		t.Fatalf("confirmed cancel note must be cleared after matching step.end, got patch=%s err=%v", string(parentDoneIC.Patch), err)
	}
}

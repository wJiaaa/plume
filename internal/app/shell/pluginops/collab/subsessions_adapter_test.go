// subsessions_adapter_test.go 验证 capextSubsessionAdapter.Report 与 Wait 将 SessionReportSnapshot
// 序列化写入 pluginapi 协议字段 out.Report / out.Result，并保持缺会话错误码映射。
package collab

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext"
)

func TestCapextSubsessionAdapterWaitAndReportMarshalSessionSnapshot(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)
	svc := turncollab.New(turncollab.Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)
	host := New(Deps{Service: svc})

	deps := &capext.Deps{
		CollabSubsessionOps: host.SubsessionOps(),
		PeerSessionOps:      host.PeerOps(),
	}

	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner: "plume.bots",
		Title: "拍档会话",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if err := store.Append(ctx, sum.ID, llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "首轮结论"}},
		StopReason: llm.StopDone,
	}); err != nil {
		t.Fatalf("append message: %v", err)
	}
	secret := "sk-proj-abc1234567890XYZ987654321"
	if err := store.SaveContext(ctx, sum.ID, session.ContextRecord{
		PlanMode: true,
		Stop:     &session.TurnStop{Reason: session.StopReasonError, Error: "upstream key=" + secret},
	}); err != nil {
		t.Fatalf("save context: %v", err)
	}

	type wireSnapshot struct {
		SessionID    string `json:"sessionId"`
		Title        string `json:"title"`
		Status       string `json:"status"`
		PlanMode     bool   `json:"planMode"`
		Running      bool   `json:"running"`
		MessageCount int    `json:"messageCount"`
		LastReply    string `json:"lastReply"`
		StopReason   string `json:"stopReason"`
		StopError    string `json:"stopError"`
	}

	endTurn := rt.Agent.DeliveryBus().BeginTurn(sum.ID)
	repOut, err := deps.CollabSubsessionOps.Report(ctx, pluginapi.SubsessionReportRequest{SessionID: sum.ID})
	if err != nil {
		t.Fatalf("adapter Report failed: %v", err)
	}
	var gotRep wireSnapshot
	if err := json.Unmarshal(repOut.Report, &gotRep); err != nil {
		t.Fatalf("unmarshal out.Report (%s): %v", string(repOut.Report), err)
	}
	if gotRep.SessionID != sum.ID || gotRep.Title != "拍档会话" || gotRep.Status != "running" ||
		!gotRep.Running || !gotRep.PlanMode || gotRep.MessageCount != 1 || gotRep.LastReply != "首轮结论" ||
		gotRep.StopReason != "error" || strings.Contains(gotRep.StopError, secret) {
		t.Fatalf("unexpected out.Report payload: %+v", gotRep)
	}

	go func() {
		time.Sleep(25 * time.Millisecond)
		endTurn()
	}()
	waitOut, err := deps.CollabSubsessionOps.Wait(ctx, pluginapi.SubsessionWaitRequest{
		SessionID: sum.ID,
		TimeoutMs: 2000,
	})
	if err != nil {
		t.Fatalf("adapter Wait failed: %v", err)
	}
	if waitOut.TimedOut || len(waitOut.Result) == 0 {
		t.Fatalf("expected populated out.Result after idle, got=%+v", waitOut)
	}
	var gotWait wireSnapshot
	if err := json.Unmarshal(waitOut.Result, &gotWait); err != nil {
		t.Fatalf("unmarshal out.Result (%s): %v", string(waitOut.Result), err)
	}
	if gotWait.SessionID != sum.ID || gotWait.Status != "idle" || gotWait.Running || gotWait.MessageCount != 1 {
		t.Fatalf("unexpected out.Result payload: %+v", gotWait)
	}

	_, missingErr := deps.CollabSubsessionOps.Report(ctx, pluginapi.SubsessionReportRequest{SessionID: "no-such-session"})
	var pe *pluginapi.Error
	if !errors.As(missingErr, &pe) || pe.Code != pluginapi.CodeNotFound {
		t.Fatalf("missing session Report must map to CodeNotFound, got=%v", missingErr)
	}
}

func TestCapextSubsessionAdapterStartForwardsDisplayTextAndSteerIgnoresIt(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)
	turnCtl := &turnctl.Controller{App: a}

	var gotPrompt, gotDisplay string
	svc := turncollab.New(turncollab.Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		Turns:   turnCtl,
		StartTurn: func(_ *state.SessionView, text, displayText string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			gotPrompt = text
			gotDisplay = displayText
			return true
		},
	})
	t.Cleanup(svc.Close)
	host := New(Deps{Service: svc})

	deps := &capext.Deps{
		CollabSubsessionOps: host.SubsessionOps(),
		PeerSessionOps:      host.PeerOps(),
	}

	sum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner: "com.plumeai.bots",
		Title: "子会话展示文本测试",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 1. 普通 Start 透传完整 Prompt 给模型，同时将修剪后的 DisplayText 传入界面展示。
	res, err := deps.CollabSubsessionOps.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:   sum.ID,
		Prompt:      "[handoff] full prompt for model",
		DisplayText: "  简短的用户可见消息  ",
	})
	if err != nil || !res.OK || res.Steered {
		t.Fatalf("adapter Start failed: res=%+v err=%v", res, err)
	}
	if gotPrompt != "[handoff] full prompt for model" || gotDisplay != "简短的用户可见消息" {
		t.Fatalf("DisplayText mismatch: prompt=%q display=%q", gotPrompt, gotDisplay)
	}

	// 2. Steer=true 命中运行中会话时忽略 DisplayText，仅投递 Prompt 至非人类插话通道。
	view, _ := a.EnsureSessionView(sum.ID)
	view.Cancel = func() {}
	endTurn := rt.Agent.DeliveryBus().BeginTurn(sum.ID)
	defer endTurn()
	gotPrompt, gotDisplay = "", ""

	steerRes, err := deps.CollabSubsessionOps.Start(ctx, pluginapi.SubsessionStartRequest{
		SessionID:   sum.ID,
		Prompt:      "steer instruction",
		DisplayText: "should be ignored by steer",
		Steer:       true,
	})
	if err != nil || !steerRes.OK || !steerRes.Steered {
		t.Fatalf("adapter Steer Start failed: res=%+v err=%v", steerRes, err)
	}
	if gotPrompt != "" || gotDisplay != "" {
		t.Fatalf("Steer path must not call StartTurn: prompt=%q display=%q", gotPrompt, gotDisplay)
	}
	item, _, ok := rt.Agent.DeliveryBus().PeekSteered(sum.ID)
	if !ok || item.Text != "steer instruction" || item.DisplayText != "" {
		t.Fatalf("Steer must deliver Prompt and ignore DisplayText: ok=%v item=%+v", ok, item)
	}
}

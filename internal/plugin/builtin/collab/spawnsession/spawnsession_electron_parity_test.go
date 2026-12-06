// spawnsession_electron_parity_test.go 验证与 Electron prompt.ts / index.ts 对齐的 Schema、二次回填免 title、FreshMessage/HandOffMessage、默认模型不继承父覆盖及 Offer 倒计时过期。
package spawnsession

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestElectronToolSchemasAndDefaultModelParity(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-e", CWD: t.TempDir(), Title: "Origin", Model: "p/custom-parent", ThinkingEffort: "max",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(h, nil, nil)
	spawnTool := findTool(t, svc, ToolSpawnSession)
	handOffTool := findTool(t, svc, ToolHandOffToSession)
	archiveTool := findTool(t, svc, ToolArchiveSession)

	// 1. Schema 对齐 Electron prompt.ts：spawn_session 仅必填 initiation，hand_off_to_session 用 plan，archive_session 支持 reason。
	if !strings.Contains(spawnTool.Definition().Description, `"offer"`) || !strings.Contains(spawnTool.Definition().Description, "proposal_id") {
		t.Fatalf("spawn_session description missing Electron offer/proposal_id guidance")
	}
	if req, _ := spawnTool.Definition().InputSchema["required"].([]string); len(req) != 1 || req[0] != "initiation" {
		t.Fatalf("spawn_session required must be [initiation], got %v", req)
	}
	if req, _ := handOffTool.Definition().InputSchema["required"].([]string); len(req) != 2 || req[1] != "plan" {
		t.Fatalf("hand_off_to_session required must be [title plan], got %v", req)
	}
	if props, _ := archiveTool.Definition().InputSchema["properties"].(map[string]any); props["reason"] == nil {
		t.Fatalf("archive_session schema must declare optional reason property")
	}

	// 2. offer 两步法：挂起自动带 ExpiresAt 倒计时；同意后二次带 proposal_id 允许省略 title，且把 background + prompt 拼成 FreshMessage。
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})
	offerOutCh := make(chan agent.ToolOutput, 1)
	go func() {
		tc := &agent.ToolContext{SessionID: origin.ID, TurnID: "t1", CallID: "c-off-1", IsTopLevel: true}
		offerOutCh <- spawnTool.Execute(ctx, tc, json.RawMessage(`{"initiation":"offer","title":"Clean CSS Tokens"}`))
	}()
	var pending PendingOffer
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for {
		if p, ok := svc.PendingOfferFor(origin.ID); ok {
			pending = p
			break
		}
		select {
		case <-h.stateCh:
		case <-deadline.C:
			t.Fatal("timed out waiting for pending offer")
		}
	}
	if pending.ExpiresAt <= pending.CreatedAt {
		t.Fatalf("pending offer must carry ExpiresAt > CreatedAt, got %+v", pending)
	}
	// 不选模型/档位直接同意 -> 新会话不继承父会话 p/custom-parent 与 max，留空走默认模型。
	svc.ResolveOffer(pending.ID, OfferDecision{Action: OfferAccept})
	if out := <-offerOutCh; out.IsError {
		t.Fatalf("offer accept failed: %+v", out)
	}
	longBg := "We unified all token files across light and dark palettes earlier and kept legacy CSS variable exports intact for backward compatibility."
	step2 := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "t1", CallID: "c-off-2", IsTopLevel: true},
		json.RawMessage(`{"initiation":"offer","proposal_id":"`+pending.ID+`","background":"`+longBg+`","prompt":"Audit unused CSS vars"}`))
	if step2.IsError {
		t.Fatalf("second step with proposal_id omitting title must succeed, got: %+v", step2)
	}
	var det SpawnToolDetails
	_ = json.Unmarshal(step2.Details, &det)
	child, err := h.store.Get(ctx, det.StartedSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if child.Title != "Clean CSS Tokens" {
		t.Fatalf("expected title recovered from offer, got %q", child.Title)
	}
	if child.Model != "" || child.ThinkingEffort != "" {
		t.Fatalf("unspecified model/effort must stay empty for default (not inherit parent %q/%q), got %q/%q",
			origin.Model, origin.ThinkingEffort, child.Model, child.ThinkingEffort)
	}
	if child.SpawnedFromMeta == nil || child.SpawnedFromMeta.Name != "clean-css-tokens" {
		t.Fatalf("expected derived short name clean-css-tokens, got %+v", child.SpawnedFromMeta)
	}
	h.mu.Lock()
	gotPrompt := h.startedTurns[len(h.startedTurns)-1].Prompt
	h.mu.Unlock()
	if !strings.Contains(gotPrompt, "Background (from the session that started this one):\n"+longBg) ||
		!strings.Contains(gotPrompt, "Task:\nAudit unused CSS vars") {
		t.Fatalf("fresh spawn must combine background and prompt via FreshMessage, got %q", gotPrompt)
	}

	// 3. hand_off_to_session 接受 plan 并用 HandOffMessage 包装。
	hoOut := handOffTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "t2", CallID: "c-ho-plan", IsTopLevel: true},
		json.RawMessage(`{"title":"Finish Migration","plan":"Step 1 done; finish step 2"}`))
	if hoOut.IsError {
		t.Fatalf("hand_off_to_session with plan failed: %+v", hoOut)
	}
	h.mu.Lock()
	hoPrompt := h.startedTurns[len(h.startedTurns)-1].Prompt
	h.mu.Unlock()
	if !strings.Contains(hoPrompt, "Remaining plan:\nStep 1 done; finish step 2") {
		t.Fatalf("hand_off_to_session must wrap plan with HandOffMessage, got %q", hoPrompt)
	}

	// 4. offer 超时无人回答返回 Status=unanswered + IsError=true。
	svc.SetOfferTimeout(20 * time.Millisecond)
	expOut := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "t3", CallID: "c-off-exp", IsTopLevel: true},
		json.RawMessage(`{"initiation":"offer","title":"Timeout Task"}`))
	if !expOut.IsError || expOut.Status != "unanswered" {
		t.Fatalf("expired offer must return IsError=true Status=unanswered, got %+v", expOut)
	}
}

func TestElectronValidationProposalRoutingAndFailedReports(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-v", CWD: t.TempDir(), Title: "主对话",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(h, nil, nil)
	spawnTool := findTool(t, svc, ToolSpawnSession)
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})
	longBg := strings.Repeat("这是足够详细的背景上下文说明，用来让独立会话了解当前目标与决策约束。", 3)

	// 1. own_initiative 缺少 prompt / summary / fresh 短 background 均被拒绝且不消耗本轮 3 张配额。
	for _, bad := range []string{
		`{"initiation":"own_initiative","title":"Missing prompt","summary":"s","context":"fork"}`,
		`{"initiation":"own_initiative","title":"Missing summary","prompt":"do it","context":"fork"}`,
		`{"initiation":"own_initiative","title":"Short bg","summary":"s","prompt":"do it","background":"too short"}`,
	} {
		out := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "tv", CallID: "c-bad", IsTopLevel: true}, json.RawMessage(bad))
		if !out.IsError {
			t.Fatalf("expected validation error for %s, got %+v", bad, out)
		}
	}
	// user_asked fresh 同样要求 background >= 80 字，fork 允许省略。
	if out := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "tv", CallID: "c-ua-bad", IsTopLevel: true},
		json.RawMessage(`{"initiation":"user_asked","title":"No BG","prompt":"run"}`)); !out.IsError {
		t.Fatalf("user_asked fresh without background must fail, got %+v", out)
	}

	// 2. 合法 own_initiative 建卡后，带本会话 proposal_id + own_initiative + title 应直接启动该建议卡，不重复建卡。
	propOut := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "tv", CallID: "p-owned-1", IsTopLevel: true},
		json.RawMessage(`{"initiation":"own_initiative","title":"清理缓存","summary":"独立清理旧缓存","background":"`+longBg+`","prompt":"删除过期缓存"}`))
	if propOut.IsError {
		t.Fatalf("valid own_initiative must succeed: %+v", propOut)
	}
	_ = h.store.Append(ctx, origin.ID, llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "p-owned-1", Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"own_initiative","title":"清理缓存"}`)}},
	})
	_ = h.store.Append(ctx, origin.ID, llm.Message{
		Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "p-owned-1", Name: ToolSpawnSession, Details: propOut.Details}},
	})
	startOut := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "tv", CallID: "c-start-owned", IsTopLevel: true},
		json.RawMessage(`{"initiation":"own_initiative","proposal_id":"p-owned-1","title":"清理缓存"}`))
	if startOut.IsError {
		t.Fatalf("starting owned proposal with own_initiative+title must succeed: %+v", startOut)
	}
	var startDet SpawnToolDetails
	if err := json.Unmarshal(startOut.Details, &startDet); err != nil || startDet.StartedSessionID == "" {
		t.Fatalf("expected existing proposal started instead of duplicated, got %s", string(startOut.Details))
	}

	// 3. CountOwnInitiativeInCurrentTurn 忽略后台 Delivery 记录，且不把已启动的 proposal 调用计入配额。
	recs := []session.Record{
		{Seq: 1, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "人类提问"}}}},
		{Seq: 2, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "p1", Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"own_initiative"}`)}}}},
		{Seq: 3, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "p1", Name: ToolSpawnSession, Details: propOut.Details}}}},
		{Seq: 4, Delivery: &session.RecordDeliveryMeta{Kind: "spawned_report"}, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "<session-report>done</session-report>"}}}},
		{Seq: 5, Message: llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "p2", Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"own_initiative","proposal_id":"p1"}`)}}}},
		{Seq: 6, Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "p2", Name: ToolSpawnSession, Details: startOut.Details}}}},
	}
	if got := CountOwnInitiativeInCurrentTurn(recs); got != 1 {
		t.Fatalf("CountOwnInitiativeInCurrentTurn expected 1 (ignoring delivery boundary & started proposal), got %d", got)
	}

	// 4. 派生会话失败且无文本回复时仍须回报（带 status=failed、人类标题、空回复占位，且 Wake=false 落入 held 不自动唤醒来源）。
	failChild := startDet.StartedSessionID
	reported, _, err := svc.OnTurnFinished(ctx, failChild, "error")
	if err != nil || !reported {
		t.Fatalf("failed spawned session without reply must still report back, got reported=%v err=%v", reported, err)
	}
	if _, woke := h.hub.ConsumeBoundary(origin.ID, false, nil, false); woke {
		t.Fatal("failed report must stay in held queue (Wake=false) rather than waking origin")
	}
	batch := h.hub.DrainHeld(origin.ID)
	if len(batch.Items) == 0 || batch.Items[0].Spawned == nil {
		t.Fatalf("expected failed report in CollabHub held queue, got batch=%+v", batch)
	}
	sp := batch.Items[0].Spawned
	if sp.Title != "清理缓存" || sp.Status != "failed" || !sp.Incomplete || sp.Wake {
		t.Fatalf("unexpected failed spawned report metadata: %+v", sp)
	}
	ds, hasDS := batch.DeliverySummary()
	if !hasDS || ds.Status != "failed" || ds.Summary != "清理缓存" {
		t.Fatalf("unexpected DeliverySummary for failed report: has=%v %+v", hasDS, ds)
	}
	if !strings.Contains(batch.Text, `status="failed"`) || !strings.Contains(batch.Text, delivery.SpawnedReportEmptyBody) {
		t.Fatalf("expected failed status and empty reply placeholder in batch text, got %q", batch.Text)
	}
}

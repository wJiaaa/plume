// spawnsession_security_test.go 回归验证 dismiss_task 跨会话归属校验与 consumeAcceptedOffer 会话绑定隔离。
package spawnsession

import (
	"context"
	"encoding/json"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestDismissTaskAndAcceptedOfferSessionIsolation(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	svc := NewService(h, nil, nil)
	sA, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "Session A", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}
	sB, err := h.store.CreateWithOptions(ctx, session.CreateOptions{Title: "Session B", TitleEdited: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 在会话 A 落盘一条待启动建议卡 p-a1。
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "p-a1", Initiation: InitiationOwnInitiative, Title: "A Task",
		OriginSessionID: sA.ID, CreatedAt: h.Now().UnixMilli(), Status: string(ProposalPending),
	})
	_ = h.store.Append(ctx, sA.ID, llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "p-a1", Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"own_initiative","title":"A Task"}`)}},
	})
	_ = h.store.Append(ctx, sA.ID, llm.Message{
		Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "p-a1", Name: ToolSpawnSession, Details: detRaw}},
	})

	// 会话 B 企图通过 spawn_session 传入会话 A 的 proposal_id 碰撞冒充并远程撤回，必须被隔离（忽略模型传入的 proposal_id）。
	spawnTool := findTool(t, svc, ToolSpawnSession)
	bSpawnOut := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: sB.ID, CallID: "c-b-unique", TurnID: "t-b", IsTopLevel: true},
		json.RawMessage(`{"initiation":"own_initiative","title":"Spoof","summary":"Test cross-session isolation","context":"fork","prompt":"verify isolation","proposal_id":"p-a1"}`))
	if bSpawnOut.IsError {
		t.Fatalf("session B own_initiative spawn failed unexpectedly: %+v", bSpawnOut)
	}
	var bDet SpawnToolDetails
	_ = json.Unmarshal(bSpawnOut.Details, &bDet)
	if bDet.ProposalID == "p-a1" {
		t.Fatalf("spawn_session must not trust model-supplied proposal_id for new proposals, got %q", bDet.ProposalID)
	}

	dismissTool := findTool(t, svc, ToolDismissTask)
	// 会话 B 企图跨会话撤回 A 的建议卡，或灌入伪造 ID 均必须失败。
	if out := dismissTool.Execute(ctx, &agent.ToolContext{SessionID: sB.ID, IsTopLevel: true}, json.RawMessage(`{"proposal_id":"p-a1"}`)); !out.IsError {
		t.Fatalf("cross-session dismiss must fail, got %+v", out)
	}
	if out := dismissTool.Execute(ctx, &agent.ToolContext{SessionID: sA.ID, IsTopLevel: true}, json.RawMessage(`{"proposal_id":"forged-id"}`)); !out.IsError {
		t.Fatalf("forged proposal_id dismiss must fail, got %+v", out)
	}
	if svc.Dismissed().Has("p-a1") || svc.Dismissed().Has("forged-id") {
		t.Fatalf("dismissed store must not be polluted by rejected dismiss calls")
	}

	// 2. consumeAcceptedOffer 绑定 SessionID：B 不能偷用或销毁 A 的已批准 offer。
	svc.saveAcceptedOffer("offer-a", acceptedOffer{SessionID: sA.ID, Model: "claude-opus"})
	if _, ok := svc.consumeAcceptedOffer(sB.ID, "offer-a"); ok {
		t.Fatal("session B must not consume session A accepted offer")
	}
	if acc, ok := svc.consumeAcceptedOffer(sA.ID, "offer-a"); !ok || acc.Model != "claude-opus" {
		t.Fatalf("session A accepted offer should still be intact, got %+v ok=%v", acc, ok)
	}
}

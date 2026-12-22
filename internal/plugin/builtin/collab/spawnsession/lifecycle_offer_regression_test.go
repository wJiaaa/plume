// lifecycle_offer_regression_test.go 回归验证实时观测单轨去重、一步 offer 简报前置校验、
// 用户显式取消工作树不被覆写、历史恢复保留模型/思考档位、主会话策略提示段以及两步 offer 去重与失败重试。
package spawnsession

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestManifestObserveAndSingleTrackSessionEvents(t *testing.T) {
	srv, manifest := NewServer(pluginapi.Identity{ID: PluginID})
	if manifest.Observe != pluginapi.StewardObserveAll {
		t.Fatalf("manifest.Observe must be %q, got %q", pluginapi.StewardObserveAll, manifest.Observe)
	}
	hasObserveCap := slices.ContainsFunc(manifest.Capabilities, func(g pluginapi.CapabilityGrant) bool {
		return g.Name == pluginapi.CapSessionObserveAll
	})
	if !hasObserveCap {
		t.Fatalf("manifest must declare capability %q", pluginapi.CapSessionObserveAll)
	}

	var reportCount int
	var mu sync.Mutex
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-main"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			var in struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Payload, &in)
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{
					"id":           firstNonEmpty(in.SessionID, "sess-main"),
					"title":        "Main Chat",
					"isTopLevel":   true,
					"canAutoSpawn": true,
				},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case "launch":
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK:        true,
					SessionID: "sess-child-obs",
					Title:     "Observe Child",
					Name:      "observe-child",
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			case "report_back":
				mu.Lock()
				reportCount++
				mu.Unlock()
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true,"reported":true}`)}, nil
			default:
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
			}
		}),
	)

	out, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "user_asked",
		"title":      "Observe Child",
		"context":    "fork",
		"prompt":     "Do background task",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("spawn failed: %+v err=%v", out.Result, err)
	}

	compSurf := "ext:plume.spawn-session:spawn-composer-above:pane-1:sess-main"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: compSurf,
		SlotID:    ComposerAboveSlotID,
		Kind:      pluginapi.UISlotComposerAbove,
		SessionID: "sess-main",
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI failed: %v", err)
	}

	// 1. session.event 的 turn.finished 必须被忽略（避免与 Hook EventTurnFinished 双发汇报）。
	if err := h.EmitSessionEvent(pluginapi.SessionEventBody{
		Event:     "turn.finished",
		SessionID: "sess-child-obs",
		Payload:   json.RawMessage(`{"outcome":"completed","summary":"done"}`),
	}); err != nil {
		t.Fatalf("EmitSessionEvent turn.finished failed: %v", err)
	}

	// 2. 只有 Hook EventTurnFinished 触发唯一一次 report_back，并将状态切到 done。
	if err := h.DeliverHookEvent(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fin-1",
		SessionID: "sess-child-obs",
		TurnID:    "turn-child-1",
		Outcome:   pluginapi.OutcomeCompleted,
		Payload:   json.RawMessage(`{"summary":"first turn complete"}`),
	}); err != nil {
		t.Fatalf("DeliverHookEvent turn.finished failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child marked done", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "done"
	})

	mu.Lock()
	gotReports := reportCount
	mu.Unlock()
	if gotReports != 1 {
		t.Fatalf("expected exactly 1 report_back (single-track hook only), got %d", gotReports)
	}

	// 3. 观察事件 turn.started 与 session.status（等待审批）须实时推进关联会话状态。
	if err := h.EmitSessionEvent(pluginapi.SessionEventBody{
		Event:     "turn.started",
		SessionID: "sess-child-obs",
		Payload:   json.RawMessage(`{"turnId":"turn-2"}`),
	}); err != nil {
		t.Fatalf("EmitSessionEvent turn.started failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child back to running", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "running"
	})

	if err := h.EmitSessionEvent(pluginapi.SessionEventBody{
		Event:     "session.status",
		SessionID: "sess-child-obs",
		Payload:   json.RawMessage(`{"running":true,"waitingCount":1}`),
	}); err != nil {
		t.Fatalf("EmitSessionEvent session.status failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child waiting approval", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "waiting" && p.Children[0].WaitingApproval
	})
}

func TestOneStepOfferValidatesBriefingBeforeAwaiting(t *testing.T) {
	offerPosted := false
	srv, _ := newServerWithOptions(
		pluginapi.Identity{ID: PluginID},
		nil,
		withOfferPendingHook(func(_ PendingOffer) {
			offerPosted = true
		}),
	)
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-main"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{"id": "sess-main", "isTopLevel": true, "canAutoSpawn": true},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
	)

	out, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "offer",
		"title":      "Missing Background Offer",
		"context":    "fresh",
		"prompt":     "Refactor storage layer",
		"background": "too short",
	})
	if err != nil {
		t.Fatalf("unexpected transport error: %v", err)
	}
	if !out.Result.IsError || !strings.Contains(out.Result.Content, "background is too short") {
		t.Fatalf("expected background validation error before offer card, got %+v", out.Result)
	}
	if offerPosted {
		t.Fatal("invalid one-step offer must fail before awaiting user decision")
	}
}

func TestExplicitWorktreeFalsePreservedOnProposalContinue(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{ID: PluginID})

	var launched pluginapi.SubsessionLaunchRequest
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-main"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{"id": "sess-main", "isTopLevel": true, "canAutoSpawn": true},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == "launch" {
				_ = json.Unmarshal(req.Payload, &launched)
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK:        true,
					SessionID: "sess-wt-off",
					Title:     launched.Title,
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
	)

	propOut, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation":   "own_initiative",
		"title":        "Run Migration Script",
		"summary":      "Migrate local config schema safely.",
		"context":      "fork",
		"prompt":       "Run migration script and verify output.",
		"use_worktree": true,
	})
	if err != nil || propOut.Result.IsError {
		t.Fatalf("own_initiative failed: %+v err=%v", propOut.Result, err)
	}
	var det SpawnToolDetails
	_ = json.Unmarshal(propOut.Result.Details, &det)

	// 用户在卡片上显式取消勾选工作树。
	optArgs, _ := json.Marshal(map[string]any{
		"proposalId":  det.ProposalID,
		"useWorktree": false,
	})
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "tool:" + det.ProposalID,
		Method:    rpcProposalOptions,
		SessionID: "sess-main",
		Args:      optArgs,
	}); err != nil {
		t.Fatalf("proposal.update_options failed: %v", err)
	}

	// 模型在聊天里续跑该提案且仍传 use_worktree=true，不得覆盖用户已取消的决定。
	runOut, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation":   "user_asked",
		"proposal_id":  det.ProposalID,
		"use_worktree": true,
	})
	if err != nil || runOut.Result.IsError {
		t.Fatalf("continue proposal failed: %+v err=%v", runOut.Result, err)
	}
	if launched.UseWorktree {
		t.Fatalf("expected UseWorktree=false to honor user toggle, got %+v", launched)
	}
}

func TestHistoryRecoveryPreservesModelAndThinkingEffort(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{ID: PluginID})

	var launched pluginapi.SubsessionLaunchRequest
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-hist"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case "get":
				raw, _ := json.Marshal(map[string]any{
					"session": map[string]any{"id": "sess-hist", "isTopLevel": true, "canAutoSpawn": true},
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			case "list":
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"sessions":[]}`)}, nil
			case "messages":
				raw, _ := json.Marshal(map[string]any{
					"messages": []map[string]any{
						{
							"role":      "assistant",
							"createdAt": time.Now().UnixMilli(),
							"content": []map[string]any{
								{
									"type": "tool_use",
									"id":   "call-hist-1",
									"name": "plume.spawn-session/spawn_session",
									"input": map[string]any{
										"initiation":      "own_initiative",
										"title":           "Recover Model Override",
										"summary":         "Should retain model and effort",
										"context":         "fork",
										"prompt":          "Continue work",
										"model":           "anthropic/claude-opus",
										"thinking_effort": "high",
									},
								},
							},
						},
					},
					"total":   1,
					"hasMore": false,
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			default:
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{}`)}, nil
			}
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == "launch" {
				_ = json.Unmarshal(req.Payload, &launched)
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK:        true,
					SessionID: "sess-hist-child",
					Title:     launched.Title,
					Model:     launched.Model,
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
	)

	approveArgs, _ := json.Marshal(map[string]any{
		"proposalId": "call-hist-1",
		"sessionId":  "sess-hist",
	})
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "tool:call-hist-1",
		Method:    rpcProposalApprove,
		SessionID: "sess-hist",
		Args:      approveArgs,
	}); err != nil {
		t.Fatalf("proposal.approve after history recovery failed: %v", err)
	}
	if launched.Model != "anthropic/claude-opus" || launched.ThinkingEffort != "high" {
		t.Fatalf("history recovery dropped model/effort: got model=%q effort=%q", launched.Model, launched.ThinkingEffort)
	}
}

func TestGuidePromptSectionEligibility(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{ID: PluginID})

	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			var in struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal(req.Payload, &in)
			switch in.SessionID {
			case "sess-top":
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"session":{"id":"sess-top","isTopLevel":true}}`)}, nil
			case "sess-sub":
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"session":{"id":"sess-sub","parentId":"sess-top","kind":"subagent","isTopLevel":false}}`)}, nil
			case "sess-arch":
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"session":{"id":"sess-arch","isTopLevel":true,"archived":true}}`)}, nil
			default:
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{}`)}, nil
			}
		}),
	)

	topResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-top",
		Payload:   json.RawMessage(`{"sections":[]}`),
	})
	if err != nil {
		t.Fatalf("intercept top session failed: %v", err)
	}
	var topPatch ModelContextPatch
	if err := json.Unmarshal(topResp.Patch, &topPatch); err != nil {
		t.Fatalf("unmarshal top patch: %v", err)
	}
	if len(topPatch.AddSections) != 1 || topPatch.AddSections[0].ID != GuidePromptSectionID {
		t.Fatalf("expected GuidePromptSectionID on fresh top-level session, got %+v", topPatch)
	}

	// 子会话与已归档会话不得注入策略提示，且已有残留段须被移除。
	for _, sid := range []string{"sess-sub", "sess-arch"} {
		resp, err := h.Intercept(pluginapi.HookInterceptRequest{
			Hook:      pluginapi.InterceptModelContext,
			Phase:     pluginapi.PhaseBefore,
			SessionID: sid,
			Payload:   json.RawMessage(`{"sections":[{"id":"plugin:plume.spawn-session:guide","text":"stale"}]}`),
		})
		if err != nil {
			t.Fatalf("intercept %s failed: %v", sid, err)
		}
		var patch ModelContextPatch
		if err := json.Unmarshal(resp.Patch, &patch); err != nil {
			t.Fatalf("unmarshal %s patch: %v", sid, err)
		}
		if len(patch.AddSections) != 0 || !slices.Contains(patch.RemoveSections, GuidePromptSectionID) {
			t.Fatalf("session %s must remove stale guide and add none, got %+v", sid, patch)
		}
	}
}

func TestTwoStepOfferDedupAndIncompleteStep2Retry(t *testing.T) {
	offerReady := make(chan PendingOffer, 4)
	srv, _ := newServerWithOptions(
		pluginapi.Identity{ID: PluginID},
		nil,
		withOfferPendingHook(func(o PendingOffer) {
			offerReady <- o
		}),
	)

	launchCount := 0
	var mu sync.Mutex
	var lastLaunch pluginapi.SubsessionLaunchRequest
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-main"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, _ pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{
					"id":                "sess-main",
					"isTopLevel":        true,
					"canAutoSpawn":      true,
					"worktreeSupported": true,
				},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == "launch" {
				mu.Lock()
				launchCount++
				seq := launchCount
				_ = json.Unmarshal(req.Payload, &lastLaunch)
				mu.Unlock()
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK:        true,
					SessionID: "sess-offer-child-" + string(rune('0'+seq)),
					Title:     lastLaunch.Title,
					Name:      lastLaunch.Name,
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
	)

	// 场景 A：两步式 offer 正常跑完，第一步保持 offer_accepted 不与第二步重复渲染为两条 started。
	step1Done := make(chan plugintest.ToolCallOutcome, 1)
	go func() {
		out, _ := h.CallToolContext(context.Background(), pluginapi.ToolCall{
			CallID:    "call-offer-1",
			SessionID: "sess-main",
			Tool:      ToolSpawnSession,
			Input:     json.RawMessage(`{"initiation":"offer","title":"Optimize Index"}`),
		})
		step1Done <- out
	}()

	pendingA := <-offerReady
	acceptA, _ := json.Marshal(map[string]any{
		"offerId":        pendingA.ID,
		"useWorktree":    true,
		"model":          "gpt-5",
		"thinkingEffort": "high",
	})
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "req:" + pendingA.ID,
		Method:    rpcOfferAccept,
		SessionID: "sess-main",
		Args:      acceptA,
	}); err != nil {
		t.Fatalf("offer.accept A failed: %v", err)
	}
	<-step1Done

	step1Surf := "tool:call-offer-1"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: step1Surf,
		SlotID:    SpawnToolCardSlotID,
		Kind:      pluginapi.UISlotToolCard,
		SessionID: "sess-main",
		Context:   json.RawMessage(`{"callId":"call-offer-1","proposalId":"call-offer-1","toolName":"spawn_session"}`),
	}); err != nil {
		t.Fatalf("MountUI step1 card failed: %v", err)
	}

	step2Out, err := h.CallToolContext(context.Background(), pluginapi.ToolCall{
		CallID:    "call-offer-2",
		SessionID: "sess-main",
		Tool:      ToolSpawnSession,
		Input: json.RawMessage(`{
			"initiation":"offer",
			"proposal_id":"call-offer-1",
			"context":"fork",
			"prompt":"Benchmark and tune composite indexes."
		}`),
	})
	if err != nil || step2Out.Result.IsError {
		t.Fatalf("step2 launch failed: %+v err=%v", step2Out.Result, err)
	}
	var step2Det SpawnToolDetails
	_ = json.Unmarshal(step2Out.Result.Details, &step2Det)
	if step2Det.ProposalID != "call-offer-2" || step2Det.Status != string(ProposalStarted) || step2Det.StartedSessionID == "" {
		t.Fatalf("step2 details should own started state with call-offer-2, got %+v", step2Det)
	}

	// 验证 step1 卡片未被刷成 started，而是保持 offer_accepted 且无 StartedSessionID。
	pubs := h.PublishedUIs()
	var latestStep1 SpawnToolDetails
	foundStep1 := false
	for i := len(pubs) - 1; i >= 0; i-- {
		if pubs[i].SurfaceID == step1Surf && pubs[i].Event == cardEventUpdated {
			_ = json.Unmarshal(pubs[i].Payload, &latestStep1)
			foundStep1 = true
			break
		}
	}
	if !foundStep1 || latestStep1.Status != string(ProposalOfferAccepted) || latestStep1.StartedSessionID != "" {
		t.Fatalf("step1 card must remain offer_accepted without duplicate started row, got found=%v det=%+v", foundStep1, latestStep1)
	}

	// 幂等保护：再次带 call-offer-1 调用仍应返回 Already started。
	dupOut, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation":  "offer",
		"proposal_id": "call-offer-1",
		"context":     "fork",
		"prompt":      "Duplicate attempt",
	})
	if err != nil || dupOut.Result.IsError || !strings.Contains(dupOut.Result.Content, "Already started") {
		t.Fatalf("expected idempotent Already started, got %+v err=%v", dupOut.Result, err)
	}

	// 场景 B：第一步同意后本轮结束但第二步未执行，turn.finished 自动转为可重试 pending 卡并允许手动重试开启。
	step1BDone := make(chan plugintest.ToolCallOutcome, 1)
	go func() {
		out, _ := h.CallToolContext(context.Background(), pluginapi.ToolCall{
			CallID:    "call-offer-abort",
			SessionID: "sess-main",
			Tool:      ToolSpawnSession,
			Input:     json.RawMessage(`{"initiation":"offer","title":"Recover Aborted Offer"}`),
		})
		step1BDone <- out
	}()

	pendingB := <-offerReady
	acceptB, _ := json.Marshal(map[string]any{
		"offerId":        pendingB.ID,
		"useWorktree":    true,
		"model":          "claude-sonnet",
		"thinkingEffort": "medium",
	})
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: "req:" + pendingB.ID,
		Method:    rpcOfferAccept,
		SessionID: "sess-main",
		Args:      acceptB,
	}); err != nil {
		t.Fatalf("offer.accept B failed: %v", err)
	}
	<-step1BDone

	abortSurf := "tool:call-offer-abort"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: abortSurf,
		SlotID:    SpawnToolCardSlotID,
		Kind:      pluginapi.UISlotToolCard,
		SessionID: "sess-main",
		Context:   json.RawMessage(`{"callId":"call-offer-abort","proposalId":"call-offer-abort","toolName":"spawn_session"}`),
	}); err != nil {
		t.Fatalf("MountUI abort card failed: %v", err)
	}

	// 源会话未调 Step 2 即结束本轮。
	if err := h.DeliverHookEvent(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-main-fin",
		SessionID: "sess-main",
		TurnID:    "turn-main-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("DeliverHookEvent origin turn.finished failed: %v", err)
	}

	pubs = h.PublishedUIs()
	var recovered SpawnToolDetails
	foundRecovered := false
	for i := len(pubs) - 1; i >= 0; i-- {
		if pubs[i].SurfaceID == abortSurf && pubs[i].Event == cardEventUpdated {
			_ = json.Unmarshal(pubs[i].Payload, &recovered)
			foundRecovered = true
			break
		}
	}
	if !foundRecovered || recovered.Status != string(ProposalPending) || recovered.ErrorText == "" || recovered.Context != ContextFork {
		t.Fatalf("incomplete step2 must recover step1 to retryable fork pending card, got found=%v det=%+v", foundRecovered, recovered)
	}

	// 用户点击重试（proposal.approve）应沿用之前确认的 worktree/model/effort 并正常启动。
	retryArgs, _ := json.Marshal(map[string]any{
		"proposalId": "call-offer-abort",
		"sessionId":  "sess-main",
	})
	if _, err := h.CallUIRPC(pluginapi.UIRPCRequest{
		SurfaceID: abortSurf,
		Method:    rpcProposalApprove,
		SessionID: "sess-main",
		Args:      retryArgs,
	}); err != nil {
		t.Fatalf("retry proposal.approve failed: %v", err)
	}
	mu.Lock()
	gotLast := lastLaunch
	mu.Unlock()
	if gotLast.ForkFromSessionID != "sess-main" || !gotLast.UseWorktree || gotLast.Model != "claude-sonnet" || gotLast.ThinkingEffort != "medium" {
		t.Fatalf("retry launch mismatch: %+v", gotLast)
	}
}

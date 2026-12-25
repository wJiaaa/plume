// lifecycle_offer_test.go 验证实时观测单轨去重、一步 offer 简报前置校验、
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
	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestManifestObserveAndSingleTrackSessionEvents(t *testing.T) {
	srv, manifest := NewServer(pluginapi.Identity{ID: PluginID})
	if manifest.Observe != pluginapi.StewardObserveAll || manifest.ObserveDrafts {
		t.Fatalf("manifest.Observe must be %q with ObserveDrafts=false, got observe=%q drafts=%v",
			pluginapi.StewardObserveAll, manifest.Observe, manifest.ObserveDrafts)
	}
	hasObserveCap := slices.ContainsFunc(manifest.Capabilities, func(g pluginapi.CapabilityGrant) bool {
		return g.Name == pluginapi.CapSessionObserveAll
	})
	if !hasObserveCap {
		t.Fatalf("manifest must declare capability %q", pluginapi.CapSessionObserveAll)
	}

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
				t.Errorf("spawnsession plugin must not invoke removed report_back action")
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "removed")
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

	// 1. Hook EventTurnFinished 将状态切到 done，且不发起插件侧 report_back。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fin-1",
		SessionID: "sess-child-obs",
		TurnID:    "turn-child-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook turn.finished failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child marked done", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "done"
	})

	// 2. Hook turn.started 与强类型 session.live（等待审批）须实时推进关联会话状态。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-start-2",
		SessionID: "sess-child-obs",
		TurnID:    "turn-2",
		Payload:   json.RawMessage(`{"turnId":"turn-2"}`),
	}); err != nil {
		t.Fatalf("EmitHook turn.started failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child back to running", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "running"
	})

	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "sess-child-obs",
		Seq:          4,
		TurnID:       "turn-2",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
		TextDelta:    "must-be-ignored",
	}); err != nil {
		t.Fatalf("EmitSessionLive waiting failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child waiting approval", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "waiting" && p.Children[0].WaitingApproval
	})

	childSurf := "ext:plume.spawn-session:spawn-composer-above:pane-2:sess-child-obs"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: childSurf,
		SlotID:    ComposerAboveSlotID,
		Kind:      pluginapi.UISlotComposerAbove,
		SessionID: "sess-child-obs",
		MountSeq:  2,
	}); err != nil {
		t.Fatalf("MountUI childSurf failed: %v", err)
	}
	var childRevBefore uint64
	for _, pub := range h.PublishedUIs() {
		if pub.SurfaceID == childSurf && pub.Revision > childRevBefore {
			childRevBefore = pub.Revision
		}
	}

	// 3. 单调 Seq 屏障 + 权威 turnId 保护：陈旧 Seq 帧与迟到的旧回合 turn.finished 均不得覆写当前 turn-2 状态或重复回传。
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID: "sess-child-obs",
		Seq:       2,
		TurnID:    "turn-child-1",
		Phase:     pluginapi.LivePhaseIdle,
		Done:      true,
	}); err != nil {
		t.Fatalf("EmitSessionLive stale seq failed: %v", err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fin-stale",
		SessionID: "sess-child-obs",
		TurnID:    "turn-child-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook stale turn.finished failed: %v", err)
	}
	// 同会话 orderedHookQueue 严格 FIFO：等待随后的 EventSessionOpened 刷新 childSurf，确保 ev-fin-stale 已完整执行。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-child-open-barrier",
		SessionID: "sess-child-obs",
	}); err != nil {
		t.Fatalf("EmitHook child open barrier failed: %v", err)
	}
	waitForComposerEvent(t, h, childSurf, "child open barrier after stale turn.finished", func(pub pluginapi.UIPublishBody, _ composerStatePayload) bool {
		return pub.Revision > childRevBefore
	})
	waitForComposerEvent(t, h, compSurf, "child remains waiting after stale live & stale turn.finished", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "waiting" && p.Children[0].WaitingApproval
	})

	// 4. 权威 turnId 一致性：prompt.submit 与异步 turn.started 共享同一宿主 turnId 时不重清提案计数；
	// 迟到的旧回合 turn.finished 也不得清空新回合提案配额。
	if _, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptPromptSubmit,
		Phase:     pluginapi.PhaseBefore,
		SessionID: "sess-main",
		Payload:   json.RawMessage(`{"cause":"human","turnId":"turn-auth-2"}`),
	}); err != nil {
		t.Fatalf("InterceptPromptSubmit failed: %v", err)
	}
	for i := 1; i <= 2; i++ {
		propOut, pErr := h.CallTool(ToolSpawnSession, map[string]any{
			"initiation": "own_initiative",
			"title":      "Auth Turn Proposal",
			"summary":    "Shared turnId quota check",
			"context":    "fork",
			"prompt":     "Do work",
		})
		if pErr != nil || propOut.Result.IsError {
			t.Fatalf("proposal %d in turn-auth-2 failed: %+v err=%v", i, propOut.Result, pErr)
		}
	}
	var mainRevBefore uint64
	for _, pub := range h.PublishedUIs() {
		if pub.SurfaceID == compSurf && pub.Revision > mainRevBefore {
			mainRevBefore = pub.Revision
		}
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-main-start-auth-2",
		SessionID: "sess-main",
		TurnID:    "turn-auth-2",
		Payload:   json.RawMessage(`{"turnId":"turn-auth-2"}`),
	}); err != nil {
		t.Fatalf("EmitHook same-turn start failed: %v", err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-main-fin-stale-1",
		SessionID: "sess-main",
		TurnID:    "turn-auth-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook stale main turn.finished failed: %v", err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-main-open-barrier",
		SessionID: "sess-main",
	}); err != nil {
		t.Fatalf("EmitHook main open barrier failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "main open barrier after same turn.started & stale turn.finished", func(pub pluginapi.UIPublishBody, _ composerStatePayload) bool {
		return pub.Revision > mainRevBefore
	})
	thirdOut, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "own_initiative",
		"title":      "Auth Turn Proposal 3",
		"summary":    "Third proposal still allowed",
		"context":    "fork",
		"prompt":     "Do work",
	})
	if err != nil || thirdOut.Result.IsError {
		t.Fatalf("3rd proposal in turn-auth-2 failed: %+v err=%v", thirdOut.Result, err)
	}
	fourthOut, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "own_initiative",
		"title":      "Auth Turn Proposal 4",
		"summary":    "Fourth must still hit 3/turn cap",
		"context":    "fork",
		"prompt":     "Do work",
	})
	if err != nil || !fourthOut.Result.IsError || !strings.Contains(fourthOut.Result.Content, "already suggested 3") {
		t.Fatalf("same turn.started and stale turn.finished must not reset turn-auth-2 proposal cap, got %+v err=%v", fourthOut.Result, err)
	}

	// 5. 归档标记为 archived，取消归档（archived=false 且剥离 cwd=""）恢复为 started 而不丢弃链接。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-arch-child-true",
		SessionID: "sess-child-obs",
		Payload:   json.RawMessage(`{"archived":true}`),
	}); err != nil {
		t.Fatalf("EmitHook session.archived(true) failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child marked archived", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "archived"
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-arch-child-false",
		SessionID: "sess-child-obs",
		Payload:   json.RawMessage(`{"archived":false}`),
	}); err != nil {
		t.Fatalf("EmitHook session.archived(false) failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child restored on unarchive", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "started"
	})
}

func TestOneStepOfferValidatesBriefingBeforeAwaiting(t *testing.T) {
	offerPosted := false
	srv, _ := newServerWithOptions(
		pluginapi.Identity{ID: PluginID},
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
		Payload:   json.RawMessage(`{"sessionId":"sess-top"}`),
	})
	if err != nil {
		t.Fatalf("intercept top session failed: %v", err)
	}
	topPatch, err := pluginapi.DecodeModelContextPatch(topResp.Patch)
	if err != nil {
		t.Fatalf("decode top patch: %v", err)
	}
	if len(topPatch.Upsert) != 1 || topPatch.Upsert[0].Key != GuidePromptSectionID {
		t.Fatalf("expected GuidePromptSectionID on fresh top-level session, got %+v", topPatch)
	}

	// 子会话与已归档会话不得注入策略提示，且已有残留段须被移除。
	for _, sid := range []string{"sess-sub", "sess-arch"} {
		resp, err := h.Intercept(pluginapi.HookInterceptRequest{
			Hook:      pluginapi.InterceptModelContext,
			Phase:     pluginapi.PhaseBefore,
			SessionID: sid,
			Payload:   json.RawMessage(`{"sessionId":"` + sid + `","ownSections":[{"key":"` + GuidePromptSectionID + `","lifetime":"epoch","bytes":16}]}`),
		})
		if err != nil {
			t.Fatalf("intercept %s failed: %v", sid, err)
		}
		patch, err := pluginapi.DecodeModelContextPatch(resp.Patch)
		if err != nil {
			t.Fatalf("decode %s patch: %v", sid, err)
		}
		if len(patch.Upsert) != 0 || !slices.Contains(patch.Remove, GuidePromptSectionID) {
			t.Fatalf("session %s must remove stale guide and add none, got %+v", sid, patch)
		}
	}
}

func TestTwoStepOfferDedupAndIncompleteStep2Retry(t *testing.T) {
	offerReady := make(chan PendingOffer, 4)
	srv, _ := newServerWithOptions(
		pluginapi.Identity{ID: PluginID},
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
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-main-fin",
		SessionID: "sess-main",
		TurnID:    "turn-main-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook origin turn.finished failed: %v", err)
	}

	var recovered SpawnToolDetails
	foundRecovered := false
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pubs = h.PublishedUIs()
		for i := len(pubs) - 1; i >= 0; i-- {
			if pubs[i].SurfaceID == abortSurf && pubs[i].Event == cardEventUpdated {
				var cand SpawnToolDetails
				if json.Unmarshal(pubs[i].Payload, &cand) == nil && cand.Status == string(ProposalPending) {
					recovered = cand
					foundRecovered = true
					break
				}
			}
		}
		if foundRecovered {
			break
		}
		time.Sleep(5 * time.Millisecond)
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

func TestCrossChannelTurnFinishedVsLateLiveFrameAndIdleConvergence(t *testing.T) {
	srv, _ := NewServer(pluginapi.Identity{ID: PluginID})
	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-main"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{
					"id": "sess-main", "title": "Main", "cwd": "/repo/main",
					"isTopLevel": true, "canAutoSpawn": true,
				},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			switch req.Action {
			case pluginapi.SubsessionActionLaunch:
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK: true, SessionID: "sess-child-race", ParentSessionID: "sess-main", Title: "Race Child",
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			case "report_back":
				t.Errorf("spawnsession plugin must not invoke removed report_back action")
				return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, "removed")
			default:
				return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
			}
		}),
	)

	// 创建关联子会话并挂载源会话 composer_above 以便观察精确链路状态。
	out, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "user_asked",
		"title":      "Race Child",
		"context":    "fork",
		"prompt":     "Investigate race",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("launch failed: %+v err=%v", out.Result, err)
	}
	compSurf := "ext:plume.spawn-session:spawn-composer-above:pane-race:sess-main"
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: compSurf,
		SlotID:    ComposerAboveSlotID,
		Kind:      pluginapi.UISlotComposerAbove,
		SessionID: "sess-main",
		MountSeq:  1,
	}); err != nil {
		t.Fatalf("MountUI failed: %v", err)
	}

	// 1. 回合 turn-race-1 启动并先经 hook.event 收到 failed 终态（含伪造 peerReadOrigin 载荷应被忽略）。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-race-start-1",
		SessionID: "sess-child-race",
		TurnID:    "turn-race-1",
		Payload:   json.RawMessage(`{"turnId":"turn-race-1"}`),
	}); err != nil {
		t.Fatalf("EmitHook turn.started failed: %v", err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-race-fin-1",
		SessionID: "sess-child-race",
		TurnID:    "turn-race-1",
		Outcome:   pluginapi.OutcomeFailed,
		Payload:   json.RawMessage(`{"peerReadOrigin":true}`),
	}); err != nil {
		t.Fatalf("EmitHook turn.finished failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "child marked failed", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "failed" && !p.Children[0].WaitingApproval
	})

	// 2. 跨通道迟到的同一已结束回合（turn-race-1）running / waiting / done 实时帧全部不得复活状态或覆写 failed。
	for _, frame := range []pluginapi.SessionLiveFrame{
		{SessionID: "sess-child-race", Seq: 10, TurnID: "turn-race-1", Phase: pluginapi.LivePhaseStreaming, Running: true},
		{SessionID: "sess-child-race", Seq: 11, TurnID: "turn-race-1", Phase: pluginapi.LivePhaseWaitingApproval, Running: true, WaitingCount: 1},
		{SessionID: "sess-child-race", Seq: 12, TurnID: "turn-race-1", Phase: pluginapi.LivePhaseIdle, Done: true},
	} {
		if err := h.EmitSessionLive(frame); err != nil {
			t.Fatalf("EmitSessionLive late frame seq=%d failed: %v", frame.Seq, err)
		}
	}
	// 用 EventSessionOpened 作为同会话屏障，再验证链路仍为 failed 且未复活 running/waiting。
	var revBefore uint64
	for _, pub := range h.PublishedUIs() {
		if pub.SurfaceID == compSurf && pub.Revision > revBefore {
			revBefore = pub.Revision
		}
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-main-open-race-barrier",
		SessionID: "sess-main",
	}); err != nil {
		t.Fatalf("EmitHook barrier failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "failed preserved after late live frames", func(pub pluginapi.UIPublishBody, p composerStatePayload) bool {
		return pub.Revision > revBefore && len(p.Children) == 1 && p.Children[0].Status == "failed" && !p.Children[0].WaitingApproval
	})

	// 3. 新回合 turn-race-2 正常进入 waiting 后，收到 FinishSession 空闲帧（Running=false, WaitingCount=0, Done=false）
	// 必须主动收敛离 waiting/running 并清除 WaitingApproval，绝不永久卡死。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnStarted,
		EventID:   "ev-race-start-2",
		SessionID: "sess-child-race",
		TurnID:    "turn-race-2",
		Payload:   json.RawMessage(`{"turnId":"turn-race-2"}`),
	}); err != nil {
		t.Fatalf("EmitHook turn-race-2 started failed: %v", err)
	}
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "sess-child-race",
		Seq:          13,
		TurnID:       "turn-race-2",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
	}); err != nil {
		t.Fatalf("EmitSessionLive turn-race-2 waiting failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "turn-race-2 waiting", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "waiting" && p.Children[0].WaitingApproval
	})

	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "sess-child-race",
		Seq:          14,
		TurnID:       "turn-race-2",
		Phase:        pluginapi.LivePhaseIdle,
		Running:      false,
		WaitingCount: 0,
		Done:         false,
		Active:       true,
	}); err != nil {
		t.Fatalf("EmitSessionLive idle convergence failed: %v", err)
	}
	waitForComposerEvent(t, h, compSurf, "idle FinishSession converges stale waiting", func(_ pluginapi.UIPublishBody, p composerStatePayload) bool {
		return len(p.Children) == 1 && p.Children[0].Status == "done" && !p.Children[0].WaitingApproval
	})
}

func TestEnvironmentSectionAuthoritativeStatusAndForkLiveRefresh(t *testing.T) {
	var svc *spawnService
	srv, _ := newServerWithOptions(pluginapi.Identity{ID: PluginID}, func(s *spawnService) { svc = s })

	var (
		mu         sync.Mutex
		listedRows = []map[string]any{}
	)
	setListedRows := func(rows []map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		listedRows = rows
	}

	h := plugintest.New(t, srv,
		plugintest.WithAllCapabilities(),
		plugintest.WithSessionID("sess-origin"),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == "list" {
				mu.Lock()
				snap := append([]map[string]any(nil), listedRows...)
				mu.Unlock()
				raw, _ := json.Marshal(map[string]any{"sessions": snap, "hasMore": false})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
			raw, _ := json.Marshal(map[string]any{
				"session": map[string]any{
					"id":           "sess-origin",
					"title":        "Origin Chat",
					"isTopLevel":   true,
					"canAutoSpawn": true,
				},
			})
			return pluginapi.CapabilityResult{Data: raw}, nil
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionPeer, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			t.Errorf("environment_section must not call sessions.peer/%s", req.Action)
			return pluginapi.CapabilityResult{}, pluginapi.NewError(pluginapi.CodeUnsupported, "unexpected peer call")
		}),
		plugintest.WithCapabilityHandler(pluginapi.CapSessionsSubsession, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
			if req.Action == pluginapi.SubsessionActionLaunch {
				raw, _ := json.Marshal(pluginapi.SubsessionLaunchResponse{
					OK:        true,
					SessionID: "sess-child-1",
					Title:     "Connectivity Check",
					Name:      "connectivity-check",
				})
				return pluginapi.CapabilityResult{Data: raw}, nil
			}
			return pluginapi.CapabilityResult{Data: json.RawMessage(`{"ok":true}`)}, nil
		}),
	)

	// 辅助函数：从环境区文档里按标题读取单行状态文案与语义 tone。
	findEnvRowBadge := func(doc uischema.Document, title string) (string, uischema.Tone, bool) {
		if len(doc.Nodes) == 0 {
			return "", "", false
		}
		rows := doc.Nodes
		if len(rows) == 1 && rows[0].Kind == uischema.NodeStack {
			rows = rows[0].Children
		}
		for _, row := range rows {
			if row.Kind != uischema.NodeRow {
				continue
			}
			var gotTitle, gotBadge string
			var gotTone uischema.Tone
			for _, ch := range row.Children {
				switch ch.Kind {
				case uischema.NodeText:
					gotTitle = ch.Text
				case uischema.NodeBadge:
					gotBadge = ch.Text
					gotTone = ch.EffectiveTone()
				}
			}
			if gotTitle == title {
				return gotBadge, gotTone, true
			}
		}
		return "", "", false
	}

	// 1. 派生会话运行中 -> 完成：仅由 sessions.read/list 权威 status 驱动，绝不调用 sessions.peer/list。
	setListedRows([]map[string]any{
		{
			"id":     "sess-child-1",
			"title":  "Connectivity Check",
			"status": "running",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	out, err := h.CallTool(ToolSpawnSession, map[string]any{
		"initiation": "user_asked",
		"title":      "Connectivity Check",
		"context":    "fork",
		"prompt":     "Verify session connectivity",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("spawn failed: %+v err=%v", out.Result, err)
	}

	envSurf := sessionScopedSurfaceID("sess-origin", EnvSectionSlotID)
	waitForPublishedDoc(t, h, envSurf, "running child shown as 进行中", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Connectivity Check")
		return ok && badge == zhTexts.statusRunning && tone == uischema.ToneInfo
	})

	setListedRows([]map[string]any{
		{
			"id":     "sess-child-1",
			"title":  "Connectivity Check",
			"status": "done",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-env-done-1",
		SessionID: "sess-child-1",
		TurnID:    "turn-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("EmitHook completed failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "completed child shown as 已完成", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Connectivity Check")
		return ok && badge == zhTexts.statusDone && tone == uischema.ToneSuccess
	})

	// 2. 停止与失败终态必须分别显示为「已停止」与「未完成」。
	setListedRows([]map[string]any{
		{
			"id":     "sess-child-1",
			"title":  "Connectivity Check",
			"status": "stopped",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-env-stop-2",
		SessionID: "sess-child-1",
		TurnID:    "turn-2",
		Outcome:   pluginapi.OutcomeCancelled,
	}); err != nil {
		t.Fatalf("EmitHook turn-2 cancelled failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "stopped child shown as 已停止", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Connectivity Check")
		return ok && badge == zhTexts.statusStopped && tone == uischema.ToneNeutral
	})

	setListedRows([]map[string]any{
		{
			"id":     "sess-child-1",
			"title":  "Connectivity Check",
			"status": "failed",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-env-fail-3",
		SessionID: "sess-child-1",
		TurnID:    "turn-3",
		Outcome:   pluginapi.OutcomeFailed,
	}); err != nil {
		t.Fatalf("EmitHook turn-3 failed failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "failed child shown as 未完成", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Connectivity Check")
		return ok && badge == zhTexts.statusFailed && tone == uischema.ToneDanger
	})

	// 3. 崩溃重启后 KV 残留 running + WaitingApproval=true：由 sessions.read/list 单轨收敛清除残留审批态并落回真实状态。
	svc.mu.Lock()
	svc.links["sess-stale"] = SpawnLink{
		ChildSessionID:  "sess-stale",
		OriginSessionID: "sess-origin",
		Title:           "Stale Link",
		Status:          "running",
		WaitingApproval: true,
		CreatedAt:       200,
	}
	svc.mu.Unlock()
	setListedRows([]map[string]any{
		{
			"id":     "sess-stale",
			"title":  "Stale Link",
			"status": "running",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-open-stale-running",
		SessionID: "sess-origin",
	}); err != nil {
		t.Fatalf("EmitHook open stale running failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "authoritative running clears stale WaitingApproval", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Stale Link")
		return ok && badge == zhTexts.statusRunning && tone == uischema.ToneInfo
	})

	setListedRows([]map[string]any{
		{
			"id":     "sess-stale",
			"title":  "Stale Link",
			"status": "done",
			"spawnedFromMeta": map[string]any{
				"sessionId": "sess-origin",
			},
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-open-stale-done",
		SessionID: "sess-origin",
	}); err != nil {
		t.Fatalf("EmitHook open stale done failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "authoritative done heals stale running link", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Stale Link")
		return ok && badge == zhTexts.statusDone && tone == uischema.ToneSuccess
	})

	// 4. 纯 ForkedFrom 会话（不在 s.links）：从 sessions.read/list 读取权威状态，
	//    且子会话触发 session.live / turn.finished 时实时刷新源会话环境区。
	setListedRows([]map[string]any{
		{
			"id":         "sess-fork-pure",
			"title":      "Pure Fork Child",
			"forkedFrom": "sess-origin",
			"status":     "done",
			"createdAt":  int64(300),
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionOpened,
		EventID:   "ev-open-fork-init",
		SessionID: "sess-origin",
	}); err != nil {
		t.Fatalf("EmitHook open fork init failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "pure fork child shows initial 已完成", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Pure Fork Child")
		return ok && badge == zhTexts.statusDone && tone == uischema.ToneSuccess
	})

	setListedRows([]map[string]any{
		{
			"id":         "sess-fork-pure",
			"title":      "Pure Fork Child",
			"forkedFrom": "sess-origin",
			"status":     "waiting",
			"createdAt":  int64(300),
		},
	})
	if err := h.EmitSessionLive(pluginapi.SessionLiveFrame{
		SessionID:    "sess-fork-pure",
		Seq:          1,
		TurnID:       "fork-turn-1",
		Phase:        pluginapi.LivePhaseWaitingApproval,
		Running:      true,
		WaitingCount: 1,
	}); err != nil {
		t.Fatalf("EmitSessionLive pure fork waiting failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "pure fork child live-refreshes parent env section to 等待审批", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Pure Fork Child")
		return ok && badge == zhTexts.statusWaiting && tone == uischema.ToneWarning
	})

	setListedRows([]map[string]any{
		{
			"id":         "sess-fork-pure",
			"title":      "Pure Fork Child",
			"forkedFrom": "sess-origin",
			"status":     "stopped",
			"createdAt":  int64(300),
		},
	})
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-fork-stopped",
		SessionID: "sess-fork-pure",
		TurnID:    "fork-turn-1",
		Outcome:   pluginapi.OutcomeCancelled,
	}); err != nil {
		t.Fatalf("EmitHook pure fork turn.finished failed: %v", err)
	}
	waitForPublishedDoc(t, h, envSurf, "pure fork child turn.finished refreshes parent env section to 已停止", func(doc uischema.Document) bool {
		badge, tone, ok := findEnvRowBadge(doc, "Pure Fork Child")
		return ok && badge == zhTexts.statusStopped && tone == uischema.ToneNeutral
	})
}

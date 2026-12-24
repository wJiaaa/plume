// worktree_collab_subsessions_collab_test.go 覆盖会话详情扩展、同伴回执同步与限流计数、
// Fork 按 ToolCallID 截断与剥离未配对 tool_use、Offer 审批队列钩子及已移除私有 report_back 拦截（零 time.Sleep）。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/subsessions"
	"plume/internal/plugin/runtime/capimpl"
)

type stubProjectsSessionOps struct {
	fakeSessionOps
	projects any
}

func (s *stubProjectsSessionOps) ListProjects(_ context.Context) (any, error) {
	return s.projects, nil
}

type noopWorktreeOps struct{}

func (noopWorktreeOps) Status(context.Context, pluginapi.WorktreeStatusRequest) (pluginapi.WorktreeStatusResponse, error) {
	return pluginapi.WorktreeStatusResponse{}, nil
}
func (noopWorktreeOps) List(context.Context, pluginapi.WorktreeListRequest) (pluginapi.WorktreeListResponse, error) {
	return pluginapi.WorktreeListResponse{}, nil
}
func (noopWorktreeOps) GetConfig(context.Context) (pluginapi.WorktreeConfigResponse, error) {
	return pluginapi.WorktreeConfigResponse{}, nil
}
func (noopWorktreeOps) SaveConfig(context.Context, pluginapi.WorktreeSaveConfigRequest) (pluginapi.WorktreeConfigResponse, error) {
	return pluginapi.WorktreeConfigResponse{}, nil
}
func (noopWorktreeOps) SetProjectPick(context.Context, pluginapi.WorktreeSetProjectPickRequest) (pluginapi.WorktreeSetProjectPickResponse, error) {
	return pluginapi.WorktreeSetProjectPickResponse{}, nil
}
func (noopWorktreeOps) Sync(context.Context, pluginapi.WorktreeSyncRequest) (pluginapi.WorktreeSyncResponse, error) {
	return pluginapi.WorktreeSyncResponse{}, nil
}
func (noopWorktreeOps) Merge(context.Context, pluginapi.WorktreeMergeRequest) (pluginapi.WorktreeMergeResponse, error) {
	return pluginapi.WorktreeMergeResponse{}, nil
}
func (noopWorktreeOps) Remove(context.Context, pluginapi.WorktreeRemoveRequest) (pluginapi.WorktreeRemoveResponse, error) {
	return pluginapi.WorktreeRemoveResponse{}, nil
}
func (noopWorktreeOps) Clean(context.Context, pluginapi.WorktreeCleanRequest) (pluginapi.WorktreeCleanResponse, error) {
	return pluginapi.WorktreeCleanResponse{}, nil
}

type noopDeliveryTimer struct{}

func (noopDeliveryTimer) Stop() bool { return true }

func TestSessionReadGetPlanCauseAndProjectFields(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)

	sess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-alpha",
		CWD:       "/repo/alpha",
		Title:     "Review Plan Session",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	noProjSess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		CWD:   "/repo/alpha",
		Title: "Scratch Session",
	})
	if err != nil {
		t.Fatalf("create scratch session: %v", err)
	}
	if err := store.SaveContext(ctx, sess.ID, session.ContextRecord{PlanMode: true}); err != nil {
		t.Fatalf("SaveContext: %v", err)
	}
	longPlan := strings.Repeat("甲", 4205)
	planRaw, _ := json.Marshal(workflow.PlanDetails{
		Title:  "Refactor Core",
		File:   "plans/refactor.md",
		Status: "approved",
		Plan:   longPlan,
		Notes:  "keep backward compat",
	})
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:    "tool_result",
			Name:    "submit_plan",
			Result:  "approved",
			Details: planRaw,
		}},
		Timestamp: 10,
	}); err != nil {
		t.Fatalf("append plan: %v", err)
	}

	causes := delivery.NewCauseTracker()
	causes.Begin(sess.ID, "turn-human", delivery.TurnCause{By: delivery.CauseHuman})
	causes.Begin(noProjSess.ID, "turn-peer", delivery.TurnCause{By: delivery.CausePeer})

	peerOps := &fakePeerOps{
		liveByID: map[string]PeerLiveInfo{
			sess.ID: {Running: true},
		},
	}
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{
		Store: store,
		SessionOps: &stubProjectsSessionOps{
			projects: []map[string]string{{"id": "proj-alpha", "name": "Plume Core"}},
		},
		PeerOps:      peerOps,
		CauseTracker: causes,
		WorktreeOps:  noopWorktreeOps{},
		CommonDirFn: func(_ context.Context, cwd string) (string, error) {
			if cwd == "/repo/alpha" {
				return "/repo/alpha/.git", nil
			}
			return "", errors.New("not a git repo")
		},
	})
	caller := testPeerCaller("plume.review")

	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", sess.ID, map[string]any{"sessionId": sess.ID})
	if err != nil {
		t.Fatalf("sessions.read/get failed: %v", err)
	}
	var got struct {
		Session struct {
			ProjectName       string `json:"projectName"`
			ApprovedPlanBody  string `json:"approvedPlanBody"`
			ApprovedPlanNotes string `json:"approvedPlanNotes"`
			CanAutoSpawn      *bool  `json:"canAutoSpawn"`
			TurnCause         string `json:"turnCause"`
			WorktreeSupported *bool  `json:"worktreeSupported"`
			PlanMode          bool   `json:"planMode"`
			Running           bool   `json:"running"`
		} `json:"session"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal get resp: %v", err)
	}
	if got.Session.ProjectName != "Plume Core" {
		t.Fatalf("projectName = %q, want Plume Core", got.Session.ProjectName)
	}
	if len([]rune(got.Session.ApprovedPlanBody)) != sessMaxApprovedPlanBody {
		t.Fatalf("approvedPlanBody runes = %d, want %d", len([]rune(got.Session.ApprovedPlanBody)), sessMaxApprovedPlanBody)
	}
	if got.Session.ApprovedPlanNotes != "keep backward compat" {
		t.Fatalf("approvedPlanNotes = %q", got.Session.ApprovedPlanNotes)
	}
	if got.Session.CanAutoSpawn == nil || !*got.Session.CanAutoSpawn || got.Session.TurnCause != string(delivery.CauseHuman) {
		t.Fatalf("unexpected human auto-spawn meta: can=%v cause=%q", got.Session.CanAutoSpawn, got.Session.TurnCause)
	}
	if got.Session.WorktreeSupported == nil || !*got.Session.WorktreeSupported {
		t.Fatalf("expected worktreeSupported=true, got %v", got.Session.WorktreeSupported)
	}
	if !got.Session.PlanMode || !got.Session.Running {
		t.Fatalf("expected planMode=true and running=true, got %+v", got.Session)
	}

	raw2, err := invokeSess(t, router, caller, pluginapi.CapSessionsRead, "get", noProjSess.ID, map[string]any{"sessionId": noProjSess.ID})
	if err != nil {
		t.Fatalf("sessions.read/get scratch failed: %v", err)
	}
	var got2 struct {
		Session struct {
			CanAutoSpawn      *bool  `json:"canAutoSpawn"`
			TurnCause         string `json:"turnCause"`
			WorktreeSupported *bool  `json:"worktreeSupported"`
		} `json:"session"`
	}
	if err := json.Unmarshal(raw2, &got2); err != nil {
		t.Fatalf("unmarshal scratch resp: %v", err)
	}
	if got2.Session.CanAutoSpawn == nil || *got2.Session.CanAutoSpawn || got2.Session.TurnCause != string(delivery.CausePeer) {
		t.Fatalf("peer turn must not allow auto spawn: %+v", got2.Session)
	}
	if got2.Session.WorktreeSupported == nil || *got2.Session.WorktreeSupported {
		t.Fatalf("scratch session without projectId must report worktreeSupported=false, got %v", got2.Session.WorktreeSupported)
	}
}

func TestPeerSessionsMarkRepliedStatsAndSideChatLabel(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	sA, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", Title: "Alpha"})
	if err != nil {
		t.Fatalf("create sA: %v", err)
	}
	sB, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1",
		Title:     "Beta",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  sA.ID,
			ToolCallID: "call-sb",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatalf("create sB: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	pacer := guard.NewPeerPacer()
	peerOps := &fakePeerOps{
		liveByID: map[string]PeerLiveInfo{
			sA.ID: {Permission: "auto"},
			sB.ID: {Permission: "auto"},
		},
	}
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		AfterFunc: func(_ time.Duration, _ func()) delivery.Timer { return noopDeliveryTimer{} },
		Ledger:    ledger,
	})
	defer hub.Close()

	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{
		Store:        store,
		CollabHub:    hub,
		LetterLedger: ledger,
		PeerPacer:    pacer,
		PeerOps:      peerOps,
	})

	// 1. side-chat 通道发信必须自动追加「（侧边聊天）」后缀，且在 pacer 记账。
	sideCaller := testPeerCaller("plume.side-chat")
	if _, err := invokeSess(t, router, sideCaller, pluginapi.CapSessionPeer, "send", sA.ID, map[string]any{
		"sessionId": sA.ID,
		"to":        sB.ID,
		"message":   "please check tests",
	}); err != nil {
		t.Fatalf("side-chat peer send failed: %v", err)
	}
	peerOps.mu.Lock()
	if len(peerOps.sentNotified) != 1 || !strings.HasSuffix(peerOps.sentNotified[0].Letter.FromLabel, "（侧边聊天）") {
		got := peerOps.sentNotified
		peerOps.mu.Unlock()
		t.Fatalf("expected side-chat FromLabel suffix, got %+v", got)
	}
	letterID := peerOps.sentNotified[0].Letter.ID
	peerOps.mu.Unlock()

	// 2. stats 返回脱敏聚合回执计数与 activePairs=1 / maxPairs=256。
	sessCaller := testPeerCaller("plume.sessions")
	statsRaw, err := invokeSess(t, router, sessCaller, pluginapi.CapSessionPeer, PeerActionStats, sA.ID, map[string]any{})
	if err != nil {
		t.Fatalf("peer stats failed: %v", err)
	}
	var statsResp PeerStatsResponse
	if err := json.Unmarshal(statsRaw, &statsResp); err != nil {
		t.Fatalf("unmarshal stats: %v", err)
	}
	if statsResp.ActivePairs != 1 || statsResp.MaxPairs != guard.PeerPairLRULimit || statsResp.Total != 1 || statsResp.Queued != 1 {
		t.Fatalf("unexpected statsResp: %+v", statsResp)
	}

	// 3. mark_replied 动作已移除；仅当 sB 将来信读入（LetterRead）并实际回信后才精准结清为 replied。
	if _, ok := ledger.Transition(letterID, delivery.LetterRead, ""); !ok {
		t.Fatalf("expected Transition(queued->read) to succeed")
	}
	_, err = invokeSess(t, router, sessCaller, pluginapi.CapSessionPeer, "mark_replied", sB.ID, map[string]any{
		"sessionId": sB.ID,
		"outcome":   "completed",
	})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)
	if rec, ok := ledger.Get(letterID); !ok || rec.Fate != delivery.LetterRead {
		t.Fatalf("rejected mark_replied must keep read fate, got %+v ok=%v", rec, ok)
	}

	if _, err := invokeSess(t, router, sessCaller, pluginapi.CapSessionPeer, "send", sB.ID, map[string]any{
		"sessionId": sB.ID,
		"to":        sA.ID,
		"message":   "tests checked ok",
	}); err != nil {
		t.Fatalf("reply send failed: %v", err)
	}
	rec, ok := ledger.Get(letterID)
	if !ok || rec.Fate != delivery.LetterReplied {
		t.Fatalf("expected letter fate=replied after actual reply send, got %+v ok=%v", rec, ok)
	}
	payload := BuildPeerLetterChangedPayload(ctx, store, rec)
	if payload.LetterID != letterID || payload.Fate != string(delivery.LetterReplied) || payload.ToLabel != "Beta" {
		t.Fatalf("unexpected BuildPeerLetterChangedPayload: %+v", payload)
	}
}

func TestForkTruncatesByToolCallIDAndStripsUnmatchedToolUse(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-fork",
		CWD:       "/repo/fork",
		Title:     "Origin",
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}

	messages := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "msg-0"}}, Timestamp: 1},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "msg-1"}}, Timestamp: 2},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "call-spawn-1", Name: "spawn_session"}}, Timestamp: 3},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "call-spawn-1", Result: "proposed"}}, Timestamp: 4},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "later-unrelated-turn"}}, Timestamp: 5},
	}
	for i, m := range messages {
		if err := store.Append(ctx, parent.ID, m); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{Store: store})
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{Store: store, CollabSubsessionOps: coord})
	caller := testSessCaller("plume.spawn-session")

	raw, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, pluginapi.SubsessionActionLaunch, parent.ID, pluginapi.SubsessionLaunchRequest{
		ParentSessionID:   parent.ID,
		Title:             "Late Approved Fork",
		ForkFromSessionID: parent.ID,
		ToolCallID:        "call-spawn-1",
	})
	if err != nil {
		t.Fatalf("fork launch failed: %v", err)
	}
	var resp pluginapi.SubsessionLaunchResponse
	if err := json.Unmarshal(raw, &resp); err != nil || !resp.OK || resp.SessionID == "" {
		t.Fatalf("unexpected launch resp: %s err=%v", raw, err)
	}

	forkedMsgs, err := store.Messages(ctx, resp.SessionID)
	if err != nil {
		t.Fatalf("read forked messages: %v", err)
	}
	if len(forkedMsgs) != 2 {
		t.Fatalf("expected 2 messages (truncated at call-spawn-1 and unmatched tool_use stripped), got %d: %+v", len(forkedMsgs), forkedMsgs)
	}
	if forkedMsgs[0].Text() != "msg-0" || forkedMsgs[1].Text() != "msg-1" {
		t.Fatalf("unexpected forked message contents: %+v", forkedMsgs)
	}
}

func TestSubsessionOfferQueueHooksAndRemovedReportBack(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", Title: "Main Origin"})
	if err != nil {
		t.Fatalf("create origin: %v", err)
	}

	var (
		mu             sync.Mutex
		pendingOffers  []subsessions.SubsessionOfferPendingRequest
		resolvedOffers []subsessions.SubsessionOfferResolvedRequest
	)
	coord := subsessions.NewDefaultCollabSubsessionCoordinator(subsessions.CollabSubsessionConfig{
		Store: store,
		OnOfferPending: func(_ context.Context, req subsessions.SubsessionOfferPendingRequest) error {
			mu.Lock()
			pendingOffers = append(pendingOffers, req)
			mu.Unlock()
			return nil
		},
		OnOfferResolved: func(_ context.Context, req subsessions.SubsessionOfferResolvedRequest) error {
			mu.Lock()
			resolvedOffers = append(resolvedOffers, req)
			mu.Unlock()
			return nil
		},
	})
	router := capimpl.New(capimpl.Config{})
	RegisterAll(router, Deps{
		Store:               store,
		CollabSubsessionOps: coord,
	})
	caller := testSessCaller("plume.spawn-session")

	// 1. 私有 report_back 动作已物理删除，调用必须返回 CodeInvalidArgument。
	_, err = invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, "report_back", origin.ID, map[string]any{
		"sessionId": origin.ID,
		"outcome":   "completed",
	})
	assertSessErrCode(t, err, pluginapi.CodeInvalidArgument)

	// 2. offer_pending 与 offer_resolved 正确回调宿主审批队列钩子。
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, subsessions.SubsessionActionOfferPending, origin.ID, subsessions.SubsessionOfferPendingRequest{
		OfferID:     "offer-1",
		ToolCallID:  "call-offer-1",
		SessionID:   origin.ID,
		Title:       "Isolate refactor",
		WaitingText: "等待确认另开会话",
	}); err != nil {
		t.Fatalf("offer_pending failed: %v", err)
	}
	if _, err := invokeSess(t, router, caller, pluginapi.CapSessionsSubsession, subsessions.SubsessionActionOfferResolved, origin.ID, subsessions.SubsessionOfferResolvedRequest{
		OfferID:   "offer-1",
		SessionID: origin.ID,
		Reason:    "accepted",
	}); err != nil {
		t.Fatalf("offer_resolved failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pendingOffers) != 1 || pendingOffers[0].OfferID != "offer-1" || len(resolvedOffers) != 1 || resolvedOffers[0].Reason != "accepted" {
		t.Fatalf("offer hooks mismatch: pending=%+v resolved=%+v", pendingOffers, resolvedOffers)
	}
}

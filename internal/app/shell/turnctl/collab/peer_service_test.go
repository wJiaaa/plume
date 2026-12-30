// peer_service_test.go 验证 L3 原生协作服务基于 L1 delivery/peer 的跨会话发现、单跳授权隔离、
// 跨工作区脱敏、ReportBack 防双份、PeerPacer 限流去重、回执隐私隔离以及 Stop/Detach 治理。
package collab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

func TestPeerListDiscoverabilityNonBotsStandaloneAndSingleHopGrants(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	// 1. 顶层会话、第三方非 bots 独立会话（Owner 非空且 ParentSessionID==""）、真子会话（隐藏）、跨项目单跳授权会话。
	topA, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-a", CWD: "/repo/a", Title: "Top A"})
	if err != nil {
		t.Fatal(err)
	}
	thirdPartyStandalone, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       "/repo/a",
		Owner:     "com.thirdparty.assistant",
		Title:     "Third-party Standalone Opt-In",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetPeerInbound(ctx, thirdPartyStandalone.ID, "mode_parity"); err != nil {
		t.Fatal(err)
	}
	thirdPartyNotOptedIn, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       "/repo/a",
		Owner:     "com.thirdparty.private",
		Title:     "Third-party Private Standalone",
	})
	if err != nil {
		t.Fatal(err)
	}
	hiddenChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		ParentID:  topA.ID,
		Owner:     "plume.subagents",
		Title:     "Hidden Child",
	})
	if err != nil {
		t.Fatal(err)
	}
	topC, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-c", CWD: "/repo/c", Title: "Cross Project C"})
	if err != nil {
		t.Fatal(err)
	}
	topB, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-b",
		CWD:       "/repo/b",
		Title:     "Cross Project B",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPeerGrants(ctx, topB.ID, []string{topC.ID}); err != nil {
		t.Fatal(err)
	}
	// A 单跳授权 B；B 授权 C，但单跳规则必须阻断 A 传递可见 C。
	if _, err := store.AddPeerGrants(ctx, topA.ID, []string{topB.ID}); err != nil {
		t.Fatal(err)
	}

	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	res, err := svc.PeerList(ctx, topA.ID, PeerListRequest{})
	if err != nil {
		t.Fatalf("PeerList failed: %v", err)
	}
	gotIDs := make([]string, 0, len(res.Items))
	for _, it := range res.Items {
		gotIDs = append(gotIDs, it.ID)
	}
	if !slices.Contains(gotIDs, thirdPartyStandalone.ID) {
		t.Fatalf("opted-in non-bots third-party standalone session must be discoverable without botsPeerOwnerID special-casing, got=%v", gotIDs)
	}
	if slices.Contains(gotIDs, thirdPartyNotOptedIn.ID) {
		t.Fatalf("non-opted-in standalone session must stay hidden, got=%v", gotIDs)
	}
	if !slices.Contains(gotIDs, topB.ID) {
		t.Fatalf("single-hop PeerGrant target B must be discoverable, got=%v", gotIDs)
	}
	if slices.Contains(gotIDs, topC.ID) {
		t.Fatalf("single-hop PeerGrant must NOT be transitive to C, got=%v", gotIDs)
	}
	if slices.Contains(gotIDs, hiddenChild.ID) {
		t.Fatalf("true child session must not be discoverable as peer, got=%v", gotIDs)
	}
}

func TestPeerReadAndSearchCrossWorkspaceRedactionAndOracleBlock(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	home, _ := os.UserHomeDir()
	secretToken := "sk-ant-api03-secretvalue1234567890abcdef"
	topB, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-b",
		CWD:       filepath.Join(home, "private-repo-b"),
		Title:     "Secret Repo " + secretToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, topB.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "Public finding with leaked token " + secretToken + " in " + filepath.Join(home, "work")}},
	}); err != nil {
		t.Fatal(err)
	}
	topA, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       "/repo/a",
		Title:     "Top A",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPeerGrants(ctx, topA.ID, []string{topB.ID}); err != nil {
		t.Fatal(err)
	}

	svc := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		CommonDirFn: func(_ context.Context, cwd string) (string, error) {
			return "", errors.New("not a git repo")
		},
	})
	t.Cleanup(svc.Close)

	// 1. 跨工作区读取必须脱敏凭据与家目录，且按原始凭据字符串检索不得命中（防脱敏前查询预言机泄露）。
	page, err := svc.PeerRead(ctx, topA.ID, PeerReadRequest{To: topB.ID})
	if err != nil {
		t.Fatalf("PeerRead failed: %v", err)
	}
	if strings.Contains(page.Title, secretToken) || strings.Contains(page.Formatted, secretToken) {
		t.Fatalf("cross-workspace PeerRead leaked secret token: title=%q formatted=%q", page.Title, page.Formatted)
	}
	oraclePage, err := svc.PeerRead(ctx, topA.ID, PeerReadRequest{To: topB.ID, Query: secretToken})
	if err != nil {
		t.Fatalf("PeerRead oracle query failed: %v", err)
	}
	if oraclePage.Returned != 0 || oraclePage.TotalMatched != 0 {
		t.Fatalf("cross-workspace query must match post-redaction text only, got=%+v", oraclePage)
	}

	// 2. PeerSearch 跨工作区搜索同样仅匹配脱敏后正文并脱敏标题。
	searchHit, err := svc.PeerSearch(ctx, topA.ID, PeerSearchRequest{Query: "Public finding"})
	if err != nil {
		t.Fatalf("PeerSearch failed: %v", err)
	}
	if len(searchHit.Hits) != 1 || strings.Contains(searchHit.Hits[0].Snippet, secretToken) || strings.Contains(searchHit.Hits[0].Title, secretToken) {
		t.Fatalf("cross-workspace PeerSearch must redact snippet & title, got=%+v", searchHit)
	}
	searchOracle, err := svc.PeerSearch(ctx, topA.ID, PeerSearchRequest{Query: secretToken})
	if err != nil {
		t.Fatalf("PeerSearch oracle query failed: %v", err)
	}
	if len(searchOracle.Hits) != 0 {
		t.Fatalf("PeerSearch must block pre-redaction secret oracle, got=%+v", searchOracle)
	}
}

func TestPeerSendReportBackGuardPacerSuffixAndReceiptPrivacy(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-a", CWD: "/repo/a", Title: "Origin"})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       "/repo/a",
		Title:     "Worker",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-spawn-1",
			Name:       "worker-1",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	bystander, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-a", CWD: "/repo/a", Title: "Bystander"})
	if err != nil {
		t.Fatal(err)
	}

	var sentLetters []delivery.PeerLetter
	now := time.Unix(1700000000, 0)
	svc := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		Clock:   func() time.Time { return now },
		PeerLiveStatuses: func(_ context.Context, ids []string) map[string]PeerLiveInfo {
			out := make(map[string]PeerLiveInfo, len(ids))
			for _, id := range ids {
				out[id] = PeerLiveInfo{Permission: "auto"}
			}
			return out
		},
		PeerOnLetterSent: func(letter delivery.PeerLetter, _ delivery.LetterReceipt) {
			sentLetters = append(sentLetters, letter)
		},
	})
	t.Cleanup(svc.Close)

	// 1. ReportBack 开启且当前轮由 origin 同伴来信唤醒（CausePeer）时，禁止 worker 再发信给 origin 防双份。
	rt.Collab.Causes().Begin(worker.ID, "turn-w1", delivery.TurnCause{By: delivery.CausePeer, SourceID: origin.ID})
	if _, err := svc.PeerSend(ctx, worker.ID, "", PeerSendRequest{To: origin.ID, Message: "duplicate report"}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ReportBack duplicate reply blocked with ErrPermissionDenied, got=%v", err)
	}

	// 2. 正常发信（含显式 FromLabelSuffix，零硬编码中文）入队并记入回执账本；同文案 30s 内重发命中去重配额。
	sendRes, err := svc.PeerSend(ctx, origin.ID, "plume.side-chat", PeerSendRequest{
		To:              worker.ID,
		Message:         "please check migration",
		FromLabelSuffix: "From side chat",
	})
	if err != nil {
		t.Fatalf("PeerSend failed: %v", err)
	}
	if sendRes.Fate != delivery.LetterQueued || len(sentLetters) != 1 || sentLetters[0].FromLabel != "Origin (From side chat)" {
		t.Fatalf("unexpected PeerSend result=%+v letters=%+v", sendRes, sentLetters)
	}
	if _, err := svc.PeerSend(ctx, origin.ID, "", PeerSendRequest{To: worker.ID, Message: "please check migration"}); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected duplicate peer message rejected with ErrQuotaExceeded, got=%v", err)
	}

	// 3. 回执隐私边界：旁观者 bystander 禁止按 letterID 窥探 origin<->worker 回执，收发双方均合法可见。
	if _, err := svc.PeerReceipts(ctx, bystander.ID, PeerReceiptsRequest{LetterIDs: []string{sendRes.LetterID}}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("bystander must be denied reading third-party receipt, got=%v", err)
	}
	recs, err := svc.PeerReceipts(ctx, origin.ID, PeerReceiptsRequest{LetterIDs: []string{sendRes.LetterID}})
	if err != nil || len(recs) != 1 || recs[0].LetterID != sendRes.LetterID {
		t.Fatalf("sender must read own receipt, got recs=%+v err=%v", recs, err)
	}
	stats := svc.PeerStats()
	if stats.Total != 1 || stats.Queued != 1 || stats.ActivePairs != 1 {
		t.Fatalf("unexpected PeerStats: %+v", stats)
	}
}

func TestPeerStopGuardsAndPeerDetachWorktreePreservesForkedFrom(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-a", CWD: "/repo/a", Title: "Origin"})
	if err != nil {
		t.Fatal(err)
	}
	sameDirChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-a",
		CWD:       "/repo/a",
		Title:     "Same CWD Child",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-1",
			Name:       "same-cwd",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	wtChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID:  "proj-a",
		CWD:        "/repo/worktrees/child-wt",
		Title:      "Isolated WT Child",
		ForkedFrom: origin.ID,
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-2",
			Name:       "wt-child",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-other",
		CWD:       "/repo/other",
		Title:     "Outsider",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddPeerGrants(ctx, outsider.ID, []string{wtChild.ID}); err != nil {
		t.Fatal(err)
	}

	var stopped atomic.Bool
	liveMap := map[string]PeerLiveInfo{
		wtChild.ID: {Running: true, ActiveTurnID: "turn-wt-1", WaitingApproval: true},
	}
	view, _ := a.EnsureSessionView(wtChild.ID)
	view.Cancel = func() { stopped.Store(true) }

	wtCoord := wt.NewCoordinator(a.DataDir)
	if err := wtCoord.Engine().Store().PutSession(wtChild.ID, wt.SessionRecord{
		Project: "proj-a",
		Root:    "/repo/worktrees/child-wt",
		CWD:     "/repo/worktrees/child-wt",
		Branch:  "plume/child-wt",
		Base:    "main",
	}); err != nil {
		t.Fatal(err)
	}

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	svc := New(Deps{
		App:           a,
		Runtime:       rt,
		Store:         store,
		Sessions:      sessCtl,
		Turns:         turnCtl,
		WorktreeCoord: wtCoord,
		PeerLiveStatuses: func(_ context.Context, ids []string) map[string]PeerLiveInfo {
			out := make(map[string]PeerLiveInfo, len(ids))
			for _, id := range ids {
				out[id] = liveMap[id]
			}
			return out
		},
	})
	t.Cleanup(svc.Close)

	// 1. 单跳授权旁观者不可停止他人派生会话。
	if _, err := svc.PeerStop(ctx, outsider.ID, PeerStopRequest{To: wtChild.ID}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("non-origin single-hop peer must be denied PeerStop, got=%v", err)
	}
	// 2. 卡人工审批态阻断 PeerStop。
	if _, err := svc.PeerStop(ctx, origin.ID, PeerStopRequest{To: wtChild.ID}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("waiting-approval child must block PeerStop with ErrPermissionDenied, got=%v", err)
	}
	// 3. TurnID 不匹配阻断 PeerStop。
	liveMap[wtChild.ID] = PeerLiveInfo{Running: true, ActiveTurnID: "turn-wt-1", WaitingApproval: false}
	if _, err := svc.PeerStop(ctx, origin.ID, PeerStopRequest{To: wtChild.ID, TurnID: "turn-stale"}); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("mismatched TurnID must fail PeerStop, got=%v", err)
	}
	// 4. 合法直属源会话停止成功（ActiveTurnID 与 turnCtl 一致时经受控取消路径停止运行中子会话）。
	liveMap[wtChild.ID] = PeerLiveInfo{Running: true, WaitingApproval: false}
	stopRes, err := svc.PeerStop(ctx, origin.ID, PeerStopRequest{To: wtChild.ID, Reason: "done"})
	if err != nil || !stopRes.Stopped || !stopped.Load() {
		t.Fatalf("expected PeerStop to cancel running child: res=%+v stopped=%v err=%v", stopRes, stopped.Load(), err)
	}

	// 5. PeerDetach：共享工作目录会话拒绝解绑；独立工作树会话允许自行解绑（to="self"），保留 ForkedFrom 并同步清理 UI 内存摘要。
	a.InsertSessionSummary(origin, 0)
	a.InsertSessionSummary(wtChild, 0)
	var popoutNotified atomic.Int32
	a.Host.NotifyPopoutWindows = func() { popoutNotified.Add(1) }
	beforeSessRev := a.SessionListRevision()
	if _, err := svc.PeerDetach(ctx, origin.ID, PeerDetachRequest{To: sameDirChild.ID}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("same-CWD spawned child must be denied PeerDetach, got=%v", err)
	}
	detachRes, err := svc.PeerDetach(ctx, wtChild.ID, PeerDetachRequest{To: "self"})
	if err != nil || detachRes.DetachedFrom != origin.ID || !detachRes.ForkedFromPreserved {
		t.Fatalf("unexpected PeerDetach result: res=%+v err=%v", detachRes, err)
	}
	afterDetach, err := store.Get(ctx, wtChild.ID)
	if err != nil || afterDetach.SpawnedFromMeta != nil || afterDetach.ForkedFrom != origin.ID {
		t.Fatalf("PeerDetach must clear SpawnedFromMeta and preserve ForkedFrom: sum=%+v err=%v", afterDetach, err)
	}
	uiSum, found := a.FindSession(wtChild.ID)
	if !found || uiSum.SpawnedFromMeta != nil || uiSum.ForkedFrom != origin.ID {
		t.Fatalf("PeerDetach must sync cleared SpawnedFromMeta to UI summary: found=%v sum=%+v", found, uiSum)
	}
	if a.SessionListRevision() <= beforeSessRev || popoutNotified.Load() == 0 {
		t.Fatalf("PeerDetach must bump session list revision and notify popout windows: rev=%d->%d popout=%d",
			beforeSessRev, a.SessionListRevision(), popoutNotified.Load())
	}
}

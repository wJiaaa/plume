// visibility_test.go 验证同伴会话的属性驱动发现规则、顶层谱系双向 BFS、单跳 PeerGrants 隔离、
// 轻治理权限守卫、目标解析与 ReportBack 防双份循环判定。
package peer

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
)

func TestDiscoverabilityAttributeDrivenForThirdPartyStandalone(t *testing.T) {
	cases := []struct {
		name string
		snap SessionSnapshot
		want bool
	}{
		{
			name: "top_level_active",
			snap: SessionSnapshot{ID: "top-1", Title: "Main"},
			want: true,
		},
		{
			name: "top_level_archived",
			snap: SessionSnapshot{ID: "top-arch", Title: "Old", Archived: true},
			want: false,
		},
		{
			name: "third_party_standalone_mode_parity",
			snap: SessionSnapshot{ID: "ext-mp", Owner: "com.acme.assistant", PeerInbound: InboundModeParity},
			want: true,
		},
		{
			name: "third_party_standalone_hold",
			snap: SessionSnapshot{ID: "ext-hold", Owner: "org.example.reviewer", PeerInbound: " HOLD "},
			want: true,
		},
		{
			name: "third_party_standalone_default_empty_rejected",
			snap: SessionSnapshot{ID: "ext-empty", Owner: "com.acme.assistant", PeerInbound: InboundDefault},
			want: false,
		},
		{
			name: "third_party_standalone_refuse_rejected",
			snap: SessionSnapshot{ID: "ext-refuse", Owner: "com.acme.assistant", PeerInbound: InboundRefuse},
			want: false,
		},
		{
			name: "third_party_standalone_accept_or_unknown_rejected",
			snap: SessionSnapshot{ID: "ext-accept", Owner: "com.acme.assistant", PeerInbound: "accept"},
			want: false,
		},
		{
			name: "third_party_standalone_archived_rejected",
			snap: SessionSnapshot{ID: "ext-arch", Owner: "com.acme.assistant", PeerInbound: InboundModeParity, Archived: true},
			want: false,
		},
		{
			name: "hidden_child_even_with_mode_parity_rejected",
			snap: SessionSnapshot{
				ID:              "child-1",
				ParentSessionID: "top-1",
				Owner:           "com.acme.assistant",
				PeerInbound:     InboundModeParity,
			},
			want: false,
		},
		{
			name: "empty_id_rejected",
			snap: SessionSnapshot{ID: "   ", Title: "No ID"},
			want: false,
		},
	}

	for _, tc := range cases {
		if got := IsDiscoverable(tc.snap); got != tc.want {
			t.Fatalf("%s: IsDiscoverable=%v want=%v (kind=%s)", tc.name, got, tc.want, tc.snap.Kind())
		}
	}

	// 验证同工作区可见性中非 Bots 第三方 Standalone 会话按属性自然发现与过滤，无需任何硬编码插件 ID。
	self := SessionSnapshot{ID: "top-main", ProjectID: "proj-1", CWD: "/repo/a", Title: "Main", UpdatedAt: 100}
	optedMP := SessionSnapshot{
		ID: "ext-mp", ProjectID: "proj-1", CWD: "/repo/a", Owner: "com.acme.partner",
		Title: "Acme Partner", PeerInbound: InboundModeParity, UpdatedAt: 200,
	}
	optedHold := SessionSnapshot{
		ID: "ext-hold", ProjectID: "proj-1", CWD: "/repo/a", Owner: "org.other.helper",
		Title: "Other Helper", PeerInbound: InboundHold, UpdatedAt: 180,
	}
	silentExt := SessionSnapshot{
		ID: "ext-silent", ProjectID: "proj-1", CWD: "/repo/a", Owner: "com.acme.partner",
		Title: "Silent Partner", UpdatedAt: 250,
	}
	refusedExt := SessionSnapshot{
		ID: "ext-refuse", ProjectID: "proj-1", CWD: "/repo/a", Owner: "com.acme.partner",
		Title: "Refused Partner", PeerInbound: InboundRefuse, UpdatedAt: 260,
	}
	child := SessionSnapshot{
		ID: "child-hidden", ProjectID: "proj-1", ParentSessionID: self.ID, Owner: "com.acme.partner",
		PeerInbound: InboundModeParity, UpdatedAt: 270,
	}
	all := []SessionSnapshot{self, optedMP, optedHold, silentExt, refusedExt, child}

	visible := VisiblePeers(context.Background(), self, all, LinkedSet(self, all), nil)
	gotIDs := make([]string, 0, len(visible))
	for _, v := range visible {
		gotIDs = append(gotIDs, v.ID)
	}
	if !slices.Equal(gotIDs, []string{"ext-mp", "ext-hold"}) {
		t.Fatalf("unexpected visible peers for third-party standalone sessions: got=%v want=[ext-mp ext-hold]", gotIDs)
	}

	// 已开启入网的第三方 Standalone 会话自身也可作为调用方发现同工作区顶层会话。
	fromStandalone := VisiblePeers(context.Background(), optedMP, all, LinkedSet(optedMP, all), nil)
	if len(fromStandalone) != 2 || fromStandalone[0].ID != "ext-hold" || fromStandalone[1].ID != "top-main" {
		t.Fatalf("opted-in standalone caller should discover peers in same workspace, got=%+v", fromStandalone)
	}
	if got := VisiblePeers(context.Background(), silentExt, all, nil, nil); len(got) != 0 {
		t.Fatalf("non-discoverable standalone caller must see no peers, got=%+v", got)
	}
}

func TestLineageBFSAndSingleHopPeerGrantsIsolation(t *testing.T) {
	ctx := context.Background()
	root := SessionSnapshot{ID: "root", ProjectID: "proj-a", CreatedAt: 1, UpdatedAt: 10, PeerGrants: []string{"ext-grant", "ext-silent"}}
	mid := SessionSnapshot{
		ID: "mid", ProjectID: "proj-b", CreatedAt: 2, UpdatedAt: 20,
		SpawnedFrom: &SpawnInfo{SessionID: "root", ToolCallID: "c1", Name: "mid-worker"},
	}
	leaf := SessionSnapshot{
		ID: "leaf", ProjectID: "proj-c", CreatedAt: 3, UpdatedAt: 30,
		SpawnedFrom: &SpawnInfo{SessionID: "mid", ToolCallID: "c2", Name: "leaf-worker"},
	}
	// ext-grant 是跨项目显式入网的第三方独立会话，且自身又持有对 second-hop 的授权与同项目邻居 neighbor。
	extGrant := SessionSnapshot{
		ID: "ext-grant", ProjectID: "proj-ext", Owner: "com.thirdparty.ops",
		PeerInbound: InboundModeParity, PeerGrants: []string{"second-hop"}, CreatedAt: 4, UpdatedAt: 40,
	}
	extSilent := SessionSnapshot{
		ID: "ext-silent", ProjectID: "proj-ext", Owner: "com.thirdparty.ops",
		PeerInbound: InboundDefault, CreatedAt: 5, UpdatedAt: 50,
	}
	neighbor := SessionSnapshot{ID: "ext-neighbor", ProjectID: "proj-ext", CreatedAt: 6, UpdatedAt: 60}
	secondHop := SessionSnapshot{ID: "second-hop", ProjectID: "proj-z", CreatedAt: 7, UpdatedAt: 70}

	all := []SessionSnapshot{root, mid, leaf, extGrant, extSilent, neighbor, secondHop}

	// 1. 双向 BFS 仅覆盖未归档顶层谱系，绝不包含 PeerGrants 或 Standalone 会话。
	linked := LinkedGroup(leaf, all)
	linkedIDs := make([]string, 0, len(linked))
	for _, s := range linked {
		linkedIDs = append(linkedIDs, s.ID)
	}
	if !slices.Equal(linkedIDs, []string{"root", "mid", "leaf"}) {
		t.Fatalf("LinkedGroup mismatch: got=%v want=[root mid leaf]", linkedIDs)
	}
	if got := LinkedGroup(extGrant, all); len(got) != 0 {
		t.Fatalf("standalone session must have empty LinkedGroup, got=%+v", got)
	}

	// 2. 单跳 PeerGrants 仅放行 root -> ext-grant（且要求目标自身可发现），严禁传递至 second-hop 或 ext-neighbor。
	linkedSet := LinkedSet(root, all)
	visible := VisiblePeers(ctx, root, all, linkedSet, nil)
	visIDs := make([]string, 0, len(visible))
	for _, s := range visible {
		visIDs = append(visIDs, s.ID)
	}
	if !slices.Equal(visIDs, []string{"mid", "leaf", "ext-grant"}) {
		t.Fatalf("VisiblePeers mismatch: got=%v want=[mid leaf ext-grant]", visIDs)
	}
	if linkedSet["ext-grant"] {
		t.Fatal("single-hop PeerGrants target must never appear in linkedSet")
	}
}

func TestVisiblePeersGitCommonDirAndLazyResolution(t *testing.T) {
	ctx := context.Background()
	self := SessionSnapshot{ID: "s1", ProjectID: "proj-same", CWD: "/repo/wt-1", UpdatedAt: 10}
	sameProj := SessionSnapshot{ID: "s2", ProjectID: "proj-same", CWD: "/repo/wt-2", UpdatedAt: 20}
	otherWT := SessionSnapshot{ID: "s3", ProjectID: "proj-wt", CWD: "/repo/wt-3", UpdatedAt: 30}
	otherRepo := SessionSnapshot{ID: "s4", ProjectID: "proj-other", CWD: "/other/repo", UpdatedAt: 40}

	// 同项目会话不应触发 commonDirFn 外部子进程调用。
	var calls atomic.Int32
	commonFn := func(_ context.Context, cwd string) (string, error) {
		calls.Add(1)
		switch cwd {
		case "/repo/wt-1", "/repo/wt-3":
			return "/repo/.git", nil
		default:
			return "/other/.git", nil
		}
	}

	onlySame := VisiblePeers(ctx, self, []SessionSnapshot{self, sameProj}, nil, commonFn)
	if len(onlySame) != 1 || onlySame[0].ID != "s2" {
		t.Fatalf("expected same-project peer s2, got=%+v", onlySame)
	}
	if calls.Load() != 0 {
		t.Fatalf("same-project visibility must not invoke commonDirFn, got %d calls", calls.Load())
	}

	// 跨项目但同 Git common-dir 的 worktree 应可见，不同仓库不可见。
	all := []SessionSnapshot{self, sameProj, otherWT, otherRepo}
	vis := VisiblePeers(ctx, self, all, nil, commonFn)
	gotIDs := []string{}
	for _, s := range vis {
		gotIDs = append(gotIDs, s.ID)
	}
	if !slices.Equal(gotIDs, []string{"s3", "s2"}) {
		t.Fatalf("expected [s3 s2] (updatedAt desc), got=%v", gotIDs)
	}
	if !SameWorkspace(ctx, self, otherWT, commonFn) || SameWorkspace(ctx, self, otherRepo, commonFn) {
		t.Fatal("SameWorkspace git common-dir check mismatch")
	}
}

func TestGovernanceBlocksPeerGrantsAndPeerTriggeredTurns(t *testing.T) {
	origin := SessionSnapshot{ID: "origin", PeerGrants: []string{"granted-spawn", "granted-top"}}
	directSpawn := SessionSnapshot{
		ID:          "direct-spawn",
		SpawnedFrom: &SpawnInfo{SessionID: "origin", ToolCallID: "call-1", Name: "worker"},
	}
	manualFork := SessionSnapshot{
		ID:          "manual-fork",
		SpawnedFrom: &SpawnInfo{SessionID: "origin", Name: "manual"},
	}
	grantedSpawn := SessionSnapshot{
		ID:          "granted-spawn",
		SpawnedFrom: &SpawnInfo{SessionID: "someone-else", ToolCallID: "call-2", Name: "foreign-worker"},
	}
	grantedTop := SessionSnapshot{ID: "granted-top", Title: "Granted Peer"}

	isolatedCheckout := CheckoutInfo{
		OriginCWD:          "/repo/main",
		TargetCWD:          "/repo/.worktrees/wt-1",
		TargetWorktreeRoot: "/repo/.worktrees/wt-1",
		TargetWorktreeCWD:  "/repo/.worktrees/wt-1",
	}
	sharedCheckout := CheckoutInfo{
		OriginCWD:          "/repo/main",
		TargetCWD:          "/repo/main",
		TargetWorktreeRoot: "/repo/main",
		TargetWorktreeCWD:  "/repo/main",
	}

	// CanStop：仅直属来源非 peer 轮次放行；PeerGrants 绝不授权 stop。
	if err := CanStop(origin, directSpawn, false); err != nil {
		t.Fatalf("direct origin stop should succeed, got %v", err)
	}
	if err := CanStop(origin, directSpawn, true); !errors.Is(err, ErrGovernancePeerTriggered) {
		t.Fatalf("peer-triggered stop must fail with ErrGovernancePeerTriggered, got %v", err)
	}
	if err := CanStop(origin, grantedSpawn, false); !errors.Is(err, ErrNotDirectOrigin) {
		t.Fatalf("PeerGrants must never grant stop over foreign spawn, got %v", err)
	}
	if err := CanStop(origin, grantedTop, false); !errors.Is(err, ErrNotDirectOrigin) {
		t.Fatalf("PeerGrants must never grant stop over top peer, got %v", err)
	}

	// CanDetach：直属来源或目标自身（隔离 worktree + 工具派生）放行；手动分叉、共享目录、PeerGrants 均拒绝。
	if err := CanDetach(origin, directSpawn, false, isolatedCheckout); err != nil {
		t.Fatalf("direct origin detach should succeed, got %v", err)
	}
	if err := CanDetach(directSpawn, directSpawn, false, isolatedCheckout); err != nil {
		t.Fatalf("self detach should succeed, got %v", err)
	}
	if err := CanDetach(origin, directSpawn, true, isolatedCheckout); !errors.Is(err, ErrGovernancePeerTriggered) {
		t.Fatalf("peer-triggered detach must fail, got %v", err)
	}
	if err := CanDetach(origin, manualFork, false, isolatedCheckout); !errors.Is(err, ErrManualForkDetach) {
		t.Fatalf("manual fork detach must fail, got %v", err)
	}
	if err := CanDetach(origin, directSpawn, false, sharedCheckout); !errors.Is(err, ErrSharedCheckoutDetach) {
		t.Fatalf("shared checkout detach must fail, got %v", err)
	}
	if err := CanDetach(origin, grantedSpawn, false, isolatedCheckout); !errors.Is(err, ErrNotDirectOrigin) {
		t.Fatalf("PeerGrants must never grant detach over foreign spawn, got %v", err)
	}
	if err := CanDetach(origin, grantedTop, false, isolatedCheckout); !errors.Is(err, ErrNotSpawned) {
		t.Fatalf("detach over non-spawned PeerGrants target must fail, got %v", err)
	}
}

func TestResolveTargetFilterAndSelfContext(t *testing.T) {
	origin := SessionSnapshot{ID: "sess-origin-0001", Title: "Origin Workspace"}
	peerA := SessionSnapshot{
		ID:          "sess-alpha-1111",
		Title:       "Alpha Design",
		SpawnedFrom: &SpawnInfo{SessionID: origin.ID, Name: "designer", ReportBack: true},
	}
	peerB := SessionSnapshot{ID: "sess-alpha-2222", Title: "Alpha Review"}
	visible := []SessionSnapshot{peerA, peerB}

	if _, err := ResolveTarget("   ", visible); !errors.Is(err, ErrEmptyTarget) {
		t.Fatalf("empty query must return ErrEmptyTarget, got %v", err)
	}
	if hit, err := ResolveTarget("designer [sess-alpha-1111]", visible); err != nil || hit.ID != peerA.ID {
		t.Fatalf("bracket ref resolve failed: hit=%+v err=%v", hit, err)
	}
	if hit, err := ResolveTarget("DESIGNER", visible); err != nil || hit.ID != peerA.ID {
		t.Fatalf("case-insensitive spawn name resolve failed: hit=%+v err=%v", hit, err)
	}
	if hit, err := ResolveTarget("alpha review", visible); err != nil || hit.ID != peerB.ID {
		t.Fatalf("exact title resolve failed: hit=%+v err=%v", hit, err)
	}
	if hit, err := ResolveTarget("sess-alpha-2", visible); err != nil || hit.ID != peerB.ID {
		t.Fatalf("id prefix resolve failed: hit=%+v err=%v", hit, err)
	}
	if _, err := ResolveTarget("alpha", visible); !errors.Is(err, ErrAmbiguousTarget) {
		t.Fatalf("ambiguous prefix must return ErrAmbiguousTarget, got %v", err)
	}
	if _, err := ResolveTarget("missing-peer", visible); !errors.Is(err, ErrTargetNotFound) {
		t.Fatalf("missing peer must return ErrTargetNotFound, got %v", err)
	}

	terms := SplitQueryTerms("DESIGNER alpha")
	if !MatchesFilter(peerA, terms) || MatchesFilter(peerB, terms) {
		t.Fatal("MatchesFilter mismatch")
	}

	selfCtx := BuildSelfContext(peerA, []SessionSnapshot{origin, peerA}, "feat/design")
	if selfCtx.OriginID != origin.ID || selfCtx.OriginTitle != origin.Title || !selfCtx.ReportBack || selfCtx.WorktreeBranch != "feat/design" {
		t.Fatalf("unexpected SelfContext: %+v", selfCtx)
	}
}

func TestReportBackLoopGuard(t *testing.T) {
	spawned := SessionSnapshot{
		ID:          "worker-1",
		SpawnedFrom: &SpawnInfo{SessionID: "origin-1", ReportBack: true},
	}
	callInSpawned := SessionSnapshot{
		ID:          "worker-2",
		SpawnedFrom: &SpawnInfo{SessionID: "origin-1", ReportBack: true, CallIn: "side-1"},
	}
	noReport := SessionSnapshot{
		ID:          "worker-3",
		SpawnedFrom: &SpawnInfo{SessionID: "origin-1", ReportBack: false},
	}

	if !ShouldBlockReportBackReply(spawned, "origin-1", TurnContext{CauseBy: CausePeer, CauseSourceID: "origin-1"}) {
		t.Fatal("peer-triggered turn from origin must block duplicate reply to origin")
	}
	if !ShouldBlockReportBackReply(spawned, "origin-1", TurnContext{CauseBy: CausePeer}) {
		t.Fatal("peer-triggered turn with empty source must block duplicate reply to origin")
	}
	if !ShouldBlockReportBackReply(spawned, "origin-1", TurnContext{CauseBy: "human", ReadFromSenders: []string{"other", "origin-1"}}) {
		t.Fatal("turn that read letter from origin mid-turn must block duplicate reply to origin")
	}
	if ShouldBlockReportBackReply(spawned, "other-peer", TurnContext{CauseBy: CausePeer, CauseSourceID: "origin-1"}) {
		t.Fatal("sending to non-origin peer must not be blocked")
	}
	if ShouldBlockReportBackReply(callInSpawned, "origin-1", TurnContext{CauseBy: CausePeer, CauseSourceID: "origin-1"}) {
		t.Fatal("callIn-routed spawn should not be blocked by direct origin reportBack guard")
	}
	if ShouldBlockReportBackReply(noReport, "origin-1", TurnContext{CauseBy: CausePeer, CauseSourceID: "origin-1"}) {
		t.Fatal("spawn without ReportBack must not be blocked")
	}
}

// letter_store_test.go 验证 Mode Parity fail-closed 策略矩阵、letters.db 重启收敛与 RecordsTail(16) 幂等去重、
// Claim TOCTOU 权限升档拦截、非血缘会话跨会话因果链 10 轮熔断与审批放行/拒收/重判闭环。
package delivery

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestDecideInboundMatrixFailClosed(t *testing.T) {
	cases := []struct {
		name        string
		policy      InboundPolicy
		fromMode    string
		toMode      string
		wantVerdict InboundVerdict
	}{
		// 默认 "" 与 mode_parity：仅 to==bypass && from!=bypass 扣留，其余放行。
		{"default_ask_to_ask", InboundPolicyDefault, "ask", "ask", VerdictQueue},
		{"default_ask_to_auto", InboundPolicyDefault, "ask", "auto", VerdictQueue},
		{"default_auto_to_ask", InboundPolicyDefault, "auto", "ask", VerdictQueue},
		{"default_auto_to_auto", InboundPolicyDefault, "auto", "auto", VerdictQueue},
		{"default_bypass_to_ask", InboundPolicyDefault, "bypass", "ask", VerdictQueue},
		{"default_bypass_to_auto", InboundPolicyDefault, "bypass", "auto", VerdictQueue},
		{"default_bypass_to_bypass", InboundPolicyDefault, "bypass", "bypass", VerdictQueue},
		{"parity_ask_to_bypass_awaits", InboundPolicyModeParity, "ask", "bypass", VerdictAwait},
		{"parity_auto_to_bypass_awaits", InboundPolicyModeParity, "auto", "bypass", VerdictAwait},

		// fail-closed：未知/空（含历史 "full"）toMode 视同 bypass，未知/空 fromMode 视同 ask。
		{"failclosed_unknown_to_from_auto", InboundPolicyModeParity, "auto", "", VerdictAwait},
		{"failclosed_unknown_to_from_bogus", InboundPolicyModeParity, "bogus", "bogus", VerdictAwait},
		{"failclosed_unknown_from_to_bypass", InboundPolicyModeParity, "", "bypass", VerdictAwait},
		{"failclosed_legacy_full_from_to_bypass", InboundPolicyModeParity, "full", "bypass", VerdictAwait},
		{"failclosed_legacy_full_to_from_auto", InboundPolicyModeParity, "auto", "full", VerdictAwait},
		{"failclosed_unknown_to_from_bypass_allowed", InboundPolicyModeParity, "bypass", "", VerdictQueue},

		// 显式收紧策略：hold / refuse，以及非法或退役取值（含 accept）一律 fail-closed -> hold。
		{"retired_accept_failclosed_hold", InboundPolicy("accept"), "ask", "bypass", VerdictAwait},
		{"hold_blocks_even_bypass_to_ask", InboundPolicyHold, "bypass", "ask", VerdictAwait},
		{"refuse_rejects_even_bypass_to_ask", InboundPolicyRefuse, "bypass", "ask", VerdictRefuse},
		{"unknown_policy_failclosed_hold", InboundPolicy("unknown"), "bypass", "ask", VerdictAwait},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := DecideInbound(tc.policy, tc.fromMode, tc.toMode)
			if v != tc.wantVerdict {
				t.Fatalf("DecideInbound(%q, %q, %q) = %s, want %s",
					tc.policy, tc.fromMode, tc.toMode, v, tc.wantVerdict)
			}
		})
	}
}

func TestLetterStoreCrashConvergenceAndRecordsTailDedup(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestSessionStore(t)
	sA, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sB, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. 打开 letters.db，写入多种状态（含 1 封已写进 sessions.db 但未 Ack 的崩溃窗口信件 + 505 封终态信）。
	ledger1, rehydrated1, err := OpenLetterLedger(dataDir)
	if err != nil || len(rehydrated1) != 0 {
		t.Fatalf("首次建库应成功且零恢复项：rehydrated=%d err=%v", len(rehydrated1), err)
	}
	lCrashWritten := PeerLetter{
		ID:            "let-crash-written",
		FromSessionID: sA.ID,
		FromLabel:     "源会话",
		FromMode:      "auto",
		ToSessionID:   sB.ID,
		Text:          "落盘后 Ack 前崩溃的来信",
	}
	lQueuedNew := PeerLetter{
		ID:            "let-queued-new",
		FromSessionID: sA.ID,
		FromLabel:     "源会话",
		FromMode:      "auto",
		ToSessionID:   sB.ID,
		Text:          "重启前尚未落盘的来信",
	}
	lAwaiting := PeerLetter{
		ID:            "let-awaiting",
		FromSessionID: sA.ID,
		FromLabel:     "源会话",
		FromMode:      "ask",
		ToSessionID:   sB.ID,
		Text:          "等待人工审批的升权来信",
	}
	if _, err := ledger1.Record(lCrashWritten, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger1.Record(lQueuedNew, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger1.Record(lAwaiting, LetterAwaiting, "mode_parity"); err != nil {
		t.Fatal(err)
	}
	// 写入 505 条终态记录验证重启裁剪至 500 条。
	for i := range FatesKept + 5 {
		if _, err := ledger1.Record(PeerLetter{
			ID:            fmt.Sprintf("term-%04d", i),
			FromSessionID: sA.ID,
			ToSessionID:   sB.ID,
			Text:          "done",
		}, LetterRefused, "refused_by_policy"); err != nil {
			t.Fatalf("record terminal #%d failed: %v", i, err)
		}
	}
	// 模拟崩溃窗口：lCrashWritten 已经落盘 sessions.db，但 letters.db 仍停留在 LetterQueued。
	preBatch := Batch{SessionID: sB.ID, Items: []ReadyItem{{Kind: ReadyLetter, Letter: &lCrashWritten}}}
	preBatch.RebuildText()
	if _, err := store.AppendRecord(ctx, sB.ID, preBatch.Record(false, time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := ledger1.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. 重启重开 letters.db：验证 queued -> held("restarted")、awaiting 原样保留不进 rehydrated、终态裁剪 <= 500。
	ledger2, rehydrated2, err := OpenLetterLedger(dataDir)
	if err != nil {
		t.Fatalf("重开 letters.db 失败：%v", err)
	}
	defer func() { _ = ledger2.Close() }()

	if len(rehydrated2) != 2 {
		t.Fatalf("重启收敛应仅恢复 2 封 held 来信（不得包含 awaiting）：got=%d", len(rehydrated2))
	}
	if rec, ok := ledger2.Get(lCrashWritten.ID); !ok || rec.Fate != LetterHeld || rec.Reason != "restarted" {
		t.Fatalf("queued 来信重启后应收敛为 held(restarted)：ok=%v rec=%+v", ok, rec)
	}
	if rec, ok := ledger2.Get(lAwaiting.ID); !ok || rec.Fate != LetterAwaiting {
		t.Fatalf("awaiting 来信重启后必须保持 LetterAwaiting：ok=%v rec=%+v", ok, rec)
	}
	if awaiting := ledger2.AwaitingForSession(sB.ID); len(awaiting) != 1 || awaiting[0].Letter.ID != lAwaiting.ID {
		t.Fatalf("AwaitingForSession 异常：%+v", awaiting)
	}
	if ledger2.Len() > FatesKept+3 {
		t.Fatalf("非未决记录应裁剪至 %d 条以内，总条数 got=%d", FatesKept, ledger2.Len())
	}

	// 3. Rehydrate 装入 Hub（不触发唤醒），随后人类轮首 ClaimTurnStart + InjectBatch：
	// lCrashWritten 命中 store.RecordsTail(16) 去重跳过重复写库，lQueuedNew 正常写库，两者皆 Ack 迁至 LetterRead。
	causes := NewCauseTracker()
	causes.Begin(sB.ID, "turn-after-restart", TurnCause{By: CauseHuman})
	woke := false
	hub := NewCollabHub(CollabHubOptions{
		Ledger: ledger2,
		Causes: causes,
		OnWake: func(string, ReadyKind) { woke = true },
	})
	defer hub.Close()
	hub.Rehydrate(rehydrated2)
	// 幂等重复 Rehydrate 不得产生重复项。
	hub.Rehydrate(rehydrated2)
	if woke || hub.ReadyCount(sB.ID) != 0 {
		t.Fatalf("Rehydrate 绝不得触发自动唤醒或进入 ready：woke=%v ready=%d", woke, hub.ReadyCount(sB.ID))
	}

	claimed, ok := hub.Claim(sB.ID, ClaimTurnStart, InboundPolicyModeParity, "auto")
	if !ok || len(claimed.Items) != 2 {
		t.Fatalf("ClaimTurnStart 应取出 2 封重启保信（不包含 awaiting）：ok=%v len=%d", ok, len(claimed.Items))
	}
	rec, seq, err := InjectBatch(ctx, store, hub, claimed, false)
	if err != nil || seq != 1 {
		t.Fatalf("InjectBatch 应仅追加 1 条去重后的新记录（seq=1）：seq=%d err=%v", seq, err)
	}
	if rec.Peer == nil || len(rec.Peer.Letters) != 1 || rec.Peer.Letters[0].LetterID != lQueuedNew.ID {
		t.Fatalf("去重后新落盘记录应仅包含 lQueuedNew：%+v", rec.Peer)
	}
	allRecs, err := store.Records(ctx, sB.ID)
	if err != nil || len(allRecs) != 2 {
		t.Fatalf("sessions.db 总记录数应严格为 2（零重复写库），got=%d err=%v", len(allRecs), err)
	}
	for _, id := range []string{lCrashWritten.ID, lQueuedNew.ID} {
		if got, _ := ledger2.Get(id); got.Fate != LetterRead {
			t.Fatalf("来信 %s 注入并去重后必须 Ack 为 LetterRead，got=%s", id, got.Fate)
		}
	}
	// MarkRepliedForReadLetters 仅结算 LetterRead，绝不误标 awaiting。
	repliedCount := ledger2.MarkRepliedForReadLetters(sB.ID, sA.ID, nil, "rep-1")
	if repliedCount != 2 {
		t.Fatalf("应仅结算 2 封已读来信，got=%d", repliedCount)
	}
	if got, _ := ledger2.Get(lAwaiting.ID); got.Fate != LetterAwaiting {
		t.Fatalf("awaiting 未读来信绝不得被误标为 replied，got=%s", got.Fate)
	}
	// 终态禁止非法跳变。
	if _, illegal := ledger2.Transition(lQueuedNew.ID, LetterHeld, "bad"); illegal {
		t.Fatal("已回复终态绝不允许非法回退至 LetterHeld")
	}

	// 4. PruneOrphans 仅清理已删会话的启动存量记录，不影响启动后新登记记录。
	postStartup := PeerLetter{ID: "let-post-startup", FromSessionID: sA.ID, ToSessionID: "sess-new", Text: "fresh"}
	if _, err := ledger2.Record(postStartup, LetterAwaiting, "hold"); err != nil {
		t.Fatal(err)
	}
	pruned := ledger2.PruneOrphans(map[string]bool{sA.ID: true}) // sB 已删除
	if pruned == 0 {
		t.Fatal("PruneOrphans 应结清发往已删会话 sB 的存量待审来信")
	}
	if got, _ := ledger2.Get(lAwaiting.ID); got.Fate != LetterClosed || got.Reason != "session_deleted" {
		t.Fatalf("已删收件会话的存量 awaiting 来信应结清为 LetterClosed(session_deleted)：%+v", got)
	}
	if got, _ := ledger2.Get(postStartup.ID); got.Fate != LetterAwaiting {
		t.Fatalf("启动后新建会话的来信绝不得被 PruneOrphans 误清：%+v", got)
	}
}

func TestClaimParityRecheckBlocksMidFlightUpgradeToBypass(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 24, 17, 0, 0, 0, time.UTC))
	coord := NewCoordinator(CoordinatorOptions{
		Clock: clk.Now,
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
		},
	})
	defer coord.Close()

	// 1. 发信时双端均为 auto，DecideInbound 判定 VerdictQueue 并进入 Hub（未人工审批，Trusted=false）。
	verdict := DecideInbound(InboundPolicyModeParity, "auto", "auto")
	if verdict != VerdictQueue {
		t.Fatalf("auto->auto 应放行：v=%s", verdict)
	}
	ltr := PeerLetter{
		ID:            "let-toctou-1",
		FromSessionID: "sess-low",
		FromLabel:     "低权会话",
		FromMode:      "auto",
		ToSessionID:   "sess-target",
		Text:          "请执行命令",
	}
	if _, err := coord.Hub().Submit(ltr, verdict, ""); err != nil {
		t.Fatalf("Submit 失败：%v", err)
	}
	clk.Advance(BackgroundCoalesceWindow)

	// 2. 400ms 窗口内收件会话被用户切至 bypass 档：Claim 实时复核必须剥离并转入 awaiting("mode_upgraded")！
	if _, ok := coord.Hub().Claim("sess-target", ClaimWake, InboundPolicyModeParity, "bypass"); ok {
		t.Fatal("收件方已切至 bypass 档时，未受信 auto 来信绝不得经 Claim 放行")
	}
	rec, ok := coord.Ledger().Get(ltr.ID)
	if !ok || rec.Fate != LetterAwaiting || rec.Reason != "mode_upgraded" {
		t.Fatalf("TOCTOU 拦截后账本必须迁至 LetterAwaiting(mode_upgraded)：ok=%v rec=%+v", ok, rec)
	}
	// 物理分池不变量：用户在 bypass 会话发普通消息触发 ClaimTurnStart，绝不能顺带排空 awaiting 来信！
	if _, leaked := coord.Hub().Claim("sess-target", ClaimTurnStart, InboundPolicyModeParity, "bypass"); leaked {
		t.Fatal("awaiting 来信物理不进 held，ClaimTurnStart 绝不得泄露未审批来信")
	}

	// 3. 人工点放行（ApproveLetter 设置 Trusted=true 并重新入队）后，bypass 档 Claim 应正常放行。
	approved, ok := coord.ApproveLetter(ltr.ID)
	if !ok || !approved.Trusted {
		t.Fatalf("ApproveLetter 应将来信标记 Trusted=true 并迁至 LetterQueued：ok=%v ltr=%+v", ok, approved)
	}
	clk.Advance(BackgroundCoalesceWindow)
	claimed, ok := coord.Hub().Claim("sess-target", ClaimWake, InboundPolicyModeParity, "bypass")
	if !ok || len(claimed.Items) != 1 || claimed.Items[0].Letter.ID != ltr.ID {
		t.Fatalf("人工放行后 Trusted=true 来信应顺利通过 bypass 档 Claim：ok=%v items=%+v", ok, claimed.Items)
	}

	// 4. 另验证收件方切降档触发 RejudgeAwaiting 自动放行，以及 200 封未决上限硬拦。
	ltr2 := PeerLetter{
		ID:            "let-rejudge-1",
		FromSessionID: "sess-low",
		FromMode:      "ask",
		ToSessionID:   "sess-target",
		Text:          "降档后可自动放行",
	}
	if _, err := coord.Hub().Submit(ltr2, VerdictAwait, "mode_parity"); err != nil {
		t.Fatal(err)
	}
	promoted := coord.RejudgeAwaiting("sess-target", InboundPolicyModeParity, "auto")
	if len(promoted) != 1 || promoted[0].ID != ltr2.ID {
		t.Fatalf("切回 auto 后 RejudgeAwaiting 应自动放行 ltr2：%+v", promoted)
	}
	// 200 封未决上限验证。
	for i := range MaxPendingLettersPerRecipient {
		if _, err := coord.Hub().Submit(PeerLetter{
			ID:            fmt.Sprintf("cap-pend-%03d", i),
			FromSessionID: "sess-low",
			FromMode:      "ask",
			ToSessionID:   "sess-inbox-cap",
			Text:          "fill",
		}, VerdictAwait, "hold"); err != nil {
			t.Fatalf("第 %d 封未决应成功：%v", i+1, err)
		}
	}
	refRec, capErr := coord.Hub().Submit(PeerLetter{
		ID:            "cap-pend-overflow",
		FromSessionID: "sess-low",
		FromMode:      "ask",
		ToSessionID:   "sess-inbox-cap",
		Text:          "overflow",
	}, VerdictQueue, "")
	if !errors.Is(capErr, ErrRecipientInboxFull) || refRec.Fate != LetterRefused || refRec.Reason != "inbox_full" {
		t.Fatalf("第 201 封未决必须返回 ErrRecipientInboxFull 并记为 LetterRefused(inbox_full)：err=%v rec=%+v", capErr, refRec)
	}
}

func TestChainQuotaAcrossNonLineagePeers(t *testing.T) {
	clk := newFakeClock(time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC))
	var (
		mu       sync.Mutex
		hitSids  []string
		wakeSids []string
	)
	coord := NewCoordinator(CoordinatorOptions{
		Clock: clk.Now,
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
			OnWake: func(sid string, _ ReadyKind) {
				mu.Lock()
				wakeSids = append(wakeSids, sid)
				mu.Unlock()
			},
			OnAutoWakeLimitHit: func(sid string) {
				mu.Lock()
				hitSids = append(hitSids, sid)
				mu.Unlock()
			},
		},
	})
	defer coord.Close()

	// 两个无派生血缘的独立顶层会话 sess-a <-> sess-b 共享人类轮签发的同一 Chain 令牌互相发信乒乓。
	humanCause := coord.BeginTurn("sess-a", "t-human-1", TurnCause{By: CauseHuman})
	chain := humanCause.Chain
	if chain == "" {
		t.Fatal("人类轮必须自动签发非空 Chain 令牌")
	}

	// 前 10 次跨会话自动唤醒（A 醒 5 次、B 醒 5 次，任一单会话均未满 10）全部放行。
	for i := range AutoWakeLimit {
		from, to := "sess-a", "sess-b"
		if i%2 == 1 {
			from, to = "sess-b", "sess-a"
		}
		ltr := PeerLetter{
			ID:            fmt.Sprintf("ping-%02d", i+1),
			FromSessionID: from,
			FromMode:      "auto",
			ToSessionID:   to,
			Text:          fmt.Sprintf("turn %d", i+1),
			Chain:         chain,
		}
		if _, err := coord.Hub().Submit(ltr, VerdictQueue, ""); err != nil {
			t.Fatalf("Submit #%d 失败：%v", i+1, err)
		}
		clk.Advance(BackgroundCoalesceWindow)
		claimed, ok := coord.Hub().Claim(to, ClaimWake, InboundPolicyModeParity, "auto")
		if !ok {
			t.Fatalf("链内第 %d 次跨会话唤醒应成功", i+1)
		}
		if wc := claimed.WakeCause(); wc.Chain != chain {
			t.Fatalf("WakeCause 必须沿链传播 Chain=%q，got=%q", chain, wc.Chain)
		}
		coord.Hub().Ack(claimed)
	}

	// 第 11 次跨会话唤醒触达链级 10 轮上限 -> 转入 held("chain_quota") 并触发 OnAutoWakeLimitHit。
	ltr11 := PeerLetter{
		ID:            "ping-11",
		FromSessionID: "sess-a",
		FromMode:      "auto",
		ToSessionID:   "sess-b",
		Text:          "should hit chain quota",
		Chain:         chain,
	}
	if _, err := coord.Hub().Submit(ltr11, VerdictQueue, ""); err != nil {
		t.Fatal(err)
	}
	clk.Advance(BackgroundCoalesceWindow)
	if coord.Hub().ReadyCount("sess-b") != 0 {
		t.Fatalf("第 11 次链内唤醒不得进入 ready，got=%d", coord.Hub().ReadyCount("sess-b"))
	}
	if rec, _ := coord.Ledger().Get(ltr11.ID); rec.Fate != LetterHeld || rec.Reason != "chain_quota" {
		t.Fatalf("超链配额来信必须转入 LetterHeld(chain_quota)：%+v", rec)
	}
	mu.Lock()
	gotHits := append([]string(nil), hitSids...)
	mu.Unlock()
	if len(gotHits) != 1 || gotHits[0] != "sess-b" {
		t.Fatalf("应恰好触发 1 次 OnAutoWakeLimitHit(sess-b)，got=%v", gotHits)
	}

	// 人类在 sess-a 发新消息签发全新 Chain 令牌 -> 自动唤醒配额自然重置，跨会话通信立即恢复。
	newCause := coord.BeginTurn("sess-a", "t-human-2", TurnCause{By: CauseHuman})
	if newCause.Chain == "" || newCause.Chain == chain {
		t.Fatalf("人类新发言必须签发全新 Chain：old=%q new=%q", chain, newCause.Chain)
	}
	ltrFresh := PeerLetter{
		ID:            "ping-fresh-chain",
		FromSessionID: "sess-a",
		FromMode:      "auto",
		ToSessionID:   "sess-b",
		Text:          "new chain",
		Chain:         newCause.Chain,
	}
	if _, err := coord.Hub().Submit(ltrFresh, VerdictQueue, ""); err != nil {
		t.Fatal(err)
	}
	clk.Advance(BackgroundCoalesceWindow)
	if _, ok := coord.Hub().Claim("sess-b", ClaimWake, InboundPolicyModeParity, "auto"); !ok {
		t.Fatal("新因果链下跨会话唤醒应恢复放行")
	}

	// 校验无空指针且记录了有效唤醒。
	mu.Lock()
	totalWakes := len(wakeSids)
	mu.Unlock()
	if totalWakes < AutoWakeLimit+1 {
		t.Fatalf("预期至少 %d 次唤醒，got=%d", AutoWakeLimit+1, totalWakes)
	}
}

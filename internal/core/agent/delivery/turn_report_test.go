// turn_report_test.go 验证多封来信批次记录构造、先落盘后 Ack 协议、宿主轮末派生回传唤醒、
// 兄弟聚批超时/审批即时释放以及未归子任务 CarryWake 顺延机制。
package delivery

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func openTestSessionStore(t *testing.T) *session.Store {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open test store failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestBatchRecordCarriesMultiplePeerLetters(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	l1 := PeerLetter{
		ID:            "let-1",
		FromSessionID: "sess-fe",
		FromLabel:     "前端联调",
		ToSessionID:   "sess-target",
		Text:          "接口字段已对齐",
		Chain:         "chain-alpha",
	}
	l2 := PeerLetter{
		ID:            "let-2",
		FromSessionID: "sess-be",
		FromLabel:     "后端接口",
		ToSessionID:   "sess-target",
		Text:          "迁移脚本已就绪",
		Chain:         "chain-beta",
	}

	// 1. 纯多封来信批次：Synthetic=true，Peer.Letters 完整保留双发件人，Delivery=nil，WakeCause 为 CausePeer。
	peerBatch := Batch{
		SessionID: "sess-target",
		Items: []ReadyItem{
			{Kind: ReadyLetter, Letter: &l1},
			{Kind: ReadyLetter, Letter: &l2},
		},
	}
	peerBatch.RebuildText()
	rec := peerBatch.Record(true, now)
	if !rec.Message.Synthetic || !rec.Message.MidTurn || rec.Message.Timestamp != now.UnixMilli() {
		t.Fatalf("批次消息标记不符：%+v", rec.Message)
	}
	if rec.Origin != "peer" || rec.Delivery != nil {
		t.Fatalf("纯来信批次应仅设 Origin=peer 且 Delivery=nil：origin=%q delivery=%+v", rec.Origin, rec.Delivery)
	}
	if rec.Peer == nil || len(rec.Peer.Letters) != 2 {
		t.Fatalf("Peer.Letters 必须完整保留 2 封来信：%+v", rec.Peer)
	}
	if rec.Peer.Letters[0] != (session.RecordPeerLetter{LetterID: "let-1", FromSessionID: "sess-fe", FromLabel: "前端联调"}) ||
		rec.Peer.Letters[1] != (session.RecordPeerLetter{LetterID: "let-2", FromSessionID: "sess-be", FromLabel: "后端接口"}) {
		t.Fatalf("Peer.Letters 内容顺序不符：%+v", rec.Peer.Letters)
	}
	if !IsAutomatedText(rec.Message.Text()) || !strings.Contains(rec.Message.Text(), "接口字段已对齐") || !strings.Contains(rec.Message.Text(), "迁移脚本已就绪") {
		t.Fatalf("批次正文应带自动化抬头并含全部来信正文：%q", rec.Message.Text())
	}
	cause := peerBatch.WakeCause()
	if cause.By != CausePeer || cause.SourceID != "sess-fe" || cause.Chain != "chain-alpha" {
		t.Fatalf("纯来信批次 WakeCause 应取首封发件人与链令牌：%+v", cause)
	}

	// 2. 混合批次（子任务回报 + 2 封来信）：同时填充 Delivery 与 Peer.Letters，WakeCause 按优先级取 CauseReport。
	mixed := Batch{
		SessionID: "sess-target",
		Items: []ReadyItem{
			{Kind: ReadyLetter, Letter: &l1},
			{Kind: ReadyLetter, Letter: &l2},
			{Kind: ReadyOther, Report: &ReportItem{
				ID:        "sub-1",
				SessionID: "sess-target",
				ChildID:   "child-review",
				Title:     "代码审查",
				Summary:   "通过",
				Kind:      "subagent",
				Status:    "done",
			}},
		},
	}
	mixed.RebuildText()
	mixedRec := mixed.Record(false, now)
	if mixedRec.Delivery == nil || mixedRec.Delivery.Kind != "subagent" || mixedRec.Peer == nil || len(mixedRec.Peer.Letters) != 2 {
		t.Fatalf("混合批次必须同时携带 Delivery 与 2 封 Peer.Letters：delivery=%+v peer=%+v", mixedRec.Delivery, mixedRec.Peer)
	}
	if mixedCause := mixed.WakeCause(); mixedCause.By != CauseReport || mixedCause.SourceID != "child-review" {
		t.Fatalf("混合批次 WakeCause 应优先 ReadyOther：%+v", mixedCause)
	}
}

func TestClaimAckOnlyMarksReadAfterPersist(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	target, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	clk := newFakeClock(time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC))
	coord := NewCoordinator(CoordinatorOptions{
		Store: store,
		Clock: clk.Now,
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
		},
	})
	defer coord.Close()

	coord.BeginTurn(target.ID, "turn-1", TurnCause{By: CausePeer, SourceID: "sender-1"})
	ltr := PeerLetter{
		ID:            "let-ack-1",
		FromSessionID: "sender-1",
		FromLabel:     "架构会话",
		FromMode:      "auto",
		ToSessionID:   target.ID,
		Text:          "请先落盘再确认已读",
	}
	if _, err := coord.Ledger().Record(ltr, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	coord.Hub().EnqueueLetter(ltr)
	clk.Advance(BackgroundCoalesceWindow)

	// 1. Claim 后、落盘前：账本必须保持 LetterQueued，CauseTracker 不得提前记入 ReadLetters。
	claimed, ok := coord.Hub().Claim(target.ID, ClaimStep, InboundPolicyModeParity, "auto")
	if !ok || len(claimed.Items) != 1 {
		t.Fatalf("ClaimStep 应领出 1 条来信：ok=%v len=%d", ok, len(claimed.Items))
	}
	if rec, _ := coord.Ledger().Get(ltr.ID); rec.Fate != LetterQueued {
		t.Fatalf("Claim 后尚未落盘，账本不得提前标为 read，got=%s", rec.Fate)
	}
	if snap, _ := coord.Causes().CurrentSnapshot(target.ID); len(snap.ReadLetters) != 0 {
		t.Fatalf("Claim 后尚未 Ack，CauseTracker 不得提前记录已读：%+v", snap.ReadLetters)
	}

	// 2. 落盘前上下文取消（模拟写入失败/中止）：InjectBatch 必须归还至 held，账本回退 LetterHeld 且零写库。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, injectErr := InjectBatch(canceledCtx, store, coord.Hub(), claimed, true); injectErr == nil {
		t.Fatal("已取消 ctx 调用 InjectBatch 应返回错误并回滚至 held")
	}
	if rec, _ := coord.Ledger().Get(ltr.ID); rec.Fate != LetterHeld {
		t.Fatalf("注入失败后账本应回退为 LetterHeld，got=%s", rec.Fate)
	}
	if recs, _ := store.Records(ctx, target.ID); len(recs) != 0 {
		t.Fatalf("注入失败不得污染 sessions.db，got=%d", len(recs))
	}
	if snap, _ := coord.Causes().CurrentSnapshot(target.ID); len(snap.ReadLetters) != 0 {
		t.Fatalf("注入失败不得污染 CauseTracker.ReadLetters：%+v", snap.ReadLetters)
	}

	// 3. 下次轮首 ClaimTurnStart 领回并成功落盘后，才标为 LetterRead 并记入 CauseTracker.NoteRead。
	reclaimed, ok := coord.Hub().Claim(target.ID, ClaimTurnStart, InboundPolicyModeParity, "auto")
	if !ok || len(reclaimed.Items) != 1 {
		t.Fatalf("ClaimTurnStart 应完整取回暂存来信：ok=%v len=%d", ok, len(reclaimed.Items))
	}
	if rec, _ := coord.Ledger().Get(ltr.ID); rec.Fate != LetterHeld {
		t.Fatalf("ClaimTurnStart 落盘前账本仍应保持 LetterHeld，got=%s", rec.Fate)
	}
	savedRec, seq, err := InjectBatch(ctx, store, coord.Hub(), reclaimed, false)
	if err != nil || seq != 0 {
		t.Fatalf("InjectBatch 落盘失败：seq=%d err=%v", seq, err)
	}
	if savedRec.Peer == nil || len(savedRec.Peer.Letters) != 1 || savedRec.Peer.Letters[0].LetterID != ltr.ID {
		t.Fatalf("InjectBatch 返回记录缺少 Peer.Letters：%+v", savedRec.Peer)
	}
	if rec, _ := coord.Ledger().Get(ltr.ID); rec.Fate != LetterRead {
		t.Fatalf("落盘成功后 Ack 应将账本更新为 LetterRead，got=%s", rec.Fate)
	}
	if snap, _ := coord.Causes().CurrentSnapshot(target.ID); !snap.HasReadFrom("sender-1") {
		t.Fatalf("落盘成功后 Ack 应向 CauseTracker 登记已读 sender-1：%+v", snap)
	}
	persisted, err := store.Records(ctx, target.ID)
	if err != nil || len(persisted) != 1 || persisted[0].Peer == nil || len(persisted[0].Peer.Letters) != 1 || persisted[0].Peer.Letters[0].LetterID != ltr.ID {
		t.Fatalf("sessions.db 回读 Peer.Letters 异常：len=%d err=%v recs=%+v", len(persisted), err, persisted)
	}
}

func TestHostTurnEndReportBackWakesOriginOnPeerReply(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "主会话"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendRecord(ctx, origin.ID, session.Record{
		Message: llm.Message{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "call-spawn-1", Name: "plume.spawn-session/spawn_session"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	spawned, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "联调派生",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "call-spawn-1",
			Name:       "worker",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	clk := newFakeClock(time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC))
	var (
		mu       sync.Mutex
		wokenIDs []string
	)
	coord := NewCoordinator(CoordinatorOptions{
		Store: store,
		Clock: clk.Now,
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
			OnWake: func(sid string, _ ReadyKind) {
				mu.Lock()
				wokenIDs = append(wokenIDs, sid)
				mu.Unlock()
			},
		},
	})
	defer coord.Close()

	// 场景 1：origin 给已派生会话发来信 L-read，同时另有一封未读新信 L-queued 仍在队列中。
	lRead := PeerLetter{
		ID:            "let-origin-read",
		FromSessionID: origin.ID,
		FromLabel:     "主会话",
		FromMode:      "auto",
		ToSessionID:   spawned.ID,
		Text:          "请复核一下边界条件",
		Chain:         "chain-origin",
	}
	lQueued := PeerLetter{
		ID:            "let-origin-unread",
		FromSessionID: origin.ID,
		FromLabel:     "主会话",
		FromMode:      "auto",
		ToSessionID:   spawned.ID,
		Text:          "下一批未读补充",
	}
	if _, err := coord.Ledger().Record(lRead, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := coord.Ledger().Record(lQueued, LetterQueued, ""); err != nil {
		t.Fatal(err)
	}
	coord.Hub().EnqueueLetter(lRead)
	clk.Advance(BackgroundCoalesceWindow)

	claimed, ok := coord.Hub().Claim(spawned.ID, ClaimWake, InboundPolicyModeParity, "auto")
	if !ok {
		t.Fatal("应领出 origin 发来的来信")
	}
	coord.BeginTurn(spawned.ID, "turn-peer-1", claimed.WakeCause())
	if _, _, err := InjectBatch(ctx, store, coord.Hub(), claimed, false); err != nil {
		t.Fatalf("InjectBatch 失败：%v", err)
	}

	// 宿主轮末直判 FinishTurn：本轮读过 origin 来信且正常完成 -> 必须唤醒 origin，仅将 L-read 结清为 replied。
	res := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: spawned.ID,
		TurnID:    "turn-peer-1",
		Outcome:   "done",
		ReplyText: "已完成边界复核，发现 1 处空指针风险并已修好。",
	})
	if !res.HadSnapshot || !res.Reported || !res.Wake || res.DestSessionID != origin.ID {
		t.Fatalf("读过 origin 来信后轮末回传应唤醒来源会话：%+v", res)
	}
	// 同一 turnID 重复 FinishTurn（模拟 defer 兜底）必须幂等不重复回传。
	if dup := coord.FinishTurn(ctx, FinishedTurn{SessionID: spawned.ID, TurnID: "turn-peer-1", Outcome: "cancelled"}); dup.HadSnapshot || dup.Reported {
		t.Fatalf("重复 FinishTurn 必须幂等跳过：%+v", dup)
	}

	if rec, _ := coord.Ledger().Get(lRead.ID); rec.Fate != LetterReplied || rec.ReplyLetterID != res.ReportID {
		t.Fatalf("本轮已读的 origin 来信应精准结清为 LetterReplied：%+v", rec)
	}
	if rec, _ := coord.Ledger().Get(lQueued.ID); rec.Fate != LetterQueued {
		t.Fatalf("尚未读取的新来信绝不得被误标为 replied，got=%s", rec.Fate)
	}

	clk.Advance(BackgroundCoalesceWindow)
	mu.Lock()
	gotWakes := append([]string(nil), wokenIDs...)
	mu.Unlock()
	if len(gotWakes) == 0 || gotWakes[len(gotWakes)-1] != origin.ID {
		t.Fatalf("回传落入聚批窗口后应唤醒 origin(%s)，got=%v", origin.ID, gotWakes)
	}
	originBatch, ok := coord.Hub().Claim(origin.ID, ClaimWake, InboundPolicyModeParity, "auto")
	if !ok || !originBatch.HasSpawned || !strings.Contains(originBatch.Text, "已完成边界复核") {
		t.Fatalf("origin 领取的回传批次内容异常：ok=%v batch=%+v", ok, originBatch)
	}

	// 场景 2：人类直接在派生会话发话且未读 origin 来信 -> 回传 Wake=false，不触发 origin 唤醒。
	mu.Lock()
	wokenIDs = nil
	mu.Unlock()
	coord.BeginTurn(spawned.ID, "turn-human-2", TurnCause{By: CauseHuman})
	resHuman := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: spawned.ID,
		TurnID:    "turn-human-2",
		Outcome:   "done",
		ReplyText: "用户在派生会话里的私聊回复",
	})
	if !resHuman.Reported || resHuman.Wake {
		t.Fatalf("人类直接在派生会话对话且未读来源信时，Wake 必须为 false：%+v", resHuman)
	}
	clk.Advance(BackgroundCoalesceWindow)
	mu.Lock()
	humanWakes := append([]string(nil), wokenIDs...)
	mu.Unlock()
	if len(humanWakes) != 0 {
		t.Fatalf("Wake=false 回传不得唤醒 origin，got=%v", humanWakes)
	}
}

func TestSiblingBatchDeferTimeoutAndImmediateReleaseOnApproval(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "总控会话"})
	if err != nil {
		t.Fatal(err)
	}
	newSibling := func(name, title string) session.Summary {
		s, err := store.CreateWithOptions(ctx, session.CreateOptions{
			Title:                      title,
			AllowReportWithoutToolCall: true,
			SpawnedFrom: &session.SpawnedFromInfo{
				SessionID:  origin.ID,
				Name:       name,
				ReportBack: true,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	clk := newFakeClock(time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC))
	var (
		waitMu   sync.Mutex
		waiting  = map[string]bool{}
		wakeMu   sync.Mutex
		wokenIDs []string
	)
	coord := NewCoordinator(CoordinatorOptions{
		Store: store,
		Clock: clk.Now,
		ApprovalProbe: func(_ context.Context, ids []string) map[string]bool {
			waitMu.Lock()
			defer waitMu.Unlock()
			out := make(map[string]bool, len(ids))
			for _, id := range ids {
				if waiting[id] {
					out[id] = true
				}
			}
			return out
		},
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
			OnWake: func(sid string, _ ReadyKind) {
				wakeMu.Lock()
				wokenIDs = append(wokenIDs, sid)
				wakeMu.Unlock()
			},
		},
	})
	defer coord.Close()

	// 场景 A：兄弟 A 完成并暂存等兄弟 B，B 中途进入人工审批 -> OnApprovalChanged 立即释放 A 并附带禁干涉尾注。
	sibA := newSibling("sib-a", "前端构建")
	sibB := newSibling("sib-b", "数据库迁移")
	coord.SpawnedReports().RegisterSibling(origin.ID, sibA.ID, "前端构建")
	coord.SpawnedReports().RegisterSibling(origin.ID, sibB.ID, "数据库迁移")

	coord.BeginTurn(sibA.ID, "t-a1", TurnCause{By: CauseLaunch, SourceID: origin.ID})
	resA := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: sibA.ID,
		TurnID:    "t-a1",
		Outcome:   "done",
		ReplyText: "前端构建产物已生成",
	})
	if !resA.Reported || !resA.Deferred {
		t.Fatalf("仍有活跃兄弟 B 时，A 的汇报应进入聚批暂存 Deferred=true：%+v", resA)
	}
	clk.Advance(BackgroundCoalesceWindow)
	if coord.Hub().ReadyCount(origin.ID) != 0 {
		t.Fatal("聚批暂存期间不得提前向 origin 放行")
	}

	waitMu.Lock()
	waiting[sibB.ID] = true
	waitMu.Unlock()
	if !coord.SpawnedReports().OnApprovalChanged(sibB.ID) {
		t.Fatal("剩余唯一活跃兄弟进入审批等待态时，OnApprovalChanged 必须立即释放暂存汇报")
	}
	clk.Advance(BackgroundCoalesceWindow)
	batchA, ok := coord.Hub().Claim(origin.ID, ClaimWake, InboundPolicyModeParity, "auto")
	if !ok || !strings.Contains(batchA.Text, "前端构建产物已生成") {
		t.Fatalf("立即释放后 origin 应收到 A 的汇报：ok=%v text=%q", ok, batchA.Text)
	}
	if !strings.Contains(batchA.Text, "数据库迁移") || !strings.Contains(batchA.Text, "不要停它、给它发消息、改它的设置，也不要替它做那一步") {
		t.Fatalf("释放汇报尾注必须点名卡审兄弟 B 并附禁干涉指令：%q", batchA.Text)
	}

	// 清理 B（模拟用户批准后 B 结束）。
	coord.SpawnedReports().ForgetSession(sibB.ID)

	// 场景 B：兄弟 C 完成并暂存等兄弟 D（均未卡审），推进 59s 不释放，满 60s（SpawnedWaitMax）超时自动释放。
	sibC := newSibling("sib-c", "单测验证")
	sibD := newSibling("sib-d", "性能压测")
	coord.SpawnedReports().RegisterSibling(origin.ID, sibC.ID, "单测验证")
	coord.SpawnedReports().RegisterSibling(origin.ID, sibD.ID, "性能压测")

	coord.BeginTurn(sibC.ID, "t-c1", TurnCause{By: CauseLaunch, SourceID: origin.ID})
	resC := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: sibC.ID,
		TurnID:    "t-c1",
		Outcome:   "done",
		ReplyText: "单测全绿",
	})
	if !resC.Reported || !resC.Deferred {
		t.Fatalf("兄弟 C 完成时应暂存等兄弟 D：%+v", resC)
	}

	clk.Advance(SpawnedWaitMax - time.Second)
	clk.Advance(BackgroundCoalesceWindow)
	if coord.Hub().ReadyCount(origin.ID) != 0 {
		t.Fatal("未满 SpawnedWaitMax(60s) 前不得提前超时释放")
	}

	clk.Advance(time.Second)
	clk.Advance(BackgroundCoalesceWindow)
	batchC, ok := coord.Hub().Claim(origin.ID, ClaimWake, InboundPolicyModeParity, "auto")
	if !ok || !strings.Contains(batchC.Text, "单测全绿") {
		t.Fatalf("满 60s 后超时定时器应自动释放 C 的汇报：ok=%v text=%q", ok, batchC.Text)
	}
	wakeMu.Lock()
	totalWakes := len(wokenIDs)
	wakeMu.Unlock()
	if totalWakes < 2 {
		t.Fatalf("两次释放均应唤醒 origin，got=%d", totalWakes)
	}
}

func TestCarryWakeDefersReportUntilChildrenFinish(t *testing.T) {
	ctx := context.Background()
	store := openTestSessionStore(t)
	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "需求主会话"})
	if err != nil {
		t.Fatal(err)
	}
	spawned, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:                      "后台调研会话",
		AllowReportWithoutToolCall: true,
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			Name:       "researcher",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	clk := newFakeClock(time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC))
	var (
		mu       sync.Mutex
		wokenIDs []string
	)
	coord := NewCoordinator(CoordinatorOptions{
		Store: store,
		Clock: clk.Now,
		Hub: CollabHubOptions{
			Window:    BackgroundCoalesceWindow,
			AfterFunc: clk.AfterFunc,
			OnWake: func(sid string, _ ReadyKind) {
				mu.Lock()
				wokenIDs = append(wokenIDs, sid)
				mu.Unlock()
			},
		},
	})
	defer coord.Close()

	// 第 1 轮（CauseLaunch）：派生会话派出了子任务，结束时 PendingSummary > 0 -> 暂缓回传并置 CarryWake。
	coord.BeginTurn(spawned.ID, "t-launch", TurnCause{By: CauseLaunch, SourceID: origin.ID})
	child := TaskRecord{
		ID: "ct-sub-1", ParentSessionID: spawned.ID, ChildSessionID: "sub-child-1",
		Description: "扫描依赖图", State: TaskRunning,
	}
	upsertTask(t, coord.Tasks(), child)
	res1 := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: spawned.ID,
		TurnID:    "t-launch",
		Outcome:   "done",
		ReplyText: "已派出子智能体扫描依赖，等待结果",
	})
	if res1.Reported || !res1.CarriedWake || res1.Reason != "awaiting_children" {
		t.Fatalf("有未归子任务时应暂缓回传并设置 CarryWake：%+v", res1)
	}
	clk.Advance(BackgroundCoalesceWindow)
	if coord.Hub().ReadyCount(origin.ID) != 0 {
		t.Fatal("子任务未归前不得向 origin 投递半截报告")
	}

	// 子任务归来完成，派生会话开启收尾轮（CauseReport，非 CauseLaunch 也未读 origin 来信）。
	child.State = TaskDone
	upsertTask(t, coord.Tasks(), child)
	if got, ok := coord.Tasks().Get(child.ID); !ok || got.State != TaskDone {
		t.Fatal("子任务应成功标记完成")
	}
	coord.BeginTurn(spawned.ID, "t-final", TurnCause{By: CauseReport, SourceID: "sub-child-1"})
	res2 := coord.FinishTurn(ctx, FinishedTurn{
		SessionID: spawned.ID,
		TurnID:    "t-final",
		Outcome:   "done",
		ReplyText: "子任务全部完成，最终调研结论：无循环依赖。",
	})
	if !res2.Reported || !res2.Wake {
		t.Fatalf("子任务全部完成后收尾轮必须消费 CarryWake 并唤醒来源会话：%+v", res2)
	}
	clk.Advance(BackgroundCoalesceWindow)
	mu.Lock()
	wakes := append([]string(nil), wokenIDs...)
	mu.Unlock()
	if len(wakes) != 1 || wakes[0] != origin.ID {
		t.Fatalf("最终收尾回传应唤醒 origin(%s)，got=%v", origin.ID, wakes)
	}
	batch, ok := coord.Hub().Claim(origin.ID, ClaimWake, InboundPolicyModeParity, "auto")
	if !ok || !strings.Contains(batch.Text, "最终调研结论：无循环依赖") {
		t.Fatalf("origin 应收到收尾轮的完整汇报：ok=%v text=%q", ok, batch.Text)
	}
}

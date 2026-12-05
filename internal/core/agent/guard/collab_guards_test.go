package guard

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCheckpointGuardBranchesAndYieldRetries(t *testing.T) {
	if DefaultCheckpointTurns != 60 || HardTurnStepsCap != 200 || StalledContinuations != 1 ||
		MaxContinuations != 10 || SalvageSteps != 2 || YieldMaxRetries != 3 {
		t.Fatal("检查点护栏常量不符合约定")
	}
	if ClampTurnSteps(0) != DefaultCheckpointTurns || ClampTurnSteps(999) != HardTurnStepsCap || ClampTurnSteps(45) != 45 {
		t.Fatalf("ClampTurnSteps 边界错误：0->%d 999->%d 45->%d", ClampTurnSteps(0), ClampTurnSteps(999), ClampTurnSteps(45))
	}

	// 1. 未列清单给 1 次补列机会，第 2 次仍未列则转入 ActionSalvage(2 步)，之后强停。
	gNoList := NewCheckpointGuard(0)
	d1 := gNoList.EvaluateCheckpoint(TodoProgress{HasList: false})
	if d1.Action != ActionNudgeTodos || d1.GrantSteps != DefaultCheckpointTurns {
		t.Fatalf("首次未列清单应给 1 次补列机会：%+v", d1)
	}
	d2 := gNoList.EvaluateCheckpoint(TodoProgress{HasList: false})
	if d2.Action != ActionSalvage || d2.GrantSteps != SalvageSteps {
		t.Fatalf("第 2 次仍未列清单应触发 ActionSalvage(2 步)：%+v", d2)
	}
	d3 := gNoList.EvaluateCheckpoint(TodoProgress{HasList: false})
	if d3.Action != ActionStop || d3.GrantSteps != 0 {
		t.Fatalf("Salvage 耗尽后应返回 ActionStop：%+v", d3)
	}

	// 2. 清单推进、无推进宽限 1 段、连续 2 段无推进触发 ActionSalvage。
	gStall := NewCheckpointGuard(50)
	if dec := gStall.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 4, Completed: 1}); dec.Action != ActionContinue || dec.StalledRuns != 0 {
		t.Fatalf("有完成增量应继续且 StalledRuns=0：%+v", dec)
	}
	if dec := gStall.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 4, Completed: 1}); dec.Action != ActionContinue || dec.StalledRuns != 1 || dec.Prompt == "" {
		t.Fatalf("首次无推进应宽限 1 段并给提醒：%+v", dec)
	}
	if dec := gStall.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 4, Completed: 2}); dec.Action != ActionContinue || dec.StalledRuns != 0 {
		t.Fatalf("恢复推进后应清零连续停滞段数：%+v", dec)
	}
	if dec := gStall.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 4, Completed: 2}); dec.Action != ActionContinue || dec.StalledRuns != 1 {
		t.Fatalf("再次第 1 段无推进应继续宽限：%+v", dec)
	}
	if dec := gStall.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 4, Completed: 2}); dec.Action != ActionSalvage || dec.GrantSteps != SalvageSteps {
		t.Fatalf("连续 2 段无推进应触发 ActionSalvage(2 步)：%+v", dec)
	}

	// 3. 清单全勾仍未停，立即触发 ActionSalvage。
	gDone := NewCheckpointGuard(60)
	if dec := gDone.EvaluateCheckpoint(TodoProgress{HasList: true, Total: 3, Completed: 3}); dec.Action != ActionSalvage || dec.GrantSteps != SalvageSteps {
		t.Fatalf("清单全部完成但仍未停止时应立即触发 ActionSalvage：%+v", dec)
	}

	// 4. 达到 MaxContinuations(10) 后触发 ActionSalvage。
	gMax := NewCheckpointGuard(60)
	for i := 1; i <= MaxContinuations; i++ {
		dec := gMax.EvaluateCheckpoint(TodoProgress{HasList: true, Total: MaxContinuations + 5, Completed: i})
		if dec.Action != ActionContinue || dec.Continuations != i {
			t.Fatalf("第 %d 次有推进续段应返回 ActionContinue：%+v", i, dec)
		}
	}
	if dec := gMax.EvaluateCheckpoint(TodoProgress{HasList: true, Total: MaxContinuations + 5, Completed: MaxContinuations + 1}); dec.Action != ActionSalvage || dec.GrantSteps != SalvageSteps {
		t.Fatalf("达到 MaxContinuations(10) 后应触发 ActionSalvage：%+v", dec)
	}

	// 5. RecordYieldFailure 超过 3 次区分 permissive（带 warnings 收下）与 strict（拒绝）。
	gPerm := NewCheckpointGuard(60)
	for i := 1; i <= YieldMaxRetries; i++ {
		yd := gPerm.RecordYieldFailure(YieldPermissive, []string{"missing summary"})
		if !yd.Retry || yd.Accepted || yd.Rejected || yd.Attempts != i {
			t.Fatalf("第 %d 次 yield 失败应要求重试：%+v", i, yd)
		}
	}
	ydPerm := gPerm.RecordYieldFailure(YieldPermissive, []string{"missing summary", "invalid field"})
	if !ydPerm.Accepted || ydPerm.Retry || ydPerm.Rejected || len(ydPerm.Warnings) != 2 {
		t.Fatalf("permissive 第 4 次应附带 warnings 收下：%+v", ydPerm)
	}

	gStrict := NewCheckpointGuard(60)
	for i := 1; i <= YieldMaxRetries; i++ {
		gStrict.RecordYieldFailure(YieldStrict, []string{"bad schema"})
	}
	ydStrict := gStrict.RecordYieldFailure(YieldStrict, []string{"bad schema"})
	if !ydStrict.Rejected || ydStrict.Accepted || ydStrict.Retry {
		t.Fatalf("strict 第 4 次应明确拒绝：%+v", ydStrict)
	}
	gStrict.ResetYieldFailures()
	if ydAfterReset := gStrict.RecordYieldFailure(YieldStrict, []string{"again"}); !ydAfterReset.Retry || ydAfterReset.Attempts != 1 {
		t.Fatalf("ResetYieldFailures 后应重新从第 1 次开始重试：%+v", ydAfterReset)
	}
}

func TestPeerPacerLimitsDedupTokenBucketLRUAndCommitOnlyCharge(t *testing.T) {
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	pacer := NewPeerPacerWithClock(clock)

	// 基础输入校验：空消息、自发自收、超 20000 Unicode 字符。
	if err := pacer.Check("a", "a", "hi"); !errors.Is(err, ErrPeerInvalidTarget) {
		t.Fatalf("自发自收应返回 ErrPeerInvalidTarget，got=%v", err)
	}
	if err := pacer.Check("a", "b", "   "); !errors.Is(err, ErrPeerEmptyMessage) {
		t.Fatalf("空白正文应返回 ErrPeerEmptyMessage，got=%v", err)
	}
	if err := pacer.Check("a", "b", strings.Repeat("字", PeerMaxChars)); err != nil {
		t.Fatalf("恰好 20000 Unicode 字符应允许，got=%v", err)
	}
	if err := pacer.Check("a", "b", strings.Repeat("字", PeerMaxChars+1)); !errors.Is(err, ErrPeerMessageTooLong) {
		t.Fatalf("超过 20000 字符应返回 ErrPeerMessageTooLong，got=%v", err)
	}

	// 核心不变式：仅在宿主投递成功调用 Commit 后才扣令牌与记去重窗口；多次 Check 不扣费。
	for i := 0; i < 40; i++ {
		if err := pacer.Check("a", "b", "same-uncommitted"); err != nil {
			t.Fatalf("未 Commit 的第 %d 次 Check 不得扣令牌或触发去重：err=%v", i+1, err)
		}
	}
	if pacer.PairCount() != 0 {
		t.Fatalf("只读 Check 不得分配配对状态，got=%d", pacer.PairCount())
	}

	// 30s 原文去重窗口：29s 内拦截，满 30s 放行。
	pacer.Commit("a", "b", "hello-peer")
	if err := pacer.Check("a", "b", "hello-peer"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("Commit 后立即重发相同原文应触发 ErrPeerDuplicate，got=%v", err)
	}
	advance(29 * time.Second)
	if err := pacer.Check("a", "b", "hello-peer"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("29s 内重发相同原文仍应拦截，got=%v", err)
	}
	advance(1 * time.Second)
	if err := pacer.Check("a", "b", "hello-peer"); err != nil {
		t.Fatalf("满 30s 去重窗口后应放行，got=%v", err)
	}

	// 令牌桶容量 30.0，补充速率 0.5/s（每 2 秒恢复 1 枚）。
	advance(120 * time.Second) // 确保回到满桶 30.0
	for i := 0; i < int(PeerBucketCapacity); i++ {
		msg := fmt.Sprintf("burst-%d", i)
		if err := pacer.Check("a", "b", msg); err != nil {
			t.Fatalf("满桶内第 %d 条应通过：err=%v", i+1, err)
		}
		pacer.Commit("a", "b", msg)
	}
	if err := pacer.Check("a", "b", "burst-overflow"); !errors.Is(err, ErrPeerRateLimited) {
		t.Fatalf("第 31 条应触发 ErrPeerRateLimited，got=%v", err)
	}
	advance(1 * time.Second) // 仅补回 0.5 枚
	if err := pacer.Check("a", "b", "burst-overflow"); !errors.Is(err, ErrPeerRateLimited) {
		t.Fatalf("1s 后仅 0.5 枚令牌仍应限流，got=%v", err)
	}
	advance(1 * time.Second) // 满 2s 补回 1.0 枚
	if err := pacer.Check("a", "b", "burst-overflow"); err != nil {
		t.Fatalf("2s 后恢复 1 枚令牌应放行，got=%v", err)
	}

	// ForgetSession 同时清理发件与收件配对。
	pacer.Commit("x", "a", "incoming")
	pacer.ForgetSession("a")
	if pacer.PairCount() != 0 {
		t.Fatalf("ForgetSession(a) 应清空与 a 相关的双向配对，got=%d", pacer.PairCount())
	}

	// 256 对 LRU 淘汰：写入 256 对后刷新首对，再写入第 257 对时淘汰最久未用的第 2 对。
	for i := 0; i < PeerPairLRULimit; i++ {
		pacer.Commit("src", fmt.Sprintf("dst-%03d", i), "init")
	}
	if pacer.PairCount() != PeerPairLRULimit {
		t.Fatalf("应保留 %d 对配对，got=%d", PeerPairLRULimit, pacer.PairCount())
	}
	// 刷新 dst-000 使其成为最新使用项，dst-001 成为最久未用项。
	pacer.Commit("src", "dst-000", "touch")
	pacer.Commit("src", "dst-256", "evict-oldest")
	if pacer.PairCount() != PeerPairLRULimit {
		t.Fatalf("超出 256 对后应严格保持 LRU 上限 %d，got=%d", PeerPairLRULimit, pacer.PairCount())
	}
	if err := pacer.Check("src", "dst-000", "touch"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("刚刷新的 dst-000 不应被淘汰，got=%v", err)
	}
	if err := pacer.Check("src", "dst-001", "init"); err != nil {
		t.Fatalf("最久未用的 dst-001 应已被淘汰（不再命中旧去重记录），got=%v", err)
	}
}

func TestPeerPacerConcurrentSafety(t *testing.T) {
	pacer := NewPeerPacer()
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			from := fmt.Sprintf("from-%d", id)
			to := fmt.Sprintf("to-%d", (id+1)%4)
			for i := 0; i < 25; i++ {
				text := fmt.Sprintf("msg-%d-%d", id, i)
				if err := pacer.Check(from, to, text); err == nil {
					pacer.Commit(from, to, text)
				}
			}
			pacer.ForgetSession(from)
		}(g)
	}
	wg.Wait()
}

type dynamicWaiters struct {
	count   int
	summary string
}

func (d *dynamicWaiters) PendingSummary(string) (int, string) { return d.count, d.summary }

func TestPendingWaitersAwaitWatchFourStepNudgeAndReset(t *testing.T) {
	aw := NewAwaitWatch()
	w := &dynamicWaiters{count: 2, summary: "subagent-1, subagent-2"}

	// 第 1~3 次带工具请求不提醒，第 4 次触发提醒并列出待返回子智能体。
	for step := 1; step < AwaitPollNudgeSteps; step++ {
		if note := aw.Observe("s1", true, w); note != "" {
			t.Fatalf("第 %d 步不应提前触发防空转提醒，got=%q", step, note)
		}
	}
	nudge := aw.Observe("s1", true, w)
	if !strings.Contains(nudge, "2 background task(s)") || !strings.Contains(nudge, "subagent-1") || !strings.Contains(nudge, "subagent-2") {
		t.Fatalf("第 4 步应返回含任务数与待返回子智能体列表的提醒，got=%q", nudge)
	}

	// 不因单次触发后永久静默，也不因中间穿插非只读工具归零：第 5、6、7 步（含非只读）不提醒，第 8 步再次周期提醒。
	if note := aw.Observe("s1", false, w); note != "" {
		t.Fatalf("第 5 步（非只读）不应触发提醒，got=%q", note)
	}
	if note := aw.Observe("s1", true, w); note != "" {
		t.Fatalf("第 6 步不应触发提醒，got=%q", note)
	}
	if note := aw.Observe("s1", false, w); note != "" {
		t.Fatalf("第 7 步（非只读）不应触发提醒，got=%q", note)
	}
	nudge2 := aw.Observe("s1", true, w)
	if !strings.Contains(nudge2, "subagent-1") || !strings.Contains(nudge2, "subagent-2") {
		t.Fatalf("第 8 步应周期性再次提醒仍在等谁，got=%q", nudge2)
	}

	// 等待者归零后清空计数且 EmptyReplyHint 返回空串；重新有等待者时从 1 重新起算。
	w.count = 0
	if note := aw.Observe("s1", true, w); note != "" {
		t.Fatalf("无挂起等待者时不应提醒，got=%q", note)
	}
	if hint := EmptyReplyHint("s1", w); hint != "" {
		t.Fatalf("无挂起等待者时 EmptyReplyHint 应为空，got=%q", hint)
	}
	w.count = 1
	w.summary = "subagent-3"
	for step := 1; step < AwaitPollNudgeSteps; step++ {
		if note := aw.Observe("s1", false, w); note != "" {
			t.Fatalf("归零重启后第 %d 步不应提前提醒，got=%q", step, note)
		}
	}
	if note := aw.Observe("s1", false, w); !strings.Contains(note, "subagent-3") {
		t.Fatalf("归零重启后第 4 步（即使全是非只读工具）应触发提醒，got=%q", note)
	}
}

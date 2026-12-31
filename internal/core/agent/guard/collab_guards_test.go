package guard

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPeerPacerLimitsDedupTokenBucketLRUAndReserveRollback(t *testing.T) {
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
	if _, err := pacer.Reserve("a", "a", "hi"); !errors.Is(err, ErrPeerInvalidTarget) {
		t.Fatalf("自发自收应返回 ErrPeerInvalidTarget，got=%v", err)
	}
	if _, err := pacer.Reserve("a", "b", "   "); !errors.Is(err, ErrPeerEmptyMessage) {
		t.Fatalf("空白正文应返回 ErrPeerEmptyMessage，got=%v", err)
	}
	if res, err := pacer.Reserve("a", "b", strings.Repeat("字", PeerMaxChars)); err != nil {
		t.Fatalf("恰好 20000 Unicode 字符应允许，got=%v", err)
	} else {
		pacer.Finish(res, false)
	}
	if _, err := pacer.Reserve("a", "b", strings.Repeat("字", PeerMaxChars+1)); !errors.Is(err, ErrPeerMessageTooLong) {
		t.Fatalf("超过 20000 字符应返回 ErrPeerMessageTooLong，got=%v", err)
	}

	// 核心不变式：Reserve 后若 Finish(false) 回滚，归还令牌且不记入去重窗口，空壳不占 LRU。
	for i := 0; i < 40; i++ {
		res, err := pacer.Reserve("a", "b", "same-rolled-back")
		if err != nil {
			t.Fatalf("回滚后的第 %d 次 Reserve 不得扣令牌或触发去重：err=%v", i+1, err)
		}
		pacer.Finish(res, false)
		// 重复 Finish 必须幂等安全。
		pacer.Finish(res, false)
	}
	if pacer.PairCount() != 0 {
		t.Fatalf("全部回滚后不应残留空壳配对状态，got=%d", pacer.PairCount())
	}

	// 30s 原文去重窗口：29s 内拦截，满 30s 放行。
	rHello, err := pacer.Reserve("a", "b", "hello-peer")
	if err != nil {
		t.Fatalf("首次 Reserve 应成功：err=%v", err)
	}
	pacer.Finish(rHello, true)
	if _, err := pacer.Reserve("a", "b", "hello-peer"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("Finish(true) 后立即重发相同原文应触发 ErrPeerDuplicate，got=%v", err)
	}
	advance(29 * time.Second)
	if _, err := pacer.Reserve("a", "b", "hello-peer"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("29s 内重发相同原文仍应拦截，got=%v", err)
	}
	advance(1 * time.Second)
	if rAgain, err := pacer.Reserve("a", "b", "hello-peer"); err != nil {
		t.Fatalf("满 30s 去重窗口后应放行，got=%v", err)
	} else {
		pacer.Finish(rAgain, false)
	}

	// 令牌桶容量 30.0，补充速率 0.5/s（每 2 秒恢复 1 枚）。
	advance(120 * time.Second) // 确保回到满桶 30.0
	for i := 0; i < int(PeerBucketCapacity); i++ {
		msg := fmt.Sprintf("burst-%d", i)
		res, err := pacer.Reserve("a", "b", msg)
		if err != nil {
			t.Fatalf("满桶内第 %d 条应通过：err=%v", i+1, err)
		}
		pacer.Finish(res, true)
	}
	if _, err := pacer.Reserve("a", "b", "burst-overflow"); !errors.Is(err, ErrPeerRateLimited) {
		t.Fatalf("第 31 条应触发 ErrPeerRateLimited，got=%v", err)
	}
	advance(1 * time.Second) // 仅补回 0.5 枚
	if _, err := pacer.Reserve("a", "b", "burst-overflow"); !errors.Is(err, ErrPeerRateLimited) {
		t.Fatalf("1s 后仅 0.5 枚令牌仍应限流，got=%v", err)
	}
	advance(1 * time.Second) // 满 2s 补回 1.0 枚
	if res, err := pacer.Reserve("a", "b", "burst-overflow"); err != nil {
		t.Fatalf("2s 后恢复 1 枚令牌应放行，got=%v", err)
	} else {
		pacer.Finish(res, true)
	}

	// ForgetSession 同时清理发件与收件配对。
	if res, err := pacer.Reserve("x", "a", "incoming"); err == nil {
		pacer.Finish(res, true)
	}
	pacer.ForgetSession("a")
	if pacer.PairCount() != 0 {
		t.Fatalf("ForgetSession(a) 应清空与 a 相关的双向配对，got=%d", pacer.PairCount())
	}

	// 256 对 LRU 淘汰与在途预留锁定：在途预留的 dst-000 即使位于队尾也不得被淘汰。
	heldRes, err := pacer.Reserve("src", "dst-000", "inflight-locked")
	if err != nil {
		t.Fatalf("预留 dst-000 失败：%v", err)
	}
	for i := 1; i < PeerPairLRULimit; i++ {
		res, err := pacer.Reserve("src", fmt.Sprintf("dst-%03d", i), "init")
		if err != nil {
			t.Fatalf("预留 dst-%03d 失败：%v", i, err)
		}
		pacer.Finish(res, true)
	}
	// 再插入第 257 对，此时 dst-000 仍在途锁定，应跳过 dst-000 转而淘汰最久未用的 dst-001。
	if res, err := pacer.Reserve("src", "dst-256", "evict-oldest"); err != nil {
		t.Fatalf("预留 dst-256 失败：%v", err)
	} else {
		pacer.Finish(res, true)
	}
	if pacer.PairCount() != PeerPairLRULimit {
		t.Fatalf("超出 256 对后应严格保持 LRU 上限 %d，got=%d", PeerPairLRULimit, pacer.PairCount())
	}
	if _, err := pacer.Reserve("src", "dst-000", "inflight-locked"); !errors.Is(err, ErrPeerDuplicate) {
		t.Fatalf("在途锁定的 dst-000 不得被淘汰且应拦截重复预留，got=%v", err)
	}
	pacer.Finish(heldRes, true)
	if res, err := pacer.Reserve("src", "dst-001", "init"); err != nil {
		t.Fatalf("最久未用的 dst-001 应已被淘汰（不再命中旧去重记录），got=%v", err)
	} else {
		pacer.Finish(res, false)
	}
}

func TestPeerPacerConcurrentReserveNoBypass(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	pacer := NewPeerPacerWithClock(func() time.Time { return now })

	// 1. 并发相同原文风暴：20 协程同时 Reserve 相同正文，必须恰好只有 1 个成功，其余全部返回 ErrPeerDuplicate。
	const dupWorkers = 20
	startDup := make(chan struct{})
	var dupOK, dupRejected int
	var dupMu sync.Mutex
	var dupWG sync.WaitGroup
	dupReservations := make([]*PeerReservation, 0, 1)
	for range dupWorkers {
		dupWG.Add(1)
		go func() {
			defer dupWG.Done()
			<-startDup
			res, err := pacer.Reserve("sess-a", "sess-b", "identical-concurrent-payload")
			dupMu.Lock()
			defer dupMu.Unlock()
			if err == nil {
				dupOK++
				dupReservations = append(dupReservations, res)
			} else if errors.Is(err, ErrPeerDuplicate) {
				dupRejected++
			}
		}()
	}
	close(startDup)
	dupWG.Wait()
	for _, r := range dupReservations {
		pacer.Finish(r, true)
	}
	if dupOK != 1 || dupRejected != dupWorkers-1 {
		t.Fatalf("并发同文 Reserve 必须恰好 1 成功、%d 去重拦截，got ok=%d dup=%d", dupWorkers-1, dupOK, dupRejected)
	}

	// 2. 并发令牌桶风暴：40 协程同时发送不同原文，桶容量 30 必须恰好 30 成功、10 限流（零 TOCTOU 穿透）。
	const burstWorkers = 40
	startBurst := make(chan struct{})
	var burstOK, burstLimited int
	var burstMu sync.Mutex
	var burstWG sync.WaitGroup
	for i := range burstWorkers {
		burstWG.Add(1)
		go func(idx int) {
			defer burstWG.Done()
			<-startBurst
			res, err := pacer.Reserve("sess-c", "sess-d", fmt.Sprintf("unique-msg-%d", idx))
			if err == nil {
				pacer.Finish(res, true)
				burstMu.Lock()
				burstOK++
				burstMu.Unlock()
				return
			}
			if errors.Is(err, ErrPeerRateLimited) {
				burstMu.Lock()
				burstLimited++
				burstMu.Unlock()
			}
		}(i)
	}
	close(startBurst)
	burstWG.Wait()
	if burstOK != int(PeerBucketCapacity) || burstLimited != burstWorkers-int(PeerBucketCapacity) {
		t.Fatalf("并发令牌桶必须严格封顶 %d 成功，got ok=%d limited=%d", int(PeerBucketCapacity), burstOK, burstLimited)
	}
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

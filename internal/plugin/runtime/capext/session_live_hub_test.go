// session_live_hub_test.go 验证 SessionLiveHub 多步流代际与 Reset 作废、工具纠偏与 16 项封顶、
// 主阶段冲突优先级、SyncStatusBatch 消失会话清零，以及 observe="all"/"owned" 热重启初态补发与单调 seq 屏障。
package capext

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestSessionLiveHubMultiStepResetToolReconcileAndPhasePriority(t *testing.T) {
	clk := newFakeLiveClock()
	var (
		mu     sync.Mutex
		frames []pluginapi.SessionLiveFrame
	)
	observers := []ReadyLiveObserver{
		{PluginID: "p.drafts", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true},
	}
	hub := newSessionLiveHubWithClock(
		func() []ReadyLiveObserver { return observers },
		func(_ string, _ uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			frames = append(frames, frame)
			mu.Unlock()
		},
		DefaultLiveDeltaInterval,
		clk,
	)
	defer hub.Close()

	// 1. Step 0 开始 -> 缓冲文本 -> RecordStepReset 作废待发文本并递增 streamGen 且发送 Reset=true。
	hub.RecordStepStart("s1", "turn-1", 0)
	hub.AppendTextDelta("s1", "turn-1", 0, "discard-me")
	if clk.ActiveTimers() != 1 {
		t.Fatalf("expected 1 active delta timer before reset, got %d", clk.ActiveTimers())
	}
	hub.RecordStepReset("s1", "turn-1", 0)
	if clk.ActiveTimers() != 0 {
		t.Fatalf("RecordStepReset must cancel pending timer, got %d", clk.ActiveTimers())
	}
	clk.Advance(DefaultLiveDeltaInterval)

	// 2. 重试后继续输出文本 -> 进入工具阶段自动刷出文本 -> 工具 ID 纠偏 -> 18 个工具封顶至 16 且 ActiveToolsTotal=18。
	hub.AppendTextDelta("s1", "turn-1", 0, "clean-text")
	hub.UpsertTool("s1", pluginapi.LiveToolSlot{CallID: "tmp-1", Name: "bash", Status: "running", Summary: "ls"})
	hub.ReconcileToolID("s1", "tmp-1", "real-1")

	manyTools := make([]pluginapi.LiveToolSlot, 18)
	for i := range manyTools {
		manyTools[i] = pluginapi.LiveToolSlot{
			CallID: fmt.Sprintf("call-%02d", i),
			Name:   "read",
			Status: "running",
		}
	}
	hub.UpdateTools("s1", manyTools, 18)

	// 3. 验证主阶段冲突优先级：waiting_approval > compacting > tools > streaming > thinking > idle。
	hub.SetCompacting("s1", true)
	hub.UpdateStatus("s1", LiveStatusInput{Running: true, WaitingCount: 1, Active: true})
	hub.UpdateStatus("s1", LiveStatusInput{Running: true, WaitingCount: 0, Active: true})
	hub.SetCompacting("s1", false)

	// 4. Step 1 开始递增 streamGen、清空上步工具，最后 FinishSession 刷出末段增量并回落 idle。
	hub.RecordStepStart("s1", "turn-1", 1)
	hub.AppendTextDelta("s1", "turn-1", 1, "step-1-final")
	hub.FinishSession("s1")

	mu.Lock()
	defer mu.Unlock()
	if len(frames) < 10 {
		t.Fatalf("expected rich live frame sequence, got %d: %+v", len(frames), frames)
	}
	// 全程单调严格递增 seq 且无作废文本泄露。
	var prevSeq uint64
	var sawReset, sawFlushedClean, sawReconciled, sawCappedTools, sawCompacting, sawWaiting, sawStep1, sawFinalDelta bool
	for _, f := range frames {
		if f.Seq <= prevSeq {
			t.Fatalf("non-monotonic seq: prev=%d cur=%d frame=%+v", prevSeq, f.Seq, f)
		}
		prevSeq = f.Seq
		if f.TextDelta == "discard-me" {
			t.Fatalf("discarded text from RecordStepReset leaked: %+v", f)
		}
		if f.Reset && f.StreamGen == 2 && f.Phase == pluginapi.LivePhaseThinking {
			sawReset = true
		}
		if f.TextDelta == "clean-text" && f.StreamGen == 2 {
			sawFlushedClean = true
		}
		if len(f.ActiveTools) == 1 && f.ActiveTools[0].CallID == "real-1" && f.Phase == pluginapi.LivePhaseTools {
			sawReconciled = true
		}
		if len(f.ActiveTools) == pluginapi.MaxLiveActiveTools && f.ActiveToolsTotal == 18 {
			sawCappedTools = true
		}
		if f.Phase == pluginapi.LivePhaseCompacting && f.WaitingCount == 0 {
			sawCompacting = true
		}
		if f.Phase == pluginapi.LivePhaseWaitingApproval && f.WaitingCount == 1 {
			sawWaiting = true
		}
		if f.StepIndex == 1 && f.StreamGen == 3 && len(f.ActiveTools) == 0 {
			sawStep1 = true
		}
		if f.StepIndex == 1 && f.TextDelta == "step-1-final" {
			sawFinalDelta = true
		}
	}
	if !sawReset || !sawFlushedClean || !sawReconciled || !sawCappedTools || !sawCompacting || !sawWaiting || !sawStep1 || !sawFinalDelta {
		t.Fatalf("missing expected transitions: reset=%v clean=%v reconcile=%v cap=%v compact=%v wait=%v step1=%v finalDelta=%v",
			sawReset, sawFlushedClean, sawReconciled, sawCappedTools, sawCompacting, sawWaiting, sawStep1, sawFinalDelta)
	}
	last := frames[len(frames)-1]
	if last.Phase != pluginapi.LivePhaseIdle || last.Running || last.TextDelta != "" {
		t.Fatalf("final frame after FinishSession must be idle without TextDelta, got %+v", last)
	}
}

func TestSessionLiveHubSyncReadyObserversAllOwnedRestartAndSyncStatusBatch(t *testing.T) {
	clk := newFakeLiveClock()
	var (
		mu        sync.Mutex
		observers []ReadyLiveObserver
		delivered []struct {
			pid   string
			gen   uint64
			frame pluginapi.SessionLiveFrame
		}
	)
	hub := newSessionLiveHubWithClock(
		func() []ReadyLiveObserver {
			mu.Lock()
			defer mu.Unlock()
			cp := make([]ReadyLiveObserver, len(observers))
			copy(cp, observers)
			return cp
		},
		func(pid string, gen uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			delivered = append(delivered, struct {
				pid   string
				gen   uint64
				frame pluginapi.SessionLiveFrame
			}{pid: pid, gen: gen, frame: frame})
			mu.Unlock()
		},
		DefaultLiveDeltaInterval,
		clk,
	)
	defer hub.Close()
	hub.SetSessionOwnerLookup(func(_ context.Context, sid string) string {
		if sid == "s-owned" {
			return "p.owned"
		}
		return ""
	})

	// 1. 两个新就绪观察者（all 与 owned）：SyncReadyObservers 同时补发初态且严格隔离 owned，绝不带 TextDelta。
	mu.Lock()
	observers = []ReadyLiveObserver{
		{PluginID: "p.all", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
		{PluginID: "p.owned", InstGen: 1, Observe: pluginapi.StewardObserveOwned, AllowDrafts: true},
	}
	mu.Unlock()

	snapCalls := 0
	snapFn := func() map[string]LiveStatusInput {
		snapCalls++
		return map[string]LiveStatusInput{
			"s-top":   {Running: true, Active: true, StartedAtMs: 1000},
			"s-owned": {Running: true, WaitingCount: 1, StartedAtMs: 2000},
		}
	}
	hub.SyncReadyObservers(snapFn)
	if snapCalls != 1 {
		t.Fatalf("expected 1 snapshot call for initial ready sync, got %d", snapCalls)
	}

	// 再次调用时无新实例，绝不重复扫描与重复补发。
	hub.SyncReadyObservers(snapFn)
	if snapCalls != 1 {
		t.Fatalf("unchanged observers must not re-trigger snapshotFn, got %d", snapCalls)
	}

	mu.Lock()
	allInit, ownedInit := 0, 0
	for _, d := range delivered {
		if d.frame.Seq == 0 || d.frame.TextDelta != "" {
			t.Fatalf("initial replay must carry Seq>=1 and empty TextDelta: %+v", d)
		}
		switch d.pid {
		case "p.all":
			allInit++
		case "p.owned":
			if d.frame.SessionID != "s-owned" {
				t.Fatalf("owned observer leaked non-owned session in initial replay: %+v", d)
			}
			ownedInit++
		}
	}
	delivered = nil
	mu.Unlock()
	if allInit != 2 || ownedInit != 1 {
		t.Fatalf("expected allInit=2 ownedInit=1, got all=%d owned=%d", allInit, ownedInit)
	}

	// 2. SyncStatusBatch 检测 s-top 消失并借助 fallbackTimes 补齐时间戳后广播清零态。
	hub.SyncStatusBatch(
		map[string]LiveStatusInput{
			"s-owned": {Running: true, WaitingCount: 1, StartedAtMs: 2000},
		},
		func(sid string) (int64, int64) {
			if sid == "s-top" {
				return 1000, 3000
			}
			return 0, 0
		},
	)
	mu.Lock()
	if len(delivered) != 1 || delivered[0].pid != "p.all" || delivered[0].frame.SessionID != "s-top" ||
		delivered[0].frame.Running || delivered[0].frame.FinishedAtMs != 3000 || delivered[0].frame.Seq < 2 {
		t.Fatalf("disappeared session should emit zeroed frame with fallback timestamps and monotonic seq, got %+v", delivered)
	}
	sOwnedSeqBeforeRestart := uint64(0)
	delivered = nil
	mu.Unlock()

	// 3. p.owned 热重启换代至 InstGen=2：仅向 p.owned(gen=2) 补发，p.all(gen=1) 不重复收初态，且后续更新 seq 严格更大。
	hub.UpdateStatus("s-owned", LiveStatusInput{Running: true, WaitingCount: 2, StartedAtMs: 2000})
	mu.Lock()
	for _, d := range delivered {
		if d.frame.SessionID == "s-owned" {
			sOwnedSeqBeforeRestart = d.frame.Seq
		}
	}
	delivered = nil
	observers = []ReadyLiveObserver{
		{PluginID: "p.all", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
		{PluginID: "p.owned", InstGen: 2, Observe: pluginapi.StewardObserveOwned, AllowDrafts: true},
	}
	mu.Unlock()

	hub.SyncReadyObservers(nil)
	mu.Lock()
	if len(delivered) != 1 || delivered[0].pid != "p.owned" || delivered[0].gen != 2 ||
		delivered[0].frame.SessionID != "s-owned" || delivered[0].frame.Seq < sOwnedSeqBeforeRestart {
		t.Fatalf("restart replay must target only restarted instGen=2 with monotonic seq >= %d, got %+v", sOwnedSeqBeforeRestart, delivered)
	}
	mu.Unlock()
}

func TestSessionLiveHubSyncReadyObserversDoesNotSwallowDiffForExistingObserver(t *testing.T) {
	clk := newFakeLiveClock()
	var (
		mu        sync.Mutex
		observers []ReadyLiveObserver
		gotByPID  = map[string][]pluginapi.SessionLiveFrame{}
	)
	hub := newSessionLiveHubWithClock(
		func() []ReadyLiveObserver {
			mu.Lock()
			defer mu.Unlock()
			cp := make([]ReadyLiveObserver, len(observers))
			copy(cp, observers)
			return cp
		},
		func(pid string, _ uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			gotByPID[pid] = append(gotByPID[pid], frame)
			mu.Unlock()
		},
		DefaultLiveDeltaInterval,
		clk,
	)
	defer hub.Close()

	// 1. Observer A 先就绪并收到初态快照：s1(WaitingCount=0), s2(Running=true)。
	mu.Lock()
	observers = []ReadyLiveObserver{
		{PluginID: "p.obs-a", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
	}
	mu.Unlock()
	hub.SyncReadyObservers(func() map[string]LiveStatusInput {
		return map[string]LiveStatusInput{
			"s1": {Running: true, WaitingCount: 0, StartedAtMs: 1000},
			"s2": {Running: true, Active: true, StartedAtMs: 2000},
		}
	})
	mu.Lock()
	gotByPID = map[string][]pluginapi.SessionLiveFrame{}
	// 2. Observer B 新就绪前，s1 状态发生变更（WaitingCount=1, Done=false），s2 未变。
	observers = []ReadyLiveObserver{
		{PluginID: "p.obs-a", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
		{PluginID: "p.obs-b", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: false},
	}
	mu.Unlock()

	hub.SyncReadyObservers(func() map[string]LiveStatusInput {
		return map[string]LiveStatusInput{
			"s1": {Running: true, WaitingCount: 1, StartedAtMs: 1000},
			"s2": {Running: true, Active: true, StartedAtMs: 2000},
		}
	})

	mu.Lock()
	defer mu.Unlock()
	// Observer A 必须收到 s1 的 WaitingCount=1 变化，且不重复收到未变化的 s2。
	if len(gotByPID["p.obs-a"]) != 1 || gotByPID["p.obs-a"][0].SessionID != "s1" || gotByPID["p.obs-a"][0].WaitingCount != 1 {
		t.Fatalf("already-ready observer A must receive s1 diff without duplicate s2, got %+v", gotByPID["p.obs-a"])
	}
	// Observer B 必须同时收到 s1(WaitingCount=1) 与 s2(Active=true) 且每个会话恰好 1 帧。
	if len(gotByPID["p.obs-b"]) != 2 {
		t.Fatalf("newly-ready observer B must receive both s1 and s2 once, got %+v", gotByPID["p.obs-b"])
	}
	seenB := map[string]pluginapi.SessionLiveFrame{}
	for _, f := range gotByPID["p.obs-b"] {
		seenB[f.SessionID] = f
	}
	if seenB["s1"].WaitingCount != 1 || !seenB["s2"].Active {
		t.Fatalf("unexpected frames for observer B: %+v", seenB)
	}
}

func TestSessionLiveHubTextDeltaJSONEscapeFitsWirePayloadLimit(t *testing.T) {
	clk := newFakeLiveClock()
	var (
		mu     sync.Mutex
		frames []pluginapi.SessionLiveFrame
	)
	hub := newSessionLiveHubWithClock(
		func() []ReadyLiveObserver {
			return []ReadyLiveObserver{{PluginID: "p.drafts", InstGen: 1, Observe: pluginapi.StewardObserveAll, AllowDrafts: true}}
		},
		func(_ string, _ uint64, frame pluginapi.SessionLiveFrame, _ string) {
			mu.Lock()
			frames = append(frames, frame)
			mu.Unlock()
		},
		DefaultLiveDeltaInterval,
		clk,
	)
	defer hub.Close()

	// 48 KiB 连续 '<' 在 Go encoding/json.Marshal 下会膨胀 6 倍为 288 KiB（>256 KiB）；
	// 32 KiB 切片上限保证分片后每帧 JSON 严格 <= MaxPayloadBytes 且拼合无损。
	heavyHTML := strings.Repeat("<", 48*1024)
	hub.AppendTextDelta("s-html", "turn-1", 0, heavyHTML)
	hub.FinishSession("s-html")

	mu.Lock()
	defer mu.Unlock()
	var joined strings.Builder
	deltaFrames := 0
	for _, f := range frames {
		raw, err := json.Marshal(f)
		if err != nil {
			t.Fatalf("marshal frame: %v", err)
		}
		if len(raw) > pluginapi.MaxPayloadBytes {
			t.Fatalf("marshaled live frame exceeded MaxPayloadBytes (%d > %d)", len(raw), pluginapi.MaxPayloadBytes)
		}
		if err := f.Validate(); err != nil {
			t.Fatalf("frame.Validate() failed: %v", err)
		}
		if f.TextDelta != "" {
			deltaFrames++
			joined.WriteString(f.TextDelta)
		}
	}
	if deltaFrames < 2 || joined.String() != heavyHTML {
		t.Fatalf("expected >=2 lossless chunks for 48KiB HTML delta, got chunks=%d len=%d", deltaFrames, joined.Len())
	}
}

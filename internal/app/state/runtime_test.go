package state

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state/prefs"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestRuntimeCloseReleasesSubscriptionsExactlyOnce(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	unregister := rt.OnClose(func() { t.Error("已注销的解绑动作仍执行") })
	callback := rt.closeCallbacks[0]
	unregister()
	unregister()
	if callback.fn != nil || len(rt.closeCallbacks) != 0 {
		t.Fatal("注销后应移除关闭回调并释放捕获")
	}
	var calls atomic.Int32
	var registrations sync.WaitGroup
	start := make(chan struct{})
	for range 32 {
		registrations.Go(func() {
			<-start
			rt.OnClose(func() { calls.Add(1) })
		})
	}
	close(start)
	rt.Close(time.Second, nil, nil)
	registrations.Wait()
	rt.Close(time.Second, nil, nil)
	rt.OnClose(func() {
		calls.Add(1)
		rt.OnClose(func() { calls.Add(1) })
	})
	if got := calls.Load(); got != 34 {
		t.Fatalf("关闭及并发注册的解绑动作应各执行一次，实际=%d", got)
	}
	if len(rt.closeCallbacks) != 0 {
		t.Error("关闭后 Runtime 仍持有订阅清理闭包")
	}
}

func TestNewRuntimeInitializesAllServicesEagerly(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{
		DataDir: t.TempDir(),
		InitialConfig: RuntimeConfig{
			RetryPolicy: llm.DefaultRetryPolicy(),
		},
	})
	defer rt.Close(time.Second, nil, nil)

	if rt.LifeCtx == nil || rt.LifeCancel == nil || rt.UI == nil || rt.UI.PopoutFocus == nil ||
		rt.Data == nil || rt.Collab == nil || rt.Ext == nil ||
		rt.Data.DBWriter == nil || rt.Data.ProjectWriter == nil ||
		rt.Data.PrefsWriter == nil || rt.Data.AlwaysAllow == nil || rt.Data.PromptPresets == nil ||
		rt.Data.ScratchMgr == nil || rt.Data.FileChanges == nil ||
		rt.Collab.Coordinator == nil || rt.Collab.Hub() == nil || rt.Collab.Causes() == nil ||
		rt.Collab.Ledger() == nil || rt.Collab.SpawnedReports() == nil || rt.Collab.Tasks() == nil ||
		rt.Collab.PeerPacer == nil || rt.Collab.Waiters == nil || rt.Collab.ApprovalClaims == nil {
		t.Fatal("NewRuntime 应一次性初始化全部后台并发与协作运行时句柄")
	}

	if err := rt.Collab.Tasks().Upsert(delivery.TaskRecord{ID: "ct-1", ParentSessionID: "p1", ChildSessionID: "c1", Description: "代码检索"}); err != nil {
		t.Fatal(err)
	}
	if cnt, sum := rt.Collab.Waiters.PendingSummary("p1"); cnt != 1 || sum != "代码检索" {
		t.Fatalf("默认 Waiters 应透传 TaskLedger 挂起摘要：cnt=%d sum=%q", cnt, sum)
	}

	// PublishConfig 单向发布快照生效。
	custom := llm.DefaultRetryPolicy()
	custom.Network.IntervalMs = 1234
	rt.PublishConfig(RuntimeConfig{RetryPolicy: custom})
	if got := rt.RetryPolicy().Network.IntervalMs; got != 1234 {
		t.Fatalf("PublishConfig 未生效：got=%d want=1234", got)
	}
}

func TestRuntimeStartupDispatchBufferFlushesFIFOOnBind(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	defer rt.Close(time.Second, nil, nil)

	var order []int
	rt.Dispatch(func() { order = append(order, 1) })
	rt.Dispatch(func() { order = append(order, 2) })
	rt.Dispatch(func() { order = append(order, 3) })
	if len(order) != 0 {
		t.Fatalf("BindDispatch 前不应直接执行回调，got=%v", order)
	}

	rt.BindDispatch(func(fn func()) { fn() })
	if !slices.Equal(order, []int{1, 2, 3}) {
		t.Fatalf("BindDispatch 应按 FIFO 冲刷启动期回调，got=%v want=[1 2 3]", order)
	}
}

func TestRuntimeCloseUnbindsDispatchBeforeDrainingWritersNoABBADeadlock(t *testing.T) {
	// 构造一个已停止消费的无缓冲通道调度器：若 Close 未先解绑 dispatch，DBWriter 回调调用 Dispatch 将永久阻塞。
	unpumped := make(chan func())
	rt := NewRuntime(RuntimeOptions{
		DataDir: t.TempDir(),
		Dispatch: func(fn func()) {
			unpumped <- fn
		},
	})

	gate := make(chan struct{})
	rt.Data.DBWriter.Submit(func() {
		<-gate
		rt.Dispatch(func() {})
	})

	done := make(chan struct{})
	go func() {
		rt.Close(500*time.Millisecond, func() { close(gate) }, nil)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Runtime.Close 在通道型调度器停泵后发生 ABBA 死锁")
	}
	if rt.HasDispatch() {
		t.Fatal("Runtime.Close 后 HasDispatch 必须为 false")
	}
}

func TestRuntimeCallUIExecutesAndUnblocksOnClose(t *testing.T) {
	// 1. 未绑定调度器时同步内联执行。
	rtSync := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	defer rtSync.Close(time.Second, nil, nil)
	ran := false
	if !rtSync.CallUI(context.Background(), func() { ran = true }) || !ran {
		t.Fatal("未绑定调度器时 CallUI 应同步内联执行")
	}

	// 2. 绑定异步主线程泵时同步等待执行完成。
	ch := make(chan func(), 4)
	rtAsync := NewRuntime(RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { ch <- fn },
	})
	stopPump := make(chan struct{})
	go func() {
		for {
			select {
			case fn := <-ch:
				fn()
			case <-stopPump:
				return
			}
		}
	}()
	gotVal := 0
	if !rtAsync.CallUI(context.Background(), func() { gotVal = 42 }) || gotVal != 42 {
		t.Fatalf("绑定调度器时 CallUI 应等待主线程回调完成，got=%d", gotVal)
	}
	close(stopPump)

	// 3. 停泵后 CallUI 在 Runtime.Close 时立即解除阻塞返回 false。
	resCh := make(chan bool, 1)
	go func() {
		resCh <- rtAsync.CallUI(context.Background(), func() {})
	}()
	rtAsync.Close(500*time.Millisecond, nil, nil)
	select {
	case ok := <-resCh:
		if ok {
			t.Fatal("Runtime.Close 取消后 CallUI 应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Runtime.Close 后 CallUI 未及时解除阻塞")
	}
}

func TestRuntimeCallUICancelPreventsLateExecution(t *testing.T) {
	ch := make(chan func(), 4)
	rt := NewRuntime(RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { ch <- fn },
	})
	defer rt.Close(time.Second, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	ran := false
	resCh := make(chan bool, 1)
	go func() {
		resCh <- rt.CallUI(ctx, func() { ran = true })
	}()

	var queued func()
	select {
	case queued = <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("CallUI 未将回调投递至调度队列")
	}
	cancel()
	select {
	case ok := <-resCh:
		if ok {
			t.Fatal("ctx 取消时 CallUI 应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 CallUI 发生阻塞")
	}
	// 恢复 UI 消费后，已取消的闭包不得执行，也不得写调用方栈变量。
	queued()
	if ran {
		t.Fatal("已取消的 CallUI 闭包在 UI 恢复消费后仍被执行")
	}
}

func TestRuntimeCallUICancelBeforeWorkerWakePreventsLateExecution(t *testing.T) {
	ch := make(chan func(), 4)
	rt := NewRuntime(RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { ch <- fn },
	})
	defer rt.Close(time.Second, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	ran := false
	resCh := make(chan bool, 1)
	go func() {
		resCh <- rt.CallUI(ctx, func() { ran = true })
	}()

	var queued func()
	select {
	case queued = <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("CallUI 未将回调投递至调度队列")
	}
	// 主线程取消后不等待后台协程唤醒，立刻消费队列中的回调，仍不得执行 fn。
	cancel()
	queued()
	if ran {
		t.Fatal("ctx 已取消时主线程先于后台唤醒消费回调，CallUI 仍误执行了闭包")
	}
	select {
	case ok := <-resCh:
		if ok {
			t.Fatal("ctx 已取消且闭包未执行时 CallUI 应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 CallUI 未及时返回")
	}
}

func TestRuntimeCallUICloseBeforeWorkerWakePreventsLateExecution(t *testing.T) {
	ch := make(chan func(), 4)
	rt := NewRuntime(RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { ch <- fn },
	})
	defer rt.Close(time.Second, nil, nil)

	ran := false
	resCh := make(chan bool, 1)
	go func() {
		resCh <- rt.CallUI(context.Background(), func() { ran = true })
	}()

	var queued func()
	select {
	case queued = <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("CallUI 未将回调投递至调度队列")
	}
	// 仅关闭 UIDispatcher（模拟 Runtime.Close Step 1 尚未取消 LifeCtx 的窗口）后立刻消费队列回调，仍不得执行 fn。
	rt.UI.Close()
	queued()
	if ran {
		t.Fatal("UIDispatcher 已关闭但 LifeCtx 尚未取消时，主线程先于后台唤醒消费回调仍误执行了闭包")
	}
	select {
	case ok := <-resCh:
		if ok {
			t.Fatal("UIDispatcher 已关闭且闭包未执行时 CallUI 应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("UIDispatcher 关闭后 CallUI 未及时返回")
	}
}

func TestRuntimeExpectAsyncDispatchBuffersStartupAndDropsAfterClose(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	rt.ExpectAsyncDispatch()

	var order []int
	rt.PostUI(func() { order = append(order, 1) })
	callDone := make(chan bool, 1)
	go func() {
		callDone <- rt.CallUI(context.Background(), func() { order = append(order, 2) })
	}()

	// 绑定真窗口前，PostUI 与 CallUI 必须进入启动缓冲而非在后台线程内联执行。
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		rt.UI.dispatchMu.Lock()
		n := len(rt.UI.pending)
		rt.UI.dispatchMu.Unlock()
		if n == 2 {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待启动缓冲入队超时，got=%d", n)
		}
	}
	if len(order) != 0 {
		t.Fatalf("ExpectAsyncDispatch 模式下 BindDispatch 前不应内联执行，got=%v", order)
	}

	rt.BindDispatch(func(fn func()) { fn() })
	select {
	case ok := <-callDone:
		if !ok {
			t.Fatal("BindDispatch 回放后 CallUI 应返回 true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("BindDispatch 回放后 CallUI 未解除阻塞")
	}
	if !slices.Equal(order, []int{1, 2}) {
		t.Fatalf("BindDispatch 应按 FIFO 回放启动期 PostUI 与 CallUI，got=%v", order)
	}

	// Close 后 PostUI 与 CallUI 均不得在后台线程内联执行。
	rt.Close(time.Second, nil, nil)
	afterCloseRan := false
	rt.PostUI(func() { afterCloseRan = true })
	if rt.CallUI(context.Background(), func() { afterCloseRan = true }) {
		t.Fatal("Runtime.Close 后 CallUI 必须返回 false")
	}
	if afterCloseRan {
		t.Fatal("Runtime.Close 后 PostUI/CallUI 不得内联执行")
	}
}

func TestBuildRuntimeConfigPluginEnabledSnapshot(t *testing.T) {
	alphaEnabled := true
	p := prefs.Preferences{
		Plugins: map[string]prefs.PluginPref{
			" plume.alpha ": {Enabled: &alphaEnabled},
			"plume.beta":    {Enabled: prefs.BoolPtr(false)},
			"plume.nil":     {Enabled: nil},
			"   ":           {Enabled: prefs.BoolPtr(true)},
		},
	}
	rt := NewRuntime(RuntimeOptions{
		DataDir:       t.TempDir(),
		InitialConfig: BuildRuntimeConfig(p),
	})
	defer rt.Close(time.Second, nil, nil)

	snap := rt.Config()
	if !snap.IsPluginEnabled("plume.alpha", false) || !snap.IsPluginEnabled("  plume.alpha  ", false) {
		t.Fatal("BuildRuntimeConfig 应对键修剪空格并保留显式 true")
	}
	if snap.IsPluginEnabled("plume.beta", true) {
		t.Fatal("BuildRuntimeConfig 应保留显式 false")
	}
	if !snap.IsPluginEnabled("plume.nil", true) || snap.IsPluginEnabled("plume.nil", false) {
		t.Fatal("Enabled 为 nil 时应回退 defaultEnabled")
	}
	if !snap.IsPluginEnabled("plume.missing", true) || snap.IsPluginEnabled("plume.missing", false) {
		t.Fatal("未记录插件时应回退 defaultEnabled")
	}
	if snap.IsPluginEnabled("   ", false) {
		t.Fatal("空键条目不应写入只读快照")
	}

	// 主线程后续修改原 Preferences.Plugins 与指针值不得影响已发布快照。
	alphaEnabled = false
	p.SetPluginEnabled("plume.beta", true)
	p.SetPluginEnabled("plume.added", true)
	delete(p.Plugins, " plume.alpha ")

	afterMutate := rt.Config()
	if !afterMutate.IsPluginEnabled("plume.alpha", false) {
		t.Fatal("修改原指针与 map 不得影响已发布快照中的 alpha 状态")
	}
	if afterMutate.IsPluginEnabled("plume.beta", true) {
		t.Fatal("修改原 Preferences.Plugins 不得影响已发布快照中的 beta 状态")
	}
	if afterMutate.IsPluginEnabled("plume.added", false) {
		t.Fatal("新增到原 Preferences.Plugins 的条目不得泄露到旧快照")
	}

	// SyncRuntimeConfig 发布新快照后，后台可读到最新偏好。
	a := &App{RT: rt, Prefs: prefs.NewStore(p)}
	a.SyncRuntimeConfig()
	synced := rt.Config()
	if !synced.IsPluginEnabled("plume.beta", false) || !synced.IsPluginEnabled("plume.added", false) {
		t.Fatal("SyncRuntimeConfig 应发布主线程最新插件启停状态")
	}
}

func TestUIDispatcherEvictsPendingCallUIWakesAndReturnsFalse(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	defer rt.Close(time.Second, nil, nil)
	rt.ExpectAsyncDispatch()

	var evictedRan atomic.Bool
	resCh := make(chan bool, 1)
	go func() {
		resCh <- rt.CallUI(context.Background(), func() { evictedRan.Store(true) })
	}()

	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		rt.UI.dispatchMu.Lock()
		n := len(rt.UI.pending)
		rt.UI.dispatchMu.Unlock()
		if n == 1 {
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待 CallUI 入启动缓冲超时，got=%d", n)
		}
	}

	var postCount atomic.Int32
	for range maxPendingStartupDispatches {
		rt.PostUI(func() { postCount.Add(1) })
	}

	select {
	case ok := <-resCh:
		if ok {
			t.Fatal("启动队列满额淘汰 CallUI 时必须返回 false，不得误报 true")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("启动队列满额淘汰 CallUI 时未立即唤醒等待方")
	}

	rt.BindDispatch(func(fn func()) { fn() })
	if evictedRan.Load() {
		t.Fatal("被淘汰的 CallUI 回调在 BindDispatch 后不得执行")
	}
	if got := postCount.Load(); got != maxPendingStartupDispatches {
		t.Fatalf("剩余启动队列回调应全部回放，got=%d want=%d", got, maxPendingStartupDispatches)
	}
}

func TestUIDispatcherAsyncStatesAndSubmitSessionWrite(t *testing.T) {
	// 1. 无头同步态：IsAsyncUI=false, AcceptsDispatch=false。
	rtSync := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	defer rtSync.Close(time.Second, nil, nil)
	if rtSync.IsAsyncUI() || rtSync.AcceptsDispatch() || rtSync.HasDispatch() {
		t.Fatalf("无头同步态标志异常：async=%v accepts=%v has=%v", rtSync.IsAsyncUI(), rtSync.AcceptsDispatch(), rtSync.HasDispatch())
	}

	// 2. 启动期待绑定态（ExpectAsyncDispatch）：IsAsyncUI=true, AcceptsDispatch=true, HasDispatch=false。
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	rt.ExpectAsyncDispatch()
	if !rt.IsAsyncUI() || !rt.AcceptsDispatch() || rt.HasDispatch() {
		t.Fatalf("启动期待绑定态标志异常：async=%v accepts=%v has=%v", rt.IsAsyncUI(), rt.AcceptsDispatch(), rt.HasDispatch())
	}

	// 无 Store 且处于异步 UI 态时，IsTopLevelSession 不得跨线程直读 a.Sessions（不命中子会话，返回安全默认值 true）；
	// 对照同步态（!IsAsyncUI）则会读取 a.Sessions 并识别出子会话返回 false。
	childSessions := []session.Summary{{ID: "s-child", ParentSessionID: "s-parent", Owner: "plume.subagents"}}
	if (&App{RT: rtSync, Sessions: childSessions}).IsTopLevelSession("s-child") {
		t.Fatal("无头同步态且 Store 为空时 IsTopLevelSession 应读取 a.Sessions 识别子会话")
	}
	if !(&App{RT: rt, Sessions: childSessions}).IsTopLevelSession("s-child") {
		t.Fatal("异步 UI 态且 Store 为空时 IsTopLevelSession 不应直读 a.Sessions")
	}

	// SubmitSessionWrite 在启动期待绑定态应异步落盘并把 finish 缓存到启动 FIFO，而非同步内联执行。
	writeDone := make(chan struct{})
	var finishVal atomic.Int32
	ok := SubmitSessionWrite(rt, func() (int, error) {
		close(writeDone)
		return 77, nil
	}, func(v int, _ error) {
		finishVal.Store(int32(v))
	})
	if !ok {
		t.Fatal("启动期待绑定态 SubmitSessionWrite 应返回 true")
	}
	select {
	case <-writeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("等待 SubmitSessionWrite 后台写入完成超时")
	}
	if finishVal.Load() != 0 {
		t.Fatalf("BindDispatch 前 finish 不得提前执行，got=%d", finishVal.Load())
	}

	// 3. 已绑定态：BindDispatch 回放 finish。
	rt.BindDispatch(func(fn func()) { fn() })
	if !rt.IsAsyncUI() || !rt.AcceptsDispatch() || !rt.HasDispatch() {
		t.Fatalf("已绑定态标志异常：async=%v accepts=%v has=%v", rt.IsAsyncUI(), rt.AcceptsDispatch(), rt.HasDispatch())
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && finishVal.Load() != 77 {
		time.Sleep(5 * time.Millisecond)
	}
	if finishVal.Load() != 77 {
		t.Fatalf("BindDispatch 后应回放 finish，got=%d want=77", finishVal.Load())
	}

	// 4. Close 后态：IsAsyncUI=true, AcceptsDispatch=false，SubmitSessionWrite 必须拒绝而不得回落同步执行。
	rt.Close(time.Second, nil, nil)
	if !rt.IsAsyncUI() || rt.AcceptsDispatch() || rt.HasDispatch() {
		t.Fatalf("Close 后标志异常：async=%v accepts=%v has=%v", rt.IsAsyncUI(), rt.AcceptsDispatch(), rt.HasDispatch())
	}
	closedRan := false
	if SubmitSessionWrite(rt, func() (int, error) {
		closedRan = true
		return 1, nil
	}, func(int, error) {
		closedRan = true
	}) {
		t.Fatal("异步 UI Close 后 SubmitSessionWrite 必须返回 false")
	}
	if closedRan {
		t.Fatal("异步 UI Close 后 SubmitSessionWrite 不得同步回落执行 write/finish")
	}
}

func TestRuntimeCloseConcurrentSpawnStress(t *testing.T) {
	// 1. 高并发交错压测：多协程同时 Spawn/TrySpawn/WaitTurns 与 Runtime.Close 竞争，零竞态零 panic。
	for range 8 {
		rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
		start := make(chan struct{})
		var producers sync.WaitGroup
		for range 8 {
			producers.Go(func() {
				<-start
				for range 40 {
					rt.Spawn(func() {})
					_ = rt.TrySpawn(func() {})
				}
			})
		}
		waiterDone := make(chan struct{})
		go func() {
			defer close(waiterDone)
			<-start
			rt.WaitTurns()
		}()
		close(start)
		rt.Close(time.Second, nil, nil)
		producers.Wait()
		<-waiterDone

		ranAfterClose := false
		if rt.TrySpawn(func() { ranAfterClose = true }) {
			t.Fatal("Runtime.Close 后 TrySpawn 必须返回 false")
		}
		rt.Spawn(func() { ranAfterClose = true })
		rt.WaitTurns()
		if ranAfterClose {
			t.Fatal("Runtime.Close 后 Spawn/TrySpawn 不得执行新任务")
		}
	}

	// 2. 超时排空安全：单个滞留任务超时后 Close 立即返回，后续并发 TrySpawn 安全拒绝，滞留任务稍后退出零竞态。
	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	releaseSlow := make(chan struct{})
	started := make(chan struct{})
	if !rt.TrySpawn(func() {
		close(started)
		<-releaseSlow
	}) {
		t.Fatal("关停前 TrySpawn 应成功")
	}
	<-started

	t0 := time.Now()
	rt.Close(30*time.Millisecond, nil, nil)
	if elapsed := time.Since(t0); elapsed > time.Second {
		t.Fatalf("滞留任务超时排空耗时过长: %v", elapsed)
	}
	if rt.TrySpawn(func() { t.Error("Close 超时返回后仍不得启动新任务") }) {
		t.Fatal("Close 超时返回后 TrySpawn 必须返回 false")
	}
	close(releaseSlow)
	rt.WaitTurns()

	// 3. 零值 Runtime 同样支持 Spawn/TrySpawn/WaitTurns/Close。
	var zeroRT Runtime
	var zeroRan atomic.Bool
	zeroRT.Spawn(func() { zeroRan.Store(true) })
	zeroRT.WaitTurns()
	if !zeroRan.Load() {
		t.Fatal("零值 Runtime 应支持 Spawn 与 WaitTurns")
	}
	zeroRT.Close(time.Second, nil, nil)
	if zeroRT.TrySpawn(func() {}) {
		t.Fatal("零值 Runtime Close 后 TrySpawn 应返回 false")
	}
}

func TestRuntimeBindDispatchUpgradeAndDowngrade(t *testing.T) {
	rt := NewRuntime(RuntimeOptions{})
	rt.ExpectAsyncDispatch()

	var trace []string
	// 1. 启动缓冲期入队，先由阶段一（win.Update）冲刷。
	rt.PostUI(func() { trace = append(trace, "boot") })
	stage1 := func(fn func()) {
		trace = append(trace, "stage1")
		fn()
	}
	stage2 := func(fn func()) {
		trace = append(trace, "stage2")
		fn()
	}

	rt.BindDispatch(stage1)
	rt.PostUI(func() { trace = append(trace, "p1") })

	// 2. 视图挂载后升级为阶段二（c.Post）。
	rt.BindDispatch(stage2)
	rt.PostUI(func() { trace = append(trace, "p2") })

	// 3. 视图卸载或关窗时平滑回退至阶段一（win.Update），不丢回调。
	rt.BindDispatch(stage1)
	rt.PostUI(func() { trace = append(trace, "p3") })

	want := []string{"stage1", "boot", "stage1", "p1", "stage2", "p2", "stage1", "p3"}
	if len(trace) != len(want) {
		t.Fatalf("BindDispatch 升降级执行序列异常：got=%v want=%v", trace, want)
	}
	for i := range want {
		if trace[i] != want[i] {
			t.Fatalf("BindDispatch 升降级序列第 %d 项不匹配：got=%v want=%v", i, trace, want)
		}
	}
}

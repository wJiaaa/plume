// panel_terminal_exec_async_test.go 模拟真机异步 postMain Update 队列，验证托管终端执行器零死锁、ctx/LifeCtx 取消防护、StopTabImmediate 与复用空闲交互终端退出释放。
package terminal

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
)

func TestExecutorAsyncUpdateQueueNoDeadlockStopTabAndExitCallback(t *testing.T) {
	// 模拟真机 mygo.Window.Update：异步排入单线程主循环队列，只有当前 UI 回调返回后才会执行排队任务。
	// 旧代码若在主线程中调用 runOnUI(Update + <-done) 必然 100% 永久死锁。
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	defer lifeCancel()

	uiQueue := make(chan func(), 64)
	drainUI := func() {
		for {
			select {
			case fn := <-uiQueue:
				fn()
			default:
				return
			}
		}
	}

	app := &state.App{
		RT:        state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
		CurrentID: "s1",
	}
	app.RT.LifeCtx = lifeCtx
	t.Cleanup(func() { app.RT.Close(time.Second, nil, nil) })

	frame := newFakePanelFrame(func() string { return app.CurrentID })
	host := frame.bindHost(&Host{})

	var mu sync.Mutex
	terms := map[string]*fakePTYTerm{}
	exec := NewExecutorWithOptions(app, ExecutorOptions{
		Host:          host,
		PollInterval:  10 * time.Millisecond,
		DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
		CreateTerm: func(dir string, extraEnv map[string]string) (ptyTerm, error) {
			ft := newFakePTYTerm(dir, extraEnv)
			mu.Lock()
			terms[dir] = ft
			mu.Unlock()
			return ft, nil
		},
	})

	type exitEvent struct {
		sid, tabID string
		code       int
	}
	globalExitCh := make(chan exitEvent, 8)
	exec.SetOnTabExit(func(sessionID, tabID string, exitCode int) {
		globalExitCh <- exitEvent{sid: sessionID, tabID: tabID, code: exitCode}
	})

	// 1. 模拟在 UI 主线程回调内同步调用 RunFromUIWithExit、RevealTab、Reveal、CloseByTag、CloseByTagImmediate 与 StopTabImmediate：
	// 在 uiQueue 尚未被消费（同线程）时必须全部零阻塞返回！
	doneMain := make(chan struct{})
	var tab1ID, tab2ID, tab3ID string
	var exit1Calls, exit2Calls int
	go func() {
		defer close(doneMain)
		res1, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
			SessionID: "s1",
			CWD:       "/repo/dev1",
			Command:   "npm run dev",
			Tag:       "stop-on-archive",
			Reveal:    false,
		}, func(tabID string, exitCode int) {
			exit1Calls++
		})
		if err != nil {
			t.Errorf("UI 主线程 RunFromUIWithExit 失败：%v", err)
			return
		}
		tab1ID = res1.TabID

		res2, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
			SessionID: "s1",
			CWD:       "/repo/dev2",
			Command:   "pnpm watch",
			Tag:       "stop-on-archive",
			Reveal:    false,
		}, func(tabID string, exitCode int) {
			exit2Calls++
		})
		if err != nil {
			t.Errorf("UI 主线程启动第 2 个终端失败：%v", err)
			return
		}
		tab2ID = res2.TabID

		res3, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
			SessionID: "s1",
			CWD:       "/repo/keep",
			Command:   "echo keep",
			Reveal:    false,
		}, nil)
		if err != nil {
			t.Errorf("UI 主线程启动普通终端失败：%v", err)
			return
		}
		tab3ID = res3.TabID

		// 主线程直跑 RevealTab 与异步 Reveal 均不得阻塞。
		exec.RevealTab("s1", tab1ID)
		s1 := frame.session("s1")
		if !s1.open || s1.activeTabID != s1.tabIDs[0] {
			t.Errorf("RevealTab 应当帧激活目标标签：open=%v active=%d", s1.open, s1.activeTabID)
		}
		exec.Reveal("s1", tab3ID)

		// 主线程调 StopTabImmediate 停止 tab1：PTY 立即关闭并当帧摘除标签，零死锁。
		if err := exec.StopTabImmediate("s1", tab1ID); err != nil {
			t.Errorf("StopTabImmediate 失败：%v", err)
		}
		if err := exec.StopTabImmediate("s1", tab1ID); !errors.Is(err, ErrTabNotFound) {
			t.Errorf("重复 StopTabImmediate 应返回 ErrTabNotFound，got=%v", err)
		}

		// 主线程直接调 CloseByTag（模拟 OnSessionArchived 在 UI 主线程直调）：绝不死锁！
		exec.CloseByTag("s1", "stop-on-archive")
		// CloseByTagImmediate 同样零阻塞安全幂等。
		exec.CloseByTagImmediate("s1", "stop-on-archive")
	}()

	select {
	case <-doneMain:
	case <-time.After(2 * time.Second):
		t.Fatal("主线程同步调用终端执行器方法发生死锁")
	}

	// 消费异步排队的 UI 任务，验证 tab1/tab2 已被摘除、仅剩 tab3，且退出回调恰好触发。
	drainUI()
	mu.Lock()
	dev1Closed := terms["/repo/dev1"].IsClosed()
	dev2Closed := terms["/repo/dev2"].IsClosed()
	keepClosed := terms["/repo/keep"].IsClosed()
	mu.Unlock()
	if !dev1Closed || !dev2Closed || keepClosed {
		t.Fatalf("PTY 关闭状态异常：dev1=%v dev2=%v keep=%v", dev1Closed, dev2Closed, keepClosed)
	}
	s1 := frame.session("s1")
	if len(s1.tabIDs) != 1 || s1.activeTabID != s1.tabIDs[0] {
		t.Fatalf("消费 UI 队列后应仅剩普通标签 tab3：tabs=%v active=%d", s1.tabIDs, s1.activeTabID)
	}
	if exit1Calls != 1 || exit2Calls != 1 {
		t.Fatalf("停止/归档关闭应各自触发 1 次 onExit 回调：exit1=%d exit2=%d", exit1Calls, exit2Calls)
	}
	if len(globalExitCh) != 2 {
		t.Fatalf("全局 SetOnTabExit 应收到 2 条退出事件，got=%d", len(globalExitCh))
	}
	for range 2 {
		<-globalExitCh
	}

	// 2. 验证后台协程调用正式 Run(WaitForExit: true) 入口：经安全 runOnUI 启动，泵出 uiQueue 后哨兵检测到退出码 7 并触发全局退出回调。
	asyncDoneCh := make(chan bgjobs.TerminalRunResult, 1)
	go func() {
		res, err := exec.Run(context.Background(), bgjobs.TerminalRunOptions{
			SessionID:   "s1",
			CWD:         "/repo/async",
			Command:     "make build",
			WaitForExit: true,
		})
		if err != nil {
			t.Errorf("后台 Run 失败：%v", err)
			return
		}
		asyncDoneCh <- res
	}()

	var asyncRes bgjobs.TerminalRunResult
	deadline := time.After(3 * time.Second)
	for {
		select {
		case asyncRes = <-asyncDoneCh:
			goto gotAsync
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatal("等待后台 Run 完成超时")
		}
	}
gotAsync:
	mu.Lock()
	asyncTerm := terms["/repo/async"]
	mu.Unlock()
	sent := <-asyncTerm.onSendCh
	m := sentinelTokenRe.FindStringSubmatch(sent)
	if len(m) != 2 {
		t.Fatalf("后台 Run(WaitForExit) 未注入退出码哨兵：%q", sent)
	}
	asyncTerm.SetViewportRows(
		terminal.Viewport{Rows: 2, Cols: 80, Total: 2, AtBottom: true},
		[]string{"__PLUME_EXIT_" + m[1] + "__:7", ""},
	)
	select {
	case er := <-asyncRes.Completion:
		if !er.HasCode || er.ExitCode != 7 {
			t.Fatalf("哨兵退出码异常：%+v", er)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("等待哨兵完成超时")
	}
	for {
		select {
		case ev := <-globalExitCh:
			if ev.tabID != asyncRes.TabID || ev.code != 7 {
				t.Fatalf("全局退出事件不匹配：%+v want tab=%s code=7", ev, asyncRes.TabID)
			}
			goto gotSentinelExit
		case fn := <-uiQueue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("等待退出回调超时")
		}
	}
gotSentinelExit:
	sentinelExitCh := make(chan int, 1)

	// 3. 验证 runOnUI 在 Update 队列无人消费时支持 ctx 取消退出，且事后排空也不创建孤儿终端。
	tabsBeforeCancel := len(s1.tabIDs)
	cancelCtx, cancelFn := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := exec.Run(cancelCtx, bgjobs.TerminalRunOptions{
			SessionID: "s1",
			CWD:       "/repo/canceled",
			Command:   "echo never",
		})
		errCh <- err
	}()
	pendingUI := <-uiQueue
	cancelFn()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ctx 取消时 runOnUI 应返回 context.Canceled，got=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后 runOnUI 发生阻塞未返回")
	}
	pendingUI()
	if len(s1.tabIDs) != tabsBeforeCancel {
		t.Fatalf("已取消的 runOnUI 闭包事后执行不得创建孤儿终端：before=%d after=%d", tabsBeforeCancel, len(s1.tabIDs))
	}

	// 4. 验证自然退出（底层 PTY Done）自动触发单次退出回调。
	resNat, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       "/repo/natural",
		Command:   "sleep 1",
	}, func(_ string, code int) {
		sentinelExitCh <- code
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	natTerm := terms["/repo/natural"]
	mu.Unlock()
	natTerm.finish()
	for {
		select {
		case <-sentinelExitCh:
			goto gotNatural
		case fn := <-uiQueue:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("自然退出未触发 onExit 回调")
		}
	}
gotNatural:
	evNat := <-globalExitCh
	if evNat.tabID != resNat.TabID {
		t.Fatalf("自然退出全局事件 tabID 不匹配：got=%q want=%q", evNat.tabID, resNat.TabID)
	}

	// 5. 验证 app.LifeCtx 取消时，阻塞在 Update 队列中的 runOnUI 立即解除返回 context.Canceled。
	lifeErrCh := make(chan error, 1)
	go func() {
		_, err := exec.Run(context.Background(), bgjobs.TerminalRunOptions{
			SessionID: "s1",
			CWD:       "/repo/after-life",
			Command:   "echo bye",
		})
		lifeErrCh <- err
	}()
	pendingAfterLife := <-uiQueue
	lifeCancel()
	select {
	case err := <-lifeErrCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("LifeCtx 取消时 runOnUI 应立即返回 context.Canceled，got=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("LifeCtx 取消后 runOnUI 发生阻塞泄漏")
	}
	pendingAfterLife()
	_ = tab2ID
}

// TestExecutorReusePlainIdleTerminalCreateTermNilFiresOnExit 验证 UI P1-2（先红后绿）：
// 真机路径（createTerm == nil）下复用用户手动打开、未挂原生 Executor OnExit 的普通空闲终端运行项目脚本时，
// 必须仍经 watchTabDone 监听 PTY 退出并触发 onExit / SetOnTabExit 清理 RunningScripts[sid]；
// 而 openManagedTab 新建的原生托管终端（nativeExitHooked == true）仅触发 1 次回调不重复触发。
func TestExecutorReusePlainIdleTerminalCreateTermNilFiresOnExit(t *testing.T) {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	defer lifeCancel()

	dir := t.TempDir()
	uiQueue := make(chan func(), 64)
	app := &state.App{
		RT:        state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
		CurrentID: "s1",
	}
	app.RT.LifeCtx = lifeCtx
	t.Cleanup(func() { app.RT.Close(time.Second, nil, nil) })

	frame := newFakePanelFrame(func() string { return app.CurrentID })
	h := frame.bindHost(&Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
			OnPersistNeeded: func(int) {},
		},
	})
	t.Cleanup(func() {
		leaf := NewLeaf(app, h)
		for id := range h.tabs {
			leaf.Dispose(id)
		}
	})

	// 1. 模拟用户手动打开一个普通空闲终端（走 StartTab，没有挂 Executor 的原生 OnExit 钩子）。
	plainRef, ok := h.OpenTerminalTab("s1", true, func(ref statewf.PanelTabRef) error {
		StartTab(app, h, ref, dir)
		return nil
	})
	if !ok {
		t.Fatal("创建测试普通终端标签失败")
	}
	plainState := h.tab(plainRef.ID)
	if plainState == nil || plainState.Term == nil {
		t.Fatalf("启动测试普通终端失败: %+v", plainState)
	}

	// 2. 使用生产默认 NewExecutor(app, h)（createTerm == nil）。
	exec := NewExecutor(app, h)
	type exitEvt struct {
		sid, tabID string
	}
	globalCh := make(chan exitEvt, 4)
	exec.SetOnTabExit(func(sessionID, tabID string, _ int) {
		globalCh <- exitEvt{sid: sessionID, tabID: tabID}
	})

	onExitCh := make(chan string, 4)
	res, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       dir,
		Command:   "exit 0",
		Title:     "Reusable Script",
		ReuseIdle: true,
		Reveal:    true,
	}, func(tabID string, _ int) {
		onExitCh <- tabID
	})
	if err != nil {
		t.Fatalf("RunFromUIWithExit 复用普通空闲终端失败: %v", err)
	}
	if res.TabID != "term-1" || len(frame.session("s1").tabIDs) != 1 {
		t.Fatalf("应复用已有普通空闲终端 term-1，got tabID=%q tabs=%v", res.TabID, frame.session("s1").tabIDs)
	}

	// 泵出 UI 队列，等待 shell 执行 exit 0 自然退出后自动触发 onExit 与 SetOnTabExit。
	deadline := time.After(4 * time.Second)
	gotLocal, gotGlobal := false, false
	for !gotLocal || !gotGlobal {
		select {
		case tid := <-onExitCh:
			if tid != res.TabID {
				t.Fatalf("onExit tabID 不匹配: got=%q want=%q", tid, res.TabID)
			}
			gotLocal = true
		case ev := <-globalCh:
			if ev.sid != "s1" || ev.tabID != res.TabID {
				t.Fatalf("SetOnTabExit 事件不匹配: got=%+v want s1/%s", ev, res.TabID)
			}
			gotGlobal = true
		case fn := <-uiQueue:
			fn()
		case <-deadline:
			t.Fatalf("createTerm==nil 复用无 OnExit 钩子的普通空闲终端退出后未触发清理回调: local=%v global=%v", gotLocal, gotGlobal)
		}
	}

	// 3. 验证 openManagedTab 新开带 tag 终端（createTerm == nil）通过原生 OnExit 恰触发 1 次退出回调。
	managedExitCount := 0
	managedCh := make(chan string, 4)
	res2, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       dir,
		Command:   "exit 0",
		Tag:       "stop-on-archive",
		Reveal:    false,
	}, func(tabID string, _ int) {
		managedExitCount++
		managedCh <- tabID
	})
	if err != nil {
		t.Fatalf("RunFromUIWithExit 新建托管终端失败: %v", err)
	}

	deadline2 := time.After(4 * time.Second)
	for managedExitCount == 0 {
		select {
		case tid := <-managedCh:
			if tid != res2.TabID {
				t.Fatalf("托管终端 onExit tabID 不匹配: got=%q want=%q", tid, res2.TabID)
			}
		case fn := <-uiQueue:
			fn()
		case <-deadline2:
			t.Fatal("openManagedTab 原生托管终端退出后未触发 onExit")
		}
	}
	// 消费可能残留的排队 UI 任务，确认不重复触发。
	drainDone := false
	for !drainDone {
		select {
		case fn := <-uiQueue:
			fn()
		default:
			drainDone = true
		}
	}
	if managedExitCount != 1 {
		t.Fatalf("原生托管终端退出回调应恰触发 1 次，实际=%d", managedExitCount)
	}
}

func TestExecutorReusedInteractiveTerminalReleasesOnShellIdleAndStaysReusable(t *testing.T) {
	uiQueue := make(chan func(), 64)
	drainUI := func() {
		for {
			select {
			case fn := <-uiQueue:
				fn()
			default:
				return
			}
		}
	}

	dir := t.TempDir()
	app := &state.App{
		RT:        state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { uiQueue <- fn }}),
		CurrentID: "s1",
	}
	t.Cleanup(func() { app.RT.Close(time.Second, nil, nil) })

	frame := newFakePanelFrame(func() string { return app.CurrentID })
	h := frame.bindHost(&Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Conn = newBlockingTermConn()
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
			OnPersistNeeded: func(int) {},
		},
	})
	t.Cleanup(func() {
		leaf := NewLeaf(app, h)
		for id := range h.tabs {
			leaf.Dispose(id)
		}
	})

	plainRef, ok := h.OpenTerminalTab("s1", true, func(ref statewf.PanelTabRef) error {
		StartTab(app, h, ref, dir)
		return nil
	})
	if !ok {
		t.Fatal("创建测试交互终端失败")
	}
	st := h.tab(plainRef.ID)
	if st == nil || st.Term == nil {
		t.Fatal("交互终端未启动")
	}
	st.Term.Feed([]byte("\x1b]133;A\a\x1b]133;B\a"))
	drainUI()

	exec := NewExecutor(app, h)
	var exited []int
	res1, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       dir,
		Command:   "npm test",
		ReuseIdle: true,
		Reveal:    true,
	}, func(_ string, code int) {
		exited = append(exited, code)
	})
	if err != nil {
		t.Fatalf("首次复用运行失败：%v", err)
	}

	// 模拟交互 Shell 执行命令（133;C）后返回提示符（133;D;0 + 133;A），终端未退出但脚本已完成。
	st.Term.Feed([]byte("\x1b]133;C\a"))
	drainUI()
	if len(exited) != 0 {
		t.Fatalf("命令仍在运行期间不应提前触发退出回调：%v", exited)
	}
	st.Term.Feed([]byte("\x1b]133;D;0\a\x1b]133;A\a"))
	drainUI()
	if len(exited) != 1 || exited[0] != 0 {
		t.Fatalf("复用交互终端从 Running 转 Idle 后应准确触发 1 次退出回调(code=0)，got=%v", exited)
	}

	// 交互终端仍存活且空闲，可立即被二次脚本再次复用并独立触发回调。
	res2, err := exec.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID: "s1",
		CWD:       dir,
		Command:   "go test ./...",
		ReuseIdle: true,
	}, func(_ string, code int) {
		exited = append(exited, code)
	})
	if err != nil || res2.TabID != res1.TabID {
		t.Fatalf("释放后的交互终端应可继续被复用：res1=%s res2=%s err=%v", res1.TabID, res2.TabID, err)
	}
	st.Term.Feed([]byte("\x1b]133;C\a"))
	st.Term.Feed([]byte("\x1b]133;D;2\a\x1b]133;A\a"))
	drainUI()
	if len(exited) != 2 || exited[1] != 2 {
		t.Fatalf("二次复用命令完成后应独立回调退出码 2，got=%v", exited)
	}
}

func TestRunWaitForExitRejectsClosedTabAndWatchReturnsImmediately(t *testing.T) {
	// 1. 直接调用 watchExitSentinel：closed 或 term==nil 时必须立即回报取消并关闭输出通道，不起 80ms ticker。
	exec := NewExecutorWithOptions(nil, ExecutorOptions{PollInterval: 80 * time.Millisecond})
	out := make(chan bgjobs.TerminalExitResult, 1)
	closedTab := &managedTermTab{tabID: "term-closed", closed: true, term: nil}
	done := make(chan struct{})
	go func() {
		exec.watchExitSentinel(context.Background(), closedTab, "tok", nil, out)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("closed/nil term 下 watchExitSentinel 发生阻塞泄漏")
	}
	res, ok := <-out
	if !ok || !errors.Is(res.Err, context.Canceled) {
		t.Fatalf("closed/nil term 应回报 context.Canceled，got=%+v ok=%v", res, ok)
	}

	// 2. runInternal 在 startTermTab 返回时若标签已并发关闭（term==nil），必须拒绝启动退出监控并返回错误。
	host := &Host{
		Deps: Deps{
			OpenTerminalTab: func(sid string, _ bool, init func(ref statewf.PanelTabRef) error) (statewf.PanelTabRef, bool) {
				ref := statewf.PanelTabRef{ID: 7, Kind: string(statewf.PanelTerminal), Owner: statewf.PanelOwnerKey{SessionID: sid}}
				if err := init(ref); err != nil {
					return statewf.PanelTabRef{}, false
				}
				return ref, true
			},
		},
	}
	execClosed := NewExecutorWithOptions(&state.App{CurrentID: "s1"}, ExecutorOptions{
		Host:          host,
		PollInterval:  80 * time.Millisecond,
		DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
	})
	execClosed.startTermTab = func(st *TabState, _ map[string]string, _ func(int)) {
		// 模拟启动期间被并发关闭：置 mt.closed=true 且 st.Term 有效以通过占位回滚检查，但 candidate.term 保持 nil。
		term, err := terminal.New(terminal.Options{Conn: newBlockingTermConn(), ShellIntegration: false})
		if err != nil {
			t.Fatalf("create blocking terminal failed: %v", err)
		}
		st.Term = term
		t.Cleanup(func() { _ = term.Close() })
		execClosed.mu.Lock()
		if mt := execClosed.byPanelID[st.ID]; mt != nil {
			mt.closed = true
		}
		execClosed.mu.Unlock()
	}
	runRes, err := execClosed.RunFromUIWithExit(context.Background(), bgjobs.TerminalRunOptions{
		SessionID:   "s1",
		CWD:         t.TempDir(),
		Command:     "echo hi",
		WaitForExit: true,
	}, nil)
	if err == nil {
		t.Fatalf("并发关闭且 term==nil 时 RunFromUIWithExit(WaitForExit) 应返回错误，got=%+v", runRes)
	}
	if runRes.Completion != nil {
		t.Fatal("并发关闭失败路径不应返回未关闭或挂起的 Completion 通道")
	}
}

func TestStopTerminalCleansManagedByPanelIDOnRestart(t *testing.T) {
	app := &state.App{CurrentID: "s1"}
	host := &Host{}
	exec := NewExecutorWithOptions(app, ExecutorOptions{
		Host:          host,
		PollInterval:  20 * time.Millisecond,
		DetectDialect: func() bgjobs.TerminalShellDialect { return bgjobs.TerminalShellPOSIX },
	})
	ref := statewf.PanelTabRef{ID: 42, Kind: string(statewf.PanelTerminal), Owner: statewf.PanelOwnerKey{SessionID: "s1"}}
	st := host.ensureTab(ref)
	oldTerm := newFakePTYTerm(t.TempDir(), nil)
	mt := &managedTermTab{
		tabID:      "term-42",
		panelTabID: ref.ID,
		sessionID:  "s1",
		term:       oldTerm,
		stopWatch:  make(chan struct{}),
		statusCh:   make(chan terminal.ShellStatus, 4),
	}
	exec.mu.Lock()
	exec.tabs[mt.tabID] = mt
	exec.byPanelID[ref.ID] = mt
	exec.mu.Unlock()

	// stopTerminal 是 restartTerminalTab / Restore / startTab 的公共停机入口；
	// 即使 st.Term 被替身替换或重启，也应回收旧 byPanelID 映射。
	// 1. st.Term != nil 时 stopTerminal 关闭并清理旧 byPanelID 映射。
	term, err := terminal.New(terminal.Options{Conn: newBlockingTermConn(), ShellIntegration: false})
	if err != nil {
		t.Fatalf("create blocking terminal failed: %v", err)
	}
	st.Term = term
	newView(app, host).stopTerminal(st)

	exec.mu.Lock()
	_, hasPanel := exec.byPanelID[ref.ID]
	_, hasTab := exec.tabs[mt.tabID]
	closed := mt.closed
	exec.mu.Unlock()
	if hasPanel || hasTab || !closed {
		t.Fatalf("stopTerminal 后应清理托管死句柄：hasPanel=%v hasTab=%v closed=%v", hasPanel, hasTab, closed)
	}

	// 2. st.Term == nil 时 stopTerminal 仍须无条件回收残留的旧 byPanelID 映射。
	mtNil := &managedTermTab{
		tabID:      "term-42-stale",
		panelTabID: ref.ID,
		sessionID:  "s1",
		term:       oldTerm,
		stopWatch:  make(chan struct{}),
		statusCh:   make(chan terminal.ShellStatus, 4),
	}
	exec.mu.Lock()
	exec.tabs[mtNil.tabID] = mtNil
	exec.byPanelID[ref.ID] = mtNil
	exec.mu.Unlock()
	st.Term = nil
	newView(app, host).stopTerminal(st)

	exec.mu.Lock()
	_, hasNilPanel := exec.byPanelID[ref.ID]
	_, hasNilTab := exec.tabs[mtNil.tabID]
	nilClosed := mtNil.closed
	exec.mu.Unlock()
	if hasNilPanel || hasNilTab || !nilClosed {
		t.Fatalf("st.Term==nil 时 stopTerminal 仍应清理托管死句柄：hasPanel=%v hasTab=%v closed=%v", hasNilPanel, hasNilTab, nilClosed)
	}
}

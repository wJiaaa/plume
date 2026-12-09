// manager_deadlock_test.go 模拟真实 macOS 单通道主线程调度队列（精确复现 mygo.onMain 行为），
// 验证 #015 根因 #1（Manager 持 m.mu 调用 PageHandle.IsLoading 触发 AB-BA 主线程死锁）的先红后绿回归。
package browser

import (
	"bytes"
	"context"
	"errors"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeMainLoop 精确模拟 mygo/loop.go 的单线程主事件循环：
// - 主线程自身调用 OnMain 直接原地执行；
// - 非主线程调用 OnMain 投递到主线程队列并同步阻塞等待主线程消费返回。
type fakeMainLoop struct {
	mainGID atomic.Uint64
	tasks   chan func()
	stopCh  chan struct{}
	doneCh  chan struct{}
	once    sync.Once
}

func newFakeMainLoop() *fakeMainLoop {
	l := &fakeMainLoop{
		tasks:  make(chan func(), 128),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
	ready := make(chan struct{})
	go func() {
		defer close(l.doneCh)
		l.mainGID.Store(currentGoroutineID())
		close(ready)
		for {
			select {
			case <-l.stopCh:
				return
			case fn := <-l.tasks:
				if fn != nil {
					fn()
				}
			}
		}
	}()
	<-ready
	return l
}

func (l *fakeMainLoop) Stop() {
	l.once.Do(func() {
		close(l.stopCh)
	})
	select {
	case <-l.doneCh:
	case <-time.After(time.Second):
	}
}

// OnMain 等价于 mygo.onMain：主线程原地运行，后台线程同步阻塞等待主线程执行。
func (l *fakeMainLoop) OnMain(fn func()) bool {
	if currentGoroutineID() == l.mainGID.Load() {
		fn()
		return true
	}
	done := make(chan struct{})
	wrapped := func() {
		defer close(done)
		fn()
	}
	select {
	case l.tasks <- wrapped:
	case <-l.stopCh:
		return false
	}
	select {
	case <-done:
		return true
	case <-l.stopCh:
		return false
	}
}

// Post 异步投递任务到模拟主线程执行。
func (l *fakeMainLoop) Post(fn func()) {
	select {
	case l.tasks <- fn:
	case <-l.stopCh:
	}
}

func currentGoroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	line := buf[:n]
	const prefix = "goroutine "
	if !bytes.HasPrefix(line, []byte(prefix)) {
		return 0
	}
	rest := line[len(prefix):]
	idx := bytes.IndexByte(rest, ' ')
	if idx <= 0 {
		return 0
	}
	id, _ := strconv.ParseUint(string(rest[:idx]), 10, 64)
	return id
}

// onMainDriver 的 NewPage 与句柄 IsLoading/Load/SetViewport/Close 均经 fakeMainLoop.OnMain 执行，
// 精确复现 macOS WKWebView 在 MyGo 下的线程调度约束。
type onMainDriver struct {
	loop          *fakeMainLoop
	onIsLoadingIn func() // 后台进入 IsLoading 且尚未切到主线程前的同步探针
	onNewPageIn   func() // 后台进入 NewPage 且尚未切到主线程前的同步探针
	newPageCalls  atomic.Int32
}

func (d *onMainDriver) NewPage(ctx context.Context, _ string, _ string, target ResolvedTarget) (PageHandle, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	d.newPageCalls.Add(1)
	if d.onNewPageIn != nil {
		d.onNewPageIn()
	}
	var h *onMainPage
	if !d.loop.OnMain(func() {
		h = &onMainPage{
			loop:          d.loop,
			url:           target.URL,
			title:         target.DisplayLabel,
			onIsLoadingIn: d.onIsLoadingIn,
		}
	}) {
		return nil, errors.New("main loop stopped")
	}
	return h, nil
}

type onMainPage struct {
	loop          *fakeMainLoop
	url           string
	title         string
	loading       bool
	vp            ViewportSpec
	closed        atomic.Bool
	onIsLoadingIn func()
}

func (p *onMainPage) Load(_ context.Context, target ResolvedTarget) error {
	p.loop.OnMain(func() {
		p.url = target.URL
		p.title = target.DisplayLabel
		p.loading = true
	})
	return nil
}

func (p *onMainPage) URL() string {
	var u string
	p.loop.OnMain(func() { u = p.url })
	return u
}

func (p *onMainPage) Title() string {
	var title string
	p.loop.OnMain(func() { title = p.title })
	return title
}

func (p *onMainPage) IsLoading() bool {
	if currentGoroutineID() != p.loop.mainGID.Load() && p.onIsLoadingIn != nil {
		p.onIsLoadingIn()
	}
	var loading bool
	p.loop.OnMain(func() { loading = p.loading })
	return loading
}

func (p *onMainPage) CanGoBack() bool    { return false }
func (p *onMainPage) CanGoForward() bool { return false }
func (p *onMainPage) SetAgentMode(bool)  {}
func (p *onMainPage) ReadSnapshot(_ context.Context, _ PageReadRequest) (PageSnapshot, error) {
	return PageSnapshot{URL: p.URL(), Title: p.Title(), Text: "ok", TotalChars: 2}, nil
}
func (p *onMainPage) Act(_ context.Context, _ ActRequest) (ActOutcome, error) {
	return ActOutcome{OK: true}, nil
}
func (p *onMainPage) SetViewport(_ context.Context, vp ViewportSpec) error {
	p.loop.OnMain(func() { p.vp = vp })
	return nil
}
func (p *onMainPage) Screenshot(_ context.Context) (ScreenshotResult, error) {
	return ScreenshotResult{}, nil
}
func (p *onMainPage) Close() {
	p.closed.Store(true)
	p.loop.OnMain(func() {})
}

// TestDeadlockRootCause1_ManagerLockNeverCallsHandleOnMain 复现 #015 根因 #1：
// 后台调用 TabInfoByID / ListTabs / SwitchTab 期间，若 Manager 在持有 m.mu 时调用 handle.IsLoading()（-> onMain），
// 与主线程并发调用 ListTabs / IsOriginApproved 抢 m.mu 将形成 100% 必现的 AB-BA 永久死锁。
func TestDeadlockRootCause1_ManagerLockNeverCallsHandleOnMain(t *testing.T) {
	loop := newFakeMainLoop()
	defer loop.Stop()

	bgEnteredIsLoading := make(chan struct{}, 1)
	mainStartedGrabMu := make(chan struct{})
	var triggerOnce sync.Once
	var armProbe atomic.Bool

	drv := &onMainDriver{
		loop: loop,
		onIsLoadingIn: func() {
			if !armProbe.Load() {
				return
			}
			triggerOnce.Do(func() {
				// 通知测试把「抢 m.mu」投递到主线程，并等待主线程真正开始执行后再调用 OnMain，
				// 确保交错时序 100% 确定性触发 AB-BA 死锁（若旧代码仍持 m.mu 调 IsLoading）。
				bgEnteredIsLoading <- struct{}{}
				select {
				case <-mainStartedGrabMu:
				case <-time.After(300 * time.Millisecond):
				}
			})
		},
	}

	mgr := NewManager(drv, NewSettingsStore(""))
	target, err := ResolveTarget("http://localhost:5173/", PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, _, err := mgr.OpenTab(context.Background(), "sess-1", target, true, true)
	if err != nil {
		t.Fatalf("OpenTab failed: %v", err)
	}

	// 启动探针：复现 OpenTab/TabInfoByID/ListTabs/SwitchTab 与主线程抢锁交错。
	armProbe.Store(true)
	bgDone := make(chan struct{})
	go func() {
		defer close(bgDone)
		_, _ = mgr.TabInfoByID("sess-1", info.ID)
		_ = mgr.ListTabs("sess-1")
		_, _ = mgr.SwitchTab("sess-1", info.ID, true)
	}()

	select {
	case <-bgEnteredIsLoading:
	case <-time.After(time.Second):
		t.Fatal("probe did not observe background IsLoading call")
	}

	mainDone := make(chan struct{})
	loop.Post(func() {
		defer close(mainDone)
		close(mainStartedGrabMu)
		// 模拟主线程面板刷新 ListTabs + OnWillNavigate 校验 IsOriginApproved。
		_ = mgr.IsOriginApproved("sess-1", "http://localhost:5173/")
		_ = mgr.ListTabs("sess-1")
	})

	timeout := time.NewTimer(500 * time.Millisecond)
	defer timeout.Stop()
	select {
	case <-bgDone:
	case <-timeout.C:
		loop.Stop()
		t.Fatal("DEADLOCK (root cause #1): background TabInfoByID/ListTabs/SwitchTab deadlocked waiting on main thread while holding m.mu")
	}
	select {
	case <-mainDone:
	case <-timeout.C:
		loop.Stop()
		t.Fatal("DEADLOCK (root cause #1): main thread deadlocked trying to acquire m.mu while background held it in IsLoading")
	}
}

// TestDeadlockRootCause1_OpenTabOnChangeAndMainThreadRace 精准复现真机卡死时间线：
// 后台 OpenTab 触发 onChange 投递 UI 刷新到主线程并紧接着调 TabInfoByID，
// 同时主线程高频执行 ListTabs + IsOriginApproved + SwitchTab，连续多轮零死锁零竞态。
func TestDeadlockRootCause1_OpenTabOnChangeAndMainThreadRace(t *testing.T) {
	loop := newFakeMainLoop()
	defer loop.Stop()

	drv := &onMainDriver{loop: loop}
	mgr := NewManager(drv, NewSettingsStore(""))
	mgr.ApproveOrigin("sess-race", "http://localhost:5173")

	var mainVisits atomic.Int32
	mgr.SetOnChange(func() {
		loop.Post(func() {
			_ = mgr.ListTabs("sess-race")
			_ = mgr.IsOriginApproved("sess-race", "http://localhost:5173/app")
			mainVisits.Add(1)
		})
	})

	done := make(chan error, 1)
	go func() {
		for i := range 8 {
			target, err := ResolveTarget("http://localhost:5173/page-"+strconv.Itoa(i%3), PolicyOptions{})
			if err != nil {
				done <- err
				return
			}
			info, _, err := mgr.OpenTab(context.Background(), "sess-race", target, i < 3, true)
			if err != nil {
				done <- err
				return
			}
			if _, ok := mgr.TabInfoByID("sess-race", info.ID); !ok {
				done <- errors.New("TabInfoByID missing newly opened tab")
				return
			}
			if _, err := mgr.SwitchTab("sess-race", info.ID, true); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("concurrent OpenTab/onChange race failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		loop.Stop()
		t.Fatal("DEADLOCK: OpenTab + onChange main-thread ListTabs/IsOriginApproved timed out")
	}

	if mainVisits.Load() == 0 {
		t.Fatal("expected onChange main-thread refreshes to run")
	}
}

// TestTryResolveHandleAndUpdateViewportNonBlockingDuringCreating 验证：
// 1. 后台建页期间 TabInfo.Creating == true；
// 2. TryResolveHandle 非阻塞返回 (info, nil, false, true)；
// 3. UpdateViewportNonBlocking 在 Creating == true 时不阻塞且建页完成自动应用最新视口；
// 4. UnloadSessionHandles 后 TryResolveHandle 返回 needsReload == true。
func TestTryResolveHandleAndUpdateViewportNonBlockingDuringCreating(t *testing.T) {
	loop := newFakeMainLoop()
	defer loop.Stop()

	enteredNewPage := make(chan struct{}, 1)
	releaseNewPage := make(chan struct{})
	var gateOnce sync.Once
	drv := &onMainDriver{
		loop: loop,
		onNewPageIn: func() {
			gateOnce.Do(func() {
				enteredNewPage <- struct{}{}
				<-releaseNewPage
			})
		},
	}

	mgr := NewManager(drv, NewSettingsStore(""))
	target, _ := ResolveTarget("http://localhost:5173/", PolicyOptions{})

	openCh := make(chan error, 1)
	var openedHandle PageHandle
	go func() {
		_, h, err := mgr.OpenTab(context.Background(), "sess-vp", target, true, true)
		openedHandle = h
		openCh <- err
	}()

	select {
	case <-enteredNewPage:
	case <-time.After(time.Second):
		t.Fatal("OpenTab did not reach NewPage")
	}

	// 在主线程校验：Creating==true，TryResolveHandle 与 UpdateViewportNonBlocking 必须零阻塞立即返回。
	mainCheck := make(chan error, 1)
	loop.Post(func() {
		tabs := mgr.ListTabs("sess-vp")
		if len(tabs) != 1 || !tabs[0].Creating || tabs[0].Loaded {
			mainCheck <- errors.New("expected 1 creating unloaded tab")
			return
		}
		info, h, needsReload, ok := mgr.TryResolveHandle("sess-vp", tabs[0].ID)
		if !ok || !info.Creating || h != nil || needsReload {
			mainCheck <- errors.New("TryResolveHandle must return creating without needsReload")
			return
		}
		vpInfo, vpHandle, vpOK := mgr.UpdateViewportNonBlocking("sess-vp", tabs[0].ID, ViewportSpec{Preset: ViewportMobile, Zoom: 1.5})
		if !vpOK || vpHandle != nil || vpInfo.Viewport.Preset != ViewportMobile || vpInfo.Viewport.Zoom != 1.5 {
			mainCheck <- errors.New("UpdateViewportNonBlocking failed during creating state")
			return
		}
		mainCheck <- nil
	})

	select {
	case err := <-mainCheck:
		if err != nil {
			close(releaseNewPage)
			t.Fatal(err)
		}
	case <-time.After(500 * time.Millisecond):
		close(releaseNewPage)
		t.Fatal("main thread blocked during Creating state")
	}

	close(releaseNewPage)
	select {
	case err := <-openCh:
		if err != nil {
			t.Fatalf("OpenTab failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("OpenTab did not complete after release")
	}

	// 验证建页完成后自动应用了建页期间通过 UpdateViewportNonBlocking 写入的最新视口。
	if page, ok := openedHandle.(*onMainPage); !ok {
		t.Fatalf("unexpected handle type %T", openedHandle)
	} else {
		var gotVP ViewportSpec
		loop.OnMain(func() { gotVP = page.vp })
		if gotVP.Preset != ViewportMobile || gotVP.Zoom != 1.5 {
			t.Fatalf("expected viewport applied on NewPage completion, got %+v", gotVP)
		}
	}

	// 卸载句柄后 TryResolveHandle 必须返回 needsReload==true 且不阻塞。
	if unloaded := mgr.UnloadSessionHandles("sess-vp"); unloaded != 1 {
		t.Fatalf("expected 1 handle unloaded, got %d", unloaded)
	}
	info, h, needsReload, ok := mgr.TryResolveHandle("sess-vp", "")
	if !ok || h != nil || info.Creating || info.Loaded || !needsReload {
		t.Fatalf("expected dormant tab requiring async reload, got info=%+v h=%v needsReload=%v ok=%v", info, h, needsReload, ok)
	}
}

// TestUnloadSessionHandlesInvalidatesInFlightNewPage 验证弹出窗切换卸载期间正在创建的旧窗口句柄不会串窗回写且立即销毁。
func TestUnloadSessionHandlesInvalidatesInFlightNewPage(t *testing.T) {
	loop := newFakeMainLoop()
	defer loop.Stop()

	enteredFirst := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var firstHandle atomic.Pointer[onMainPage]
	var callNum atomic.Int32

	drv := &onMainDriver{
		loop: loop,
		onNewPageIn: func() {
			if callNum.Add(1) == 1 {
				enteredFirst <- struct{}{}
				<-releaseFirst
			}
		},
	}
	// 包装 driver 记录首个句柄以便断言被立即销毁。
	wrapped := driverFunc(func(ctx context.Context, sid, tid string, target ResolvedTarget) (PageHandle, error) {
		h, err := drv.NewPage(ctx, sid, tid, target)
		if err == nil && firstHandle.Load() == nil {
			if mp, ok := h.(*onMainPage); ok {
				firstHandle.Store(mp)
			}
		}
		return h, err
	})

	mgr := NewManager(wrapped, NewSettingsStore(""))
	target, _ := ResolveTarget("http://localhost:5173/popout", PolicyOptions{})

	openDone := make(chan PageHandle, 1)
	go func() {
		_, h, err := mgr.OpenTab(context.Background(), "sess-gen", target, true, false)
		if err != nil {
			openDone <- nil
			return
		}
		openDone <- h
	}()

	select {
	case <-enteredFirst:
	case <-time.After(time.Second):
		t.Fatal("first NewPage did not start")
	}

	// 在首个 NewPage 尚未完成时模拟窗口工厂切换触发 UnloadSessionHandles。
	mgr.UnloadSessionHandles("sess-gen")
	close(releaseFirst)

	select {
	case finalH := <-openDone:
		if finalH == nil {
			t.Fatal("expected retry NewPage to succeed after factory switch")
		}
		stale := firstHandle.Load()
		if stale == nil || !stale.closed.Load() {
			t.Fatal("stale in-flight handle created before UnloadSessionHandles must be closed immediately")
		}
		if finalH == stale {
			t.Fatal("stale handle must not be installed after UnloadSessionHandles")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OpenTab did not complete after UnloadSessionHandles")
	}
}

type driverFunc func(ctx context.Context, sessionID, tabID string, target ResolvedTarget) (PageHandle, error)

func (f driverFunc) NewPage(ctx context.Context, sessionID, tabID string, target ResolvedTarget) (PageHandle, error) {
	return f(ctx, sessionID, tabID, target)
}

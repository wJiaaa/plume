package web

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/desktop/bridge/web/chromesync"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webstorage "plume/internal/app/desktop/bridge/web/storage"
	"plume/internal/app/state/kit/browserdata"
)

func TestBrowserNavigationGuardPrivateCloudMetadataAndOpenURL(t *testing.T) {
	approved := map[string]bool{"https://docs.example.com": true}
	isApproved := func(origin string) bool { return approved[origin] }

	// 同源与规范镜像放行；未获批跨源、私网/回环、非 http(s) 拦截。
	cases := []struct {
		cur, next string
		want      bool
	}{
		{"https://example.com/a", "https://example.com/b", true},
		{"https://example.com/a", "https://www.example.com/b", true},
		{"https://www.bing.com/search?q=go", "https://cn.bing.com/search?q=go", true},
		{"https://en.wikipedia.org/wiki/Go", "https://en.m.wikipedia.org/wiki/Go", true},
		{"https://example.com/a", "https://docs.example.com/guide", true},
		{"https://example.com/a", "https://evil.example.org/phish", false},
		{"https://example.com/a", "http://127.0.0.1:8080/admin", false},
		{"https://example.com/a", "http://localhost:3000/api", false},
		{"https://example.com/a", "http://10.0.0.1/internal", false},
		{"https://example.com/a", "javascript:alert(1)", false},
		{"https://example.com/a", "file:///etc/passwd", false},
		{"https://example.com/a", "plume-preview://snap-1/index.html", false},
	}
	for _, tc := range cases {
		ok, reason := webpage.CheckAgentNavigation(tc.cur, tc.next, isApproved)
		if ok != tc.want {
			t.Fatalf("CheckAgentNavigation(%q -> %q) = (%v, %q), want %v", tc.cur, tc.next, ok, reason, tc.want)
		}
	}

	// 云元数据含 WHATWG IPv4 编码与特殊地址黑名单。
	for _, host := range []string{
		"169.254.169.254", "0xa9fea9fe", "2852039166", "169.254.43518",
		"100.100.100.200", "192.0.0.192", "fd00:ec2::254", "metadata.google.internal",
	} {
		if !browserdata.IsCloudMetadataHost(host) {
			t.Fatalf("expected cloud metadata host blocked: %q", host)
		}
	}
	if webpage.IsCloudMetadataURL("https://example.com/ok") {
		t.Fatalf("public domain should not be blocked as cloud metadata")
	}

	// 外链协议白名单与 RouteOpenURL 分流。
	for _, blocked := range []string{"javascript:alert(1)", "smb://host/share", `\\host\share\a.html`, "data:text/html,hi"} {
		if _, _, err := webpage.ValidateOpenURLScheme(blocked); err == nil {
			t.Fatalf("ValidateOpenURLScheme(%q) should fail", blocked)
		}
	}

	var externalOpened []string
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
		OpenExternalURL: func(rawURL, _ string, _ bool) error {
			externalOpened = append(externalOpened, rawURL)
			return nil
		},
	})
	defer svc.Close()
	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	// 默认内置浏览器打开 http/https；forceExternal 交系统外部打开。
	if err := svc.RouteOpenURL(context.Background(), lease, "https://inapp.example.com", "s1", false); err != nil {
		t.Fatalf("RouteOpenURL in-app failed: %v", err)
	}
	if len(svc.BrowserManager().ListTabs("s1")) != 1 {
		t.Fatalf("expected 1 tab opened in-app")
	}
	if err := svc.RouteOpenURL(context.Background(), lease, "https://ext.example.com", "s1", true); err != nil {
		t.Fatalf("RouteOpenURL external failed: %v", err)
	}
	if len(externalOpened) != 1 || externalOpened[0] != "https://ext.example.com" {
		t.Fatalf("unexpected externalOpened: %v", externalOpened)
	}
}

func TestBrowserManagerTabLimitDedupLRUAndSingleflight(t *testing.T) {
	drv := newFakePageDriver()
	mgr := NewBrowserManager(nil, drv, webstorage.NewBrowserSettingsStore(""))

	// 1. 同页规范 URL 去重。
	t1, _ := webpage.ResolveTarget("https://example.com/", webpage.PolicyOptions{})
	t2, _ := webpage.ResolveTarget("https://example.com:443", webpage.PolicyOptions{})
	info1, _, err := mgr.OpenTab(context.Background(), "s-dedup", t1, true, false)
	if err != nil {
		t.Fatalf("OpenTab 1 failed: %v", err)
	}
	info2, _, err := mgr.OpenTab(context.Background(), "s-dedup", t2, true, false)
	if err != nil {
		t.Fatalf("OpenTab 2 failed: %v", err)
	}
	if info1.ID != info2.ID || len(mgr.ListTabs("s-dedup")) != 1 {
		t.Fatalf("expected canonical dedup, got %s vs %s", info1.ID, info2.ID)
	}

	// 2. 每会话 20 页硬上限。
	for i := range MaxTabsPerSession {
		tgt, _ := webpage.ResolveTarget(fmt.Sprintf("https://site-%d.example.com", i), webpage.PolicyOptions{})
		if _, _, err := mgr.OpenTab(context.Background(), "s-limit", tgt, true, false); err != nil {
			t.Fatalf("OpenTab %d failed: %v", i, err)
		}
	}
	extra, _ := webpage.ResolveTarget("https://overflow.example.com", webpage.PolicyOptions{})
	if _, _, err := mgr.OpenTab(context.Background(), "s-limit", extra, true, false); !errors.Is(err, ErrTabLimitReached) {
		t.Fatalf("21st tab got %v, want ErrTabLimitReached", err)
	}

	// 3. 3 会话 LRU 保活，且 turnActive 会话免被淘汰。
	mgrLRU := NewBrowserManager(nil, newFakePageDriver(), webstorage.NewBrowserSettingsStore(""))
	for i := 1; i <= 5; i++ {
		sid := fmt.Sprintf("sess-%d", i)
		tgt, _ := webpage.ResolveTarget(fmt.Sprintf("https://s%d.example.com", i), webpage.PolicyOptions{})
		if _, _, err := mgrLRU.OpenTab(context.Background(), sid, tgt, true, i == 1); err != nil {
			t.Fatalf("OpenTab %s failed: %v", sid, err)
		}
	}
	// sess-1 处于 turnActive，加上最近 3 个非活跃会话 sess-3/4/5 => 共 4 个保活，sess-2 被卸载。
	warm := mgrLRU.WarmSessionIDs()
	if strings.Join(warm, ",") != "sess-1,sess-3,sess-4,sess-5" {
		t.Fatalf("unexpected warm sessions: %v", warm)
	}
	mgrLRU.OnTurnFinished("sess-1")
	if warmAfter := mgrLRU.WarmSessionIDs(); strings.Join(warmAfter, ",") != "sess-3,sess-4,sess-5" {
		t.Fatalf("unexpected warm sessions after OnTurnFinished: %v", warmAfter)
	}

	// 4. 并发 ResolveHandle 单飞建页：只调用 1 次 NewBrowserPage（零 time.Sleep）。
	var createCount atomic.Int32
	entered := make(chan struct{})
	proceed := make(chan struct{})
	sfDrv := newFakePageDriver()
	sfMgr := NewBrowserManager(nil, sfDrv, webstorage.NewBrowserSettingsStore(""))
	tgt, _ := webpage.ResolveTarget("https://singleflight.example.com", webpage.PolicyOptions{})
	tabInfo, _, err := sfMgr.OpenTab(context.Background(), "s-sf", tgt, true, false)
	if err != nil {
		t.Fatalf("OpenTab sf failed: %v", err)
	}
	sfMgr.UnloadSessionHandles("s-sf")

	sfDrv.onBrowserCreate = func(_ context.Context, req BrowserPageCreateRequest) (BrowserPageHandle, error) {
		if createCount.Add(1) == 1 {
			close(entered)
		}
		<-proceed
		return newFakeBrowserPageHandle(req.Binding, req.Target.URL, req.Target.DisplayLabel), nil
	}

	var wg sync.WaitGroup
	handles := make([]BrowserPageHandle, 4)
	errs := make([]error, 4)
	for i := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, handles[idx], errs[idx] = sfMgr.ResolveHandle(context.Background(), "s-sf", tabInfo.ID, false)
		}(i)
	}
	<-entered
	close(proceed)
	wg.Wait()
	if createCount.Load() != 1 {
		t.Fatalf("singleflight created %d pages, want 1", createCount.Load())
	}
	for i := range 4 {
		if errs[i] != nil || handles[i] != handles[0] {
			t.Fatalf("waiter %d got (%v, %v), want shared handle", i, handles[i], errs[i])
		}
	}
}

type fakePopupPage struct {
	permFn func(mygo.PermissionRequest) bool
	winFn  func(mygo.WindowOpenRequest) *mygo.WindowOptions
	navFn  func(*mygo.NavigateEvent)
}

func (f *fakePopupPage) SetPermissionHandler(fn func(mygo.PermissionRequest) bool) { f.permFn = fn }
func (f *fakePopupPage) SetWindowOpenHandler(fn func(mygo.WindowOpenRequest) *mygo.WindowOptions) {
	f.winFn = fn
}
func (f *fakePopupPage) OnWillNavigate(fn func(*mygo.NavigateEvent)) func() {
	f.navFn = fn
	return func() {}
}

type fakePopupOpener struct {
	sid       string
	tabID     string
	reloaded  atomic.Bool
	writeback atomic.Pointer[PopupLoginResult]
}

func (o *fakePopupOpener) SessionID() string        { return o.sid }
func (o *fakePopupOpener) TabID() string            { return o.tabID }
func (o *fakePopupOpener) IsClosed() bool           { return false }
func (o *fakePopupOpener) ReloadForPopupWriteback() { o.reloaded.Store(true) }
func (o *fakePopupOpener) ReadSnapshot(_ context.Context, _ PageReadRequest) (PageSnapshot, error) {
	return PageSnapshot{URL: "https://app.example.com/home", Title: "Home", TotalChars: 10}, nil
}
func (o *fakePopupOpener) IsLoading() bool { return false }
func (o *fakePopupOpener) URL() string     { return "https://app.example.com/home" }
func (o *fakePopupOpener) Title() string   { return "Home" }
func (o *fakePopupOpener) ApplyPopupWriteback(res PopupLoginResult) {
	cp := res
	o.writeback.Store(&cp)
}

func TestPopupSecurityGuardAndLoginWriteback(t *testing.T) {
	if opts := buildPopupWindowOptions(mygo.WindowOpenRequest{URL: "javascript:alert(1)", Width: 400, Height: 400}, nil, nil); opts != nil {
		t.Fatalf("javascript popup should be rejected")
	}
	opts := buildPopupWindowOptions(mygo.WindowOpenRequest{URL: "https://oauth.example.com/login", Width: 500, Height: 600}, nil, nil)
	if opts == nil || !opts.Page.Untrusted {
		t.Fatalf("expected Untrusted popup options, got %+v", opts)
	}

	doneCh := make(chan PopupLoginResult, 1)
	svc := NewService(ServiceOptions{
		DataDir: t.TempDir(),
		PopupSettle: func(ctx context.Context, opener PopupOpener) (PageSnapshot, error) {
			return opener.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
		},
		OnBrowserPopupLogin: func(_, _ string, res PopupLoginResult) {
			doneCh <- res
		},
	})
	defer svc.Close()

	fp := &fakePopupPage{}
	opener := &fakePopupOpener{sid: "s-pop", tabID: "tab-pop"}
	var closeCb func()
	svc.ownedDriver.attachPopupWindow(fp, func(fn func()) func() {
		closeCb = fn
		return func() {}
	}, pendingPopupEntry{opener: opener, initialURL: "https://oauth.example.com/login"})

	if fp.permFn(mygo.PermissionRequest{}) {
		t.Fatalf("popup must deny all web permissions")
	}
	if fp.winFn(mygo.WindowOpenRequest{URL: "https://nested.example.com"}) != nil {
		t.Fatalf("popup must deny nested popups")
	}
	blockedEvt := &mygo.NavigateEvent{URL: "file:///etc/passwd"}
	fp.navFn(blockedEvt)
	if !blockedEvt.DefaultPrevented() {
		t.Fatalf("popup must block non-http navigation")
	}

	closeCb()
	select {
	case res := <-doneCh:
		if !opener.reloaded.Load() || !res.WallCleared || res.OpenerURL != "https://app.example.com/home" {
			t.Fatalf("unexpected popup writeback: reloaded=%v res=%+v", opener.reloaded.Load(), res)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for popup login writeback")
	}
}

func TestBrowserSettingsPersistence(t *testing.T) {
	dataDir := t.TempDir()
	stStore := webstorage.NewBrowserSettingsStore(dataDir)
	if _, err := stStore.Update(func(s *browserdata.BrowserSettings) {
		s.SearchEngine = "google"
		s.DefaultZoom = 1.25
		s.ChromeProfile = "Profile 1"
	}); err != nil {
		t.Fatalf("Update settings failed: %v", err)
	}
	diskPath := filepath.Join(dataDir, "plugins-data", webpage.BrowserPluginID, "browser.json")
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("expected browser.json at %s: %v", diskPath, err)
	}
	reloaded := webstorage.NewBrowserSettingsStore(dataDir)
	got := reloaded.Get()
	if got.SearchEngine != "google" || got.DefaultZoom != 1.25 || got.ChromeProfile != "Profile 1" {
		t.Fatalf("lossy browser.json roundtrip: %+v", got)
	}
}

func TestBrowserAgentModeOrderingAndSizedPopupGuard(t *testing.T) {
	// 1. 新建 Agent 标签必须把 FromAgent=true 透传给驱动；复用旧用户标签必须先 SetAgentMode(true) 再 Load。
	drv := newFakePageDriver()
	mgr := NewBrowserManager(nil, drv, webstorage.NewBrowserSettingsStore(""))

	tgtAgent, _ := webpage.ResolveTarget("https://agent-first.example.com", webpage.PolicyOptions{})
	if _, _, err := mgr.OpenTab(context.Background(), "s-ord", tgtAgent, true, true); err != nil {
		t.Fatalf("OpenTab fromAgent failed: %v", err)
	}
	if len(drv.browserReqs) != 1 || !drv.browserReqs[0].FromAgent {
		t.Fatalf("expected FromAgent=true on new agent page request, got %+v", drv.browserReqs)
	}

	tgtUser, _ := webpage.ResolveTarget("https://user-tab.example.com", webpage.PolicyOptions{})
	_, rawH, err := mgr.OpenTab(context.Background(), "s-reuse", tgtUser, true, false)
	if err != nil {
		t.Fatalf("OpenTab user failed: %v", err)
	}
	fh := rawH.(*fakeBrowserPageHandle)
	fh.lockMu.Lock()
	fh.events = nil
	fh.lockMu.Unlock()

	tgtReuse, _ := webpage.ResolveTarget("https://user-tab.example.com", webpage.PolicyOptions{})
	if _, _, err := mgr.OpenTab(context.Background(), "s-reuse", tgtReuse, false, true); err != nil {
		t.Fatalf("OpenTab reuse by agent failed: %v", err)
	}
	fh.lockMu.Lock()
	events := append([]string(nil), fh.events...)
	fh.lockMu.Unlock()
	if len(events) < 2 || events[0] != "setAgentMode:true" || !strings.HasPrefix(events[1], "load:") || !strings.HasSuffix(events[1], ":agent=true") {
		t.Fatalf("expected SetAgentMode(true) strictly before Load on reused handle, got %v", events)
	}

	// 2. Agent 模式下带尺寸 window.open 同样必须受跨源/私网/云元数据审批守卫拦截。
	svc := NewService(ServiceOptions{DataDir: t.TempDir()})
	defer svc.Close()
	bp := newBrowserPage(
		svc.ownedDriver, svc,
		webpage.PageBinding{Lease: webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}, SessionID: "s-guard", ResourceID: "tab-g", SurfaceID: "surf-g", MountSeq: 1},
		nil, "https://app.example.com/start", "Start", webpage.PolicyOptions{}, true,
	)

	for _, blockedURL := range []string{
		"http://127.0.0.1:8080/admin",
		"https://evil.example.org/phish",
		"http://169.254.169.254/latest/meta-data",
		"http://0xa9fea9fe/latest/meta-data",
	} {
		if opts := bp.handleWindowOpen(mygo.WindowOpenRequest{URL: blockedURL, Width: 420, Height: 380}); opts != nil {
			t.Fatalf("Agent sized popup to %q should be blocked, got %+v", blockedURL, opts)
		}
		if reason := bp.popBlockedNavigation(); reason == "" {
			t.Fatalf("expected blocked navigation reason recorded for %q", blockedURL)
		}
	}

	// 审批通过后允许打开带尺寸受控真弹窗（仍强制 Untrusted:true）；云元数据即使在非 Agent 模式也永远被弹窗拒绝。
	svc.BrowserManager().ApproveOrigin("s-guard", "https://oauth.example.com")
	if opts := bp.handleWindowOpen(mygo.WindowOpenRequest{URL: "https://oauth.example.com/login", Width: 480, Height: 600}); opts == nil || !opts.Page.Untrusted {
		t.Fatalf("approved Agent sized popup should return Untrusted options, got %+v", opts)
	}
	for _, metaURL := range []string{
		"http://169.254.169.254/latest/meta-data",
		"http://0xa9fea9fe/meta",
		"http://metadata.google.internal/computeMetadata/v1/",
	} {
		if opts := buildPopupWindowOptions(mygo.WindowOpenRequest{URL: metaURL, Width: 400, Height: 400}, nil, nil); opts != nil {
			t.Fatalf("buildPopupWindowOptions(%q) should block cloud metadata", metaURL)
		}
		if isAllowedPopupNavURL(metaURL) {
			t.Fatalf("isAllowedPopupNavURL(%q) should block cloud metadata", metaURL)
		}
	}
}

type fakeChromeSyncReader struct {
	mu      sync.Mutex
	err     error
	cookies []chromesync.SyncCookie
	reads   int
}

func (r *fakeChromeSyncReader) CheckAccess(_ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *fakeChromeSyncReader) ReadCookies(_ context.Context, _ string) ([]chromesync.SyncCookie, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads++
	if r.err != nil {
		return nil, r.err
	}
	return append([]chromesync.SyncCookie(nil), r.cookies...), nil
}

func TestBrowserUserNavigateNonBlockingAndChromeSyncRecovery(t *testing.T) {
	drv := newFakePageDriver()
	reader := &fakeChromeSyncReader{
		cookies: []chromesync.SyncCookie{{Domain: ".example.com", Path: "/", Name: "sid", Value: "secret-val"}},
	}
	dataDir := t.TempDir()
	// 1. 损坏的清理索引必须暴露错误并将同步置为 Paused，不再静默吞错。
	corruptDir := filepath.Join(dataDir, "plugins-data", "plume.browser")
	if err := os.MkdirAll(corruptDir, 0o755); err != nil {
		t.Fatalf("mkdir corruptDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(corruptDir, "chrome-cleanup.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatalf("write corrupt cleanup index: %v", err)
	}
	svcCorrupt := NewService(ServiceOptions{DataDir: dataDir, PageDriver: drv, ChromeCookieReader: reader})
	if svcCorrupt.CleanupIndexError() == nil {
		t.Fatal("expected CleanupIndexError non-nil for corrupted chrome-cleanup.json")
	}
	if !svcCorrupt.ChromeSyncer().Status().Paused {
		t.Fatalf("expected Paused=true on corrupted cleanup index, got %+v", svcCorrupt.ChromeSyncer().Status())
	}
	if svcCorrupt.ConsumeCleanupIndexError() == nil || svcCorrupt.ConsumeCleanupIndexError() != nil {
		t.Fatal("ConsumeCleanupIndexError must return error exactly once")
	}
	svcCorrupt.Close()

	// 2. 用户主动导航 UserNavigate 绝不加 Agent 锁、绝不要求来源审批或标记 TurnUsingBrowser。
	cleanDir := t.TempDir()
	svc := NewService(ServiceOptions{DataDir: cleanDir, PageDriver: drv, ChromeCookieReader: reader})
	defer svc.Close()

	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	tgt, err := webpage.ResolveTarget("https://unapproved.example.com/page", webpage.PolicyOptions{DataDir: cleanDir})
	if err != nil {
		t.Fatalf("ResolveTarget: %v", err)
	}
	info, _, err := svc.BrowserManager().OpenTabWithLease(context.Background(), lease, "s-nav", "ext:plume.browser:browser-panel", tgt, true, false)
	if err != nil {
		t.Fatalf("OpenTabWithLease: %v", err)
	}
	for _, op := range []string{"back", "forward", "reload"} {
		if _, _, err := svc.BrowserManager().UserNavigate(context.Background(), "s-nav", info.ID, op); err != nil {
			t.Fatalf("UserNavigate(%s) failed: %v", op, err)
		}
		if lock := svc.BrowserManager().AgentLock("s-nav"); lock.Locked {
			t.Fatalf("UserNavigate(%s) must never acquire AgentLock: %+v", op, lock)
		}
	}

	// 3. 启动自恢复与 Paused 重试重建 15s 轮询。
	if _, err := svc.BrowserSettings().Update(func(st *browserdata.BrowserSettings) {
		st.ChromeCookieSync = true
		st.ChromeSyncConfirmed = true
		st.ChromeProfile = "Default"
	}); err != nil {
		t.Fatalf("update browser settings: %v", err)
	}
	svc.ChromeSyncer().SetInterval(20 * time.Millisecond)
	apply := svc.ReconcileChromeSyncOnStartup()
	if apply == nil {
		t.Fatal("expected ReconcileChromeSyncOnStartup to return configure closure when enabled & confirmed")
	}
	if err := apply(svc.LifeCtx()); err != nil {
		t.Fatalf("startup reconcile configure failed: %v", err)
	}
	if !svc.ChromeSyncer().IsPolling() {
		t.Fatal("expected ChromeSyncer.IsPolling() == true after startup reconcile")
	}

	// 模拟失败进入 Paused 并停止轮询后，RetryOrSync 必须重建 15s 周期轮询。
	svc.ChromeSyncer().Stop()
	reader.mu.Lock()
	reader.err = chromesync.ErrFDARequired
	reader.mu.Unlock()
	_ = svc.ChromeSyncer().SyncOnce(context.Background())
	if !svc.ChromeSyncer().Status().Paused || svc.ChromeSyncer().IsPolling() {
		t.Fatalf("expected Paused=true and IsPolling=false after failure, got %+v", svc.ChromeSyncer().Status())
	}
	reader.mu.Lock()
	reader.err = nil
	reader.mu.Unlock()
	if err := svc.ChromeSyncer().RetryOrSync(context.Background(), svc.LifeCtx(), true, "Default"); err != nil {
		t.Fatalf("RetryOrSync failed: %v", err)
	}
	if svc.ChromeSyncer().Status().Paused || !svc.ChromeSyncer().IsPolling() {
		t.Fatalf("expected RetryOrSync to clear Paused and restart polling, status=%+v polling=%v", svc.ChromeSyncer().Status(), svc.ChromeSyncer().IsPolling())
	}
}

func TestUserAndApprovedAgentTabsStillReachLocalServices(t *testing.T) {
	// 后台抓取的内网判断收紧后，用户自己打开的标签页和已批准的本机开发服务不受影响。
	local := []string{"http://localhost:3000/a", "http://localhost.:3000/", "http://127.0.0.1:5173/", "http://100.64.0.1:8080/", "http://nas.lan/", "http://intranet/"}
	userTab := newBrowserPage(nil, nil, webpage.PageBinding{SessionID: "s-local"}, nil, "http://localhost:3000/", "", webpage.PolicyOptions{}, false)
	for _, target := range local {
		if ok, reason := userTab.shouldAllowNavigation(target); !ok {
			t.Errorf("用户自己打开的标签页被拦：%s（%s）", target, reason)
		}
		if ok, reason := webpage.CheckAgentNavigation("https://example.com/", target, func(string) bool { return true }); !ok {
			t.Errorf("已批准的本机服务被拦：%s（%s）", target, reason)
		}
	}
}

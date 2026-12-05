// preview_security_ui_test.go 覆盖回复内交互网页 L3 壳层的全套安全、并发与多窗回归测试：
// L2-05(原生手势窗口过期与预检页禁发)、L2-09(锁外建 WebView 单飞与防泄漏)、
// L2-11 & L4-04(删除 CurrentView 回退、找不到会话默认只读、协议线程并发零竞态)、
// L2-12(整页滚动步长下限与切片数上限)、L4-03(弹出窗工厂切换与 HasAnyWindowFocused) 与 L2-22(ASCII 注入转义及 Tweak 合并 State)。
package preview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/preview"
	"plume/internal/ui/tokens/theme"
)

type fakeLiveWV struct {
	pg        *mygo.Page
	destroyed atomic.Bool
}

func (f *fakeLiveWV) WebView() *mygo.WebView       { return nil }
func (f *fakeLiveWV) Page() *mygo.Page             { return f.pg }
func (f *fakeLiveWV) CapturePage() ([]byte, error) { return nil, nil }
func (f *fakeLiveWV) IsDestroyed() bool            { return f.destroyed.Load() }
func (f *fakeLiveWV) Destroy()                     { f.destroyed.Store(true) }

func TestPreviewSendRejectsMissingSessionNoCurrentViewFallbackAndRaceSafe(t *testing.T) {
	dir := t.TempDir()
	var deliveredTo []string
	// 使用真实单线程事件队列模拟主线程 a.Update，在 -race 下检验协议线程与主线程并发零数据竞争（L4-04）。
	mainQ := make(chan func(), 64)
	stopMain := make(chan struct{})
	mainDone := make(chan struct{})
	go func() {
		defer close(mainDone)
		for {
			select {
			case fn := <-mainQ:
				fn()
			case <-stopMain:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stopMain)
		<-mainDone
	})

	a := &state.App{
		DataDir:   dir,
		LifeCtx:   context.Background(),
		CurrentID: "sess-current",
		Prefs:     state.DefaultPreferences(),
		Sessions: []session.Summary{
			{ID: "sess-current", Title: "Current"},
			{ID: "sess-closed-view", Title: "ClosedView"},
		},
		Views: map[string]*state.SessionView{
			"sess-current": {Id: "sess-current"},
			// 刻意不放入 sess-closed-view，验证绝不回退 a.CurrentView()！
		},
		Update: func(fn func()) {
			mainQ <- fn
		},
	}
	a.Bus.SendMessageToViewWithDelivery = func(view *state.SessionView, _ bool, _ string, _ []state.PendingAttachment, _ []state.DraftQuote, _ commands.Delivery, _ bool) {
		deliveredTo = append(deliveredTo, view.Id)
	}

	p := New(a)
	if err := p.Activate(nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Deactivate(context.Background()) })

	// 1. 属于未打开 view 会话的快照触发 OnBridgeSend -> 必须报错拒绝，绝不回退发给 sess-current（L2-11）。
	closedSnap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-closed-view",
		Title:      "Orphan",
		SourceKind: domain.SourceHTML,
		HTML:       "<p>x</p>",
		Published:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.HostManager().MarkUserGesture(closedSnap.ID)
	if err := p.OnBridgeSend(closedSnap.ID, "should-not-hit-current"); err == nil {
		t.Fatal("expected error when target session view is missing, must NOT fallback to CurrentView")
	}

	// 2. 不存在的会话 -> isSessionReadOnlyBridge 必须 fail-closed 返回 true（L2-11）。
	if !p.isSessionReadOnlyBridge("sess-nonexistent") {
		t.Fatal("unknown session must default to read-only (fail-closed)")
	}

	// 3. 并发 -race：主线程频繁修改 a.Sessions，协议线程并发调用 OnBridgeSend（L4-04）。
	curSnap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-current",
		Title:      "Live",
		SourceKind: domain.SourceHTML,
		HTML:       "<p>ok</p>",
		Published:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			done := make(chan struct{})
			a.Update(func() {
				a.Sessions = append([]session.Summary(nil),
					session.Summary{ID: "sess-current", Title: "Current"},
					session.Summary{ID: "sess-temp", Title: "Temp"},
				)
				close(done)
			})
			<-done
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			p.HostManager().MarkUserGesture(curSnap.ID)
			_ = p.OnBridgeSend(curSnap.ID, "ping")
		}
	}()
	wg.Wait()

	// 在主线程核验所有成功投递全部精准落到 sess-current，绝无误投。
	chkDone := make(chan struct{})
	a.Update(func() {
		for _, id := range deliveredTo {
			if id != "sess-current" {
				t.Errorf("unexpected delivery target %q", id)
			}
		}
		if len(deliveredTo) == 0 {
			t.Errorf("expected concurrent deliveries to sess-current")
		}
		close(chkDone)
	})
	<-chkDone
}

func TestPreviewWebViewHostSingleFlightAndNoLeakOnDispose(t *testing.T) {
	a, p, _, _ := newPreviewTestHarness(t)
	_ = a
	host := p.HostManager()

	enterCh := make(chan struct{}, 8)
	releaseCh := make(chan struct{})
	var createdCount atomic.Int32
	var createdMu sync.Mutex
	var handles []*fakeLiveWV

	host.testCreateHandle = func(snapID string, isCheck bool, _ func(mygo.WebViewOptions) (*mygo.WebView, error)) (wvHandle, error) {
		createdCount.Add(1)
		select {
		case enterCh <- struct{}{}:
		default:
		}
		<-releaseCh
		fh := &fakeLiveWV{pg: new(mygo.Page)}
		createdMu.Lock()
		handles = append(handles, fh)
		createdMu.Unlock()
		return fh, nil
	}

	// 1. 并发 6 协程同时 ActivateInChat 同一快照 -> 单飞仅建 1 个 WebView。
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			host.ActivateInChat("prv-sf-1")
		}()
	}
	<-enterCh
	close(releaseCh)
	wg.Wait()

	if got := createdCount.Load(); got != 1 {
		t.Fatalf("expected single-flight creation count=1, got %d", got)
	}

	// 2. 创建阻塞期间并发调用 DisposeSnapshots -> 慢句柄返回后立即 Destroy，绝不泄漏。
	releaseCh2 := make(chan struct{})
	enterCh2 := make(chan struct{}, 2)
	var leakHandle *fakeLiveWV
	host.testCreateHandle = func(snapID string, _ bool, _ func(mygo.WebViewOptions) (*mygo.WebView, error)) (wvHandle, error) {
		enterCh2 <- struct{}{}
		<-releaseCh2
		leakHandle = &fakeLiveWV{pg: new(mygo.Page)}
		return leakHandle, nil
	}
	doneAct := make(chan struct{})
	go func() {
		host.ActivateInChat("prv-sf-2")
		close(doneAct)
	}()
	<-enterCh2
	host.DisposeSnapshots("prv-sf-2")
	close(releaseCh2)
	<-doneAct

	if leakHandle == nil || !leakHandle.IsDestroyed() {
		t.Fatal("handle returned after DisposeSnapshots must be immediately Destroyed")
	}
}

func TestPreviewPopoutFactorySwitchAndHasAnyWindowFocused(t *testing.T) {
	a, p, _, mainFocused := newPreviewTestHarness(t)

	// 1. L4-03 失焦判定：主窗失焦但弹出窗聚焦 -> HasAnyWindowFocused=true -> 不进入失焦停帧。
	*mainFocused = false
	anyFocused := true
	a.Bus.HasAnyWindowFocused = func() bool { return anyFocused }
	if p.HostManager().IsAppBlurred() {
		t.Fatal("IsAppBlurred must be false when HasAnyWindowFocused() returns true")
	}
	anyFocused = false
	if !p.HostManager().IsAppBlurred() {
		t.Fatal("IsAppBlurred must be true when HasAnyWindowFocused() returns false")
	}
	anyFocused = true

	// 2. L4-03 弹出窗工厂切换：从主窗切到独立弹出窗并传入 req.NewWebView，旧 panelWV 销毁并按新工厂重建。
	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-p1",
		Title:      "Popout Card",
		SourceKind: domain.SourceHTML,
		HTML:       "<p>popout</p>",
		Published:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var factoryCalls atomic.Int32
	var created []*fakeLiveWV
	var mu sync.Mutex
	p.HostManager().testCreateHandle = func(_ string, _ bool, factory func(mygo.WebViewOptions) (*mygo.WebView, error)) (wvHandle, error) {
		if factory != nil {
			_, _ = factory(mygo.WebViewOptions{})
		}
		fh := &fakeLiveWV{pg: new(mygo.Page)}
		mu.Lock()
		created = append(created, fh)
		mu.Unlock()
		return fh, nil
	}

	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.6)
	pal.Reduced = true

	p.openInRightPanel(nil, snap)
	// 主窗首帧绑定。
	t1 := ui.NewTester(func(c *ui.Context) {
		p.BuildPanelBody(c, pal, mZH, stateplugins.PanelBodyReq{
			TabID: 30, Kind: domain.PanelKind, SessionID: "sess-p1", PanelW: 500, PanelH: 600, Shown: true, Popout: false,
		})
	}, 500, 600)
	t1.Frame()

	mu.Lock()
	if len(created) != 1 || created[0].IsDestroyed() {
		t.Fatalf("expected 1 live panel webview before popout, got %d", len(created))
	}
	firstHandle := created[0]
	mu.Unlock()

	// 切到独立弹出窗并注入新窗工厂 req.NewWebView。
	popoutFactory := func(mygo.WebViewOptions) *mygo.WebView {
		factoryCalls.Add(1)
		return nil
	}
	t2 := ui.NewTester(func(c *ui.Context) {
		p.BuildPanelBody(c, pal, mZH, stateplugins.PanelBodyReq{
			TabID: 30, Kind: domain.PanelKind, SessionID: "sess-p1", PanelW: 500, PanelH: 600, Shown: true, Popout: true, NewWebView: popoutFactory,
		})
	}, 500, 600)
	t2.Frame()

	if !firstHandle.IsDestroyed() {
		t.Fatal("old main-window panelWV must be destroyed when switching to popout window")
	}
	if factoryCalls.Load() == 0 {
		t.Fatal("expected popout req.NewWebView factory invoked to rebuild panel WebView")
	}
}

func TestPreviewBridgeInjectEscapingTweakMergeAndScrollLimits(t *testing.T) {
	// 1. L2-22: Unicode 变长字符 'İ' + 大写 <HEAD> + 危险状态序列 </、<!--、U+2028、U+2029。
	rawHTML := "<!-- İstanbul -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD><body>ok</body></HTML>"
	stateJSON := json.RawMessage(`{"x":"</script><!--\u2028\u2029"}`)
	injected := InjectBridgeScript(rawHTML, stateJSON)
	if !strings.Contains(injected, `<HEAD lang="tr"><script>window.__PLUME_INITIAL_STATE__=`) {
		t.Fatalf("ASCII fold scan must insert accurately after <HEAD ...>, got %q", injected[:min(len(injected), 220)])
	}
	if strings.Contains(injected, `{"x":"</script>`) || strings.Contains(injected, `<!--`+"\u2028") {
		t.Fatalf("state literal must escape </, <!--, U+2028, U+2029")
	}
	if !strings.Contains(injected, `<\/script><\!--\u2028\u2029`) {
		t.Fatalf("expected escaped sequences in injected state literal")
	}

	// 2. L2-22: SendTweakChanges 合并旋钮值到现有 snap.State，不抹除页面其他状态字段。
	_, p, _, _ := newPreviewTestHarness(t)
	snap, err := p.Store().Upsert(domain.Snapshot{
		SessionID:  "sess-p1",
		Title:      "MergeTest",
		SourceKind: domain.SourceHTML,
		HTML:       "<div>ok</div>",
		Published:  true,
		State:      json.RawMessage(`{"customMode":"compare","radius":8}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	p.HostManager().mu.Lock()
	rt := p.HostManager().ensureCardLocked(snap.ID)
	rt.tweakValues["radius"] = 20.0
	rt.tweakDirty = true
	p.HostManager().mu.Unlock()

	p.SendTweakChanges(snap, locales.In("zh-Hans"))
	after, _ := p.Store().Get(snap.ID)
	var stateMap map[string]any
	if err := json.Unmarshal(after.State, &stateMap); err != nil {
		t.Fatal(err)
	}
	if stateMap["customMode"] != "compare" || stateMap["radius"].(float64) != 20 {
		t.Fatalf("SendTweakChanges must merge tweaks without erasing existing state keys, got %+v", stateMap)
	}

	// 3. L2-12: computeFullPageScrollOffsets 强校验步长下限 >= 100 与最大切片数 <= 64。
	offsets, err := computeFullPageScrollOffsets(800, 350, 1)
	if err != nil {
		t.Fatalf("expected step clamped to 100 and 4 slices, got err=%v", err)
	}
	if len(offsets) != 4 || offsets[1] != 100 {
		t.Fatalf("expected clamped 100px step offsets [0 100 200 300], got %v", offsets)
	}
	if _, err := computeFullPageScrollOffsets(800, 10000, 1); !errors.Is(err, domain.ErrSnapshotTooLarge) {
		t.Fatalf("expected >64 slices rejected with ErrSnapshotTooLarge, got %v", err)
	}

	// 4. L2-05: 原生手势过期（>2s）拒绝 + 恶意 snapID（含分号）返回 404 且不注入 CSP。
	p.HostManager().MarkUserGestureAt(snap.ID, time.Now().Add(-3*time.Second))
	if p.HostManager().ConsumeRecentUserGesture(snap.ID, time.Now()) {
		t.Fatal("expired native gesture (>2s) must be rejected")
	}
	recBadID := httptest.NewRecorder()
	reqBad := httptest.NewRequest(http.MethodGet, "plume-preview://bad;evil/index.html", nil)
	PreviewHTTPHandler().ServeHTTP(recBadID, reqBad)
	if recBadID.Code != http.StatusNotFound {
		t.Fatalf("invalid snapID with semicolon must return 404, got %d", recBadID.Code)
	}
	if strings.Contains(recBadID.Header().Get("Content-Security-Policy"), "evil") {
		t.Fatalf("CSP header must never contain injected directive: %q", recBadID.Header().Get("Content-Security-Policy"))
	}
}

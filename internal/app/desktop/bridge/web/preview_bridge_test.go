// preview_bridge_test.go 验证预览桥接 InjectBridgeScript 注入与转义、PreviewHost 单飞防泄漏、旋钮状态合并、全页滚屏上限与恶意 snapID 拦截。
package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	webpage "plume/internal/app/desktop/bridge/web/page"
	webprev "plume/internal/app/desktop/bridge/web/preview"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestInjectBridgeScriptTagScanCases(t *testing.T) {
	initialState := json.RawMessage(`{"step":1}`)
	scriptMarker := `<script>window.__PLUME_INITIAL_STATE__={"step":1};`

	cases := []struct {
		name          string
		rawHTML       string
		wantSubstring string
		wantPrefix    string
	}{
		{
			name:          "大写 HEAD 标签后直接注入",
			rawHTML:       "<HTML><HEAD><title>Demo</title></HEAD><body>ok</body></HTML>",
			wantSubstring: "<HEAD>" + scriptMarker,
		},
		{
			name:          "带属性 head 标签后直接注入",
			rawHTML:       `<html lang="en"><head lang="en"><meta charset="utf-8"></head><body>ok</body></html>`,
			wantSubstring: `<head lang="en">` + scriptMarker,
		},
		{
			name:          "仅 DOCTYPE 与大写 HTML 时补齐 head 包裹注入",
			rawHTML:       "<!DOCTYPE html><HTML><body>ok</body></HTML>",
			wantSubstring: "<!DOCTYPE html><HTML><head>" + scriptMarker,
		},
		{
			name:       "仅含 header 标签不误匹配而是包裹完整文档",
			rawHTML:    "<header>top</header><main>ok</main>",
			wantPrefix: "<!doctype html><html><head>" + scriptMarker,
		},
		{
			name:          "header 后存在 head 时跳过 header 注入到 head",
			rawHTML:       "<header>top</header><HEAD><title>t</title></HEAD>",
			wantSubstring: "<header>top</header><HEAD>" + scriptMarker,
		},
		{
			name:          "前置 Unicode 变长折叠字符 İ 不产生字节偏移漂移",
			rawHTML:       "<!-- İstanbul İ -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD><body>ok</body></HTML>",
			wantSubstring: `<HEAD lang="tr">` + scriptMarker,
		},
		{
			name:       "未闭合 head 标签回退为完整文档包裹",
			rawHTML:    `<head lang="en"`,
			wantPrefix: "<!doctype html><html><head>" + scriptMarker,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := webprev.InjectBridgeScript(tc.rawHTML, initialState, "")
			if tc.wantSubstring != "" && !strings.Contains(got, tc.wantSubstring) {
				t.Fatalf("InjectBridgeScript 未在预期位置注入脚本：\nwant substring: %q\ngot prefix:     %q", tc.wantSubstring, got[:min(len(got), 240)])
			}
			if tc.wantPrefix != "" && !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("InjectBridgeScript 前缀不符：\nwant prefix: %q\ngot prefix:  %q", tc.wantPrefix, got[:min(len(got), 240)])
			}
		})
	}
}

func TestPreviewWebViewHostSingleFlightAndNoLeakOnDispose(t *testing.T) {
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
	})
	defer svc.Close()

	lease := webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	host := svc.PreviewHost()

	enterCh := make(chan struct{}, 8)
	releaseCh := make(chan struct{})
	var createdCount atomic.Int32
	drv.mu.Lock()
	drv.onPreviewCreate = func(_ *fakePreviewPageHandle, _ webprev.PageCreateRequest) {
		createdCount.Add(1)
		select {
		case enterCh <- struct{}{}:
		default:
		}
		<-releaseCh
	}
	drv.mu.Unlock()

	// 1. 并发 6 协程同时 ActivateInChat 同一快照 -> 单飞仅建 1 个 WebView。
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = host.ActivateInChat(context.Background(), lease, "sess-sf", "surf-sf-1", "prv-sf-1")
		}()
	}
	<-enterCh
	if handle, err := host.ActivateInChat(t.Context(), lease, "sess-sf", "surf-sf-1", "prv-sf-1"); handle != nil || !errors.Is(err, webprev.ErrPreviewBusy) {
		t.Errorf("并发激活须明确提示重试，handle=%v err=%v", handle, err)
	}
	close(releaseCh)
	wg.Wait()

	if got := createdCount.Load(); got != 1 {
		t.Fatalf("expected single-flight creation count=1, got %d", got)
	}

	// 2. 创建阻塞期间并发调用 DisposeSnapshots -> 慢句柄返回后立即 Destroy，绝不泄漏。
	releaseCh2 := make(chan struct{})
	enterCh2 := make(chan struct{}, 2)
	var leakHandlePtr atomic.Pointer[fakePreviewPageHandle]
	drv.mu.Lock()
	drv.onPreviewCreate = func(h *fakePreviewPageHandle, _ webprev.PageCreateRequest) {
		leakHandlePtr.Store(h)
		enterCh2 <- struct{}{}
		<-releaseCh2
	}
	drv.mu.Unlock()

	doneAct := make(chan struct{})
	go func() {
		if handle, err := host.ActivateInChat(t.Context(), lease, "sess-sf", "surf-sf-2", "prv-sf-2"); handle != nil || err == nil {
			t.Errorf("激活期间销毁快照应返回错误，handle=%v err=%v", handle, err)
		}
		close(doneAct)
	}()
	<-enterCh2
	host.DisposeSnapshots("prv-sf-2")
	close(releaseCh2)
	<-doneAct

	leakHandle := leakHandlePtr.Load()
	if leakHandle == nil || !leakHandle.IsDestroyed() {
		t.Fatal("handle returned after DisposeSnapshots must be immediately Destroyed")
	}
}

func TestPreviewBridgeInjectEscapingTweakMergeAndScrollLimits(t *testing.T) {
	// 1. Unicode 变长字符 'İ' + 大写 <HEAD> + 危险状态序列 </、<!--、U+2028、U+2029。
	rawHTML := "<!-- İstanbul -->\n<HTML><HEAD lang=\"tr\"><title>İ</title></HEAD><body>ok</body></HTML>"
	stateJSON := json.RawMessage(`{"x":"</script><!--` + "\u2028\u2029" + `"}`)
	injected := webprev.InjectBridgeScript(rawHTML, stateJSON, "")
	if !strings.Contains(injected, `<HEAD lang="tr"><script>window.__PLUME_INITIAL_STATE__=`) {
		t.Fatalf("ASCII fold scan must insert accurately after <HEAD ...>, got %q", injected[:min(len(injected), 220)])
	}
	if strings.Contains(injected, `{"x":"</script>`) || strings.Contains(injected, `<!--`+"\u2028") {
		t.Fatalf("state literal must escape </, <!--, U+2028, U+2029")
	}
	if !strings.Contains(injected, `<\/script><\!--\u2028\u2029`) {
		t.Fatalf("expected escaped sequences in injected state literal")
	}

	// 2. 旋钮更新与状态合并保留原 snap.State 其他字段。
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
	})
	defer svc.Close()
	BindActiveService(svc)
	defer BindActiveService(nil)

	lease := webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	snap, err := svc.PreviewStore().Upsert(webprev.PreviewSnapshot{
		SessionID:  "sess-merge",
		Title:      "MergeTest",
		SourceKind: webprev.SourceHTML,
		HTML:       "<div>ok</div>",
		Published:  true,
		State:      json.RawMessage(`{"customMode":"compare","radius":8}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	tweaks := svc.PreviewHost().UpdateTweakValue(snap.ID, "radius", 20.0)
	if !svc.PreviewHost().TweakDirty(snap.ID) || tweaks["radius"] != 20.0 {
		t.Fatalf("UpdateTweakValue must record radius=20 and mark dirty: dirty=%v tweaks=%+v", svc.PreviewHost().TweakDirty(snap.ID), tweaks)
	}
	var merged map[string]any
	if err := json.Unmarshal(snap.State, &merged); err != nil {
		t.Fatal(err)
	}
	for k, v := range tweaks {
		merged[k] = v
	}
	mergedRaw, err := json.Marshal(merged)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PreviewStore().UpdateState(snap.ID, mergedRaw, true); err != nil {
		t.Fatal(err)
	}
	after, _ := svc.PreviewStore().Get(snap.ID)
	var stateMap map[string]any
	if err := json.Unmarshal(after.State, &stateMap); err != nil {
		t.Fatal(err)
	}
	if stateMap["customMode"] != "compare" || stateMap["radius"].(float64) != 20 {
		t.Fatalf("tweak merge must preserve existing state keys, got %+v", stateMap)
	}

	// 3. ComputeFullPageScrollOffsets 强校验步长下限 >= 100 与最大切片数 <= 64。
	offsets, err := webprev.ComputeFullPageScrollOffsets(800, 350, 1)
	if err != nil {
		t.Fatalf("expected step clamped to 100 and 4 slices, got err=%v", err)
	}
	if len(offsets) != 4 || offsets[1] != 100 {
		t.Fatalf("expected clamped 100px step offsets [0 100 200 300], got %v", offsets)
	}
	if _, err := webprev.ComputeFullPageScrollOffsets(800, 10000, 1); !errors.Is(err, webprev.ErrSnapshotTooLarge) {
		t.Fatalf("expected >64 slices rejected with ErrSnapshotTooLarge, got %v", err)
	}

	// 4. 原生手势过期（>2s）拒绝 + 恶意 snapID（含分号）返回 404 且不注入 CSP。
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	svc.PreviewHost().MarkUserGestureAt(snap.ID, now.Add(-3*time.Second))
	if svc.PreviewHost().ConsumeRecentUserGesture(snap.ID, now) {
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

func TestPreviewPageReportsHeightAndHoverOnlyFromReplyPage(t *testing.T) {
	type report struct {
		id string
		ev webprev.PreviewPageEvent
	}
	var got []report
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: t.TempDir(), PageDriver: drv, OnPreviewPage: func(_, id string, ev webprev.PreviewPageEvent) {
		got = append(got, report{id, ev})
	}})
	defer svc.Close()
	BindActiveService(svc)
	defer BindActiveService(nil)
	lease := webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)
	host := svc.PreviewHost()
	snap, _, err := host.CreateOrUpdate(context.Background(), lease, webprev.PreviewCreateRequest{ID: "snap-size", SessionID: "s1", Title: "Size", HTML: "<p>x</p>"})
	if err != nil {
		t.Fatalf("CreateOrUpdate: %v", err)
	}
	svc.SyncSurfaceMountSeq(lease, "card", false, 1, "win-main", false, nil)
	svc.SyncSurfaceMountSeq(lease, "panel", true, 1, "win-main", false, nil)
	post := func(h webprev.PageHandle, body string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, webprev.PreviewScheme+"://"+snap.ID+"/__plume_bridge", strings.NewReader(body))
		rec := httptest.NewRecorder()
		PreviewHTTPHandler().ServeHTTP(rec, r.WithContext(WithCallerPage(r.Context(), h.Page())))
		if rec.Code != http.StatusOK {
			t.Fatalf("post %s got %d", body, rec.Code)
		}
	}

	card, err := host.ActivateInChat(context.Background(), lease, "s1", "card", snap.ID)
	if err != nil {
		t.Fatalf("ActivateInChat: %v", err)
	}
	post(card, `{"type":"size","height":412}`)
	post(card, `{"type":"hover","inside":true}`)
	if len(got) != 2 || got[0].id != snap.ID || got[0].ev.Height != 412 || !got[1].ev.HasHover || !got[1].ev.Inside {
		t.Fatalf("正文中的网页应上报高度和悬停，实际=%+v", got)
	}
	if h := host.PageHeight(snap.ID); h != 412 {
		t.Fatalf("PageHeight=%d，期望 412", h)
	}

	panel, err := host.MoveToPanel(context.Background(), lease, "s1", "panel", snap.ID)
	if err != nil {
		t.Fatalf("MoveToPanel: %v", err)
	}
	got = nil
	post(panel, `{"type":"size","height":900}`)
	if len(got) != 0 || host.PageHeight(snap.ID) != 412 {
		t.Fatalf("侧栏里的网页不应改动正文高度：events=%+v height=%d", got, host.PageHeight(snap.ID))
	}
}

func TestPreviewTemporarySurfacesReleased(t *testing.T) {
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: t.TempDir(), PageDriver: drv})
	defer svc.Close()
	host := svc.PreviewHost()
	lease := webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: 1}
	snap, _, err := host.CreateOrUpdate(t.Context(), lease, webprev.PreviewCreateRequest{SessionID: "demo", HTML: "<p>demo</p>"})
	if err != nil {
		t.Fatal(err)
	}
	checkReleased := func() {
		t.Helper()
		if n := len(svc.loadState().surfaces); n != 0 {
			t.Errorf("临时表面残留 %d 个", n)
		}
	}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if canceled {
			cancel()
		}
		_, checkErr := host.Check(ctx, lease, snap)
		checkReleased()
		_, captureErr := host.CaptureFullPagePNG(ctx, lease, snap.ID)
		cancel()
		checkReleased()
		if (checkErr != nil) != canceled || (captureErr != nil) != canceled {
			t.Fatalf("canceled=%v check=%v capture=%v", canceled, checkErr, captureErr)
		}
	}
	for _, handle := range drv.previewHandles {
		if !handle.IsDestroyed() {
			t.Fatal("临时句柄未销毁")
		}
	}
}

func TestConcurrentPreviewChecksKeepIndependentBindings(t *testing.T) {
	drv := newFakePageDriver()
	svc := NewService(ServiceOptions{DataDir: t.TempDir(), PageDriver: drv})
	defer svc.Close()
	host := svc.PreviewHost()
	lease := webpage.Lease{PluginID: webprev.PreviewPluginID, InstanceGen: 1}
	snap := webprev.PreviewSnapshot{ID: "demo", SessionID: "demo"}
	entered := make(chan webpage.PageBinding, 1)
	release := make(chan struct{})
	var first atomic.Bool
	drv.onPreviewCreate = func(_ *fakePreviewPageHandle, req webprev.PageCreateRequest) {
		if first.CompareAndSwap(false, true) {
			entered <- req.Binding
			<-release
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := host.Check(t.Context(), lease, snap)
		done <- err
	}()
	binding := <-entered
	_, err := host.Check(t.Context(), lease, snap)
	current := svc.CurrentSurfaceMountSeq(lease, binding.SurfaceID)
	close(release)
	if firstErr := <-done; firstErr != nil || err != nil {
		t.Fatalf("预检失败 %v / %v", firstErr, err)
	}
	if current != binding.MountSeq || len(svc.loadState().surfaces) != 0 {
		t.Fatal("并发预检误删其他表面或未清理自身表面")
	}
}

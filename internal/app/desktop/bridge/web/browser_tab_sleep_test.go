// browser_tab_sleep_test.go 验证内置浏览器后台标签 5 槽保活上限、20 分钟空闲自动休眠、
// 可见/音频/Agent/安全弹窗免休眠保护、休眠前元数据与 SessionState 抓取及唤醒恢复行为。
package web

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	webpage "plume/internal/app/desktop/bridge/web/page"
)

var _ SessionStatePage = (*browserPage)(nil)

type sleepTestPage struct {
	mu           sync.Mutex
	url          string
	title        string
	loading      bool
	closed       atomic.Bool
	audible      atomic.Bool
	muted        atomic.Bool
	certErr      *CertErrorPrompt
	fav          *ui.Bitmap
	sessionState []byte
}

func (p *sleepTestPage) Load(_ context.Context, target webpage.ResolvedTarget) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.url = target.URL
	if target.DisplayLabel != "" {
		p.title = target.DisplayLabel
	}
	return nil
}

func (p *sleepTestPage) URL() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.url
}

func (p *sleepTestPage) Title() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.title
}

func (p *sleepTestPage) IsLoading() bool    { return p.loading }
func (p *sleepTestPage) CanGoBack() bool    { return false }
func (p *sleepTestPage) CanGoForward() bool { return false }
func (p *sleepTestPage) SetAgentMode(bool)  {}
func (p *sleepTestPage) ReadSnapshot(context.Context, PageReadRequest) (PageSnapshot, error) {
	return PageSnapshot{URL: p.URL(), Title: p.Title()}, nil
}
func (p *sleepTestPage) Act(context.Context, ActRequest) (ActOutcome, error) {
	return ActOutcome{OK: true}, nil
}
func (p *sleepTestPage) SetViewport(context.Context, ViewportSpec) error { return nil }
func (p *sleepTestPage) Screenshot(context.Context) (ScreenshotResult, error) {
	return ScreenshotResult{}, nil
}
func (p *sleepTestPage) Close()                                     { p.closed.Store(true) }
func (p *sleepTestPage) PauseAndMuteMedia()                         {}
func (p *sleepTestPage) RestoreHiddenMute()                         {}
func (p *sleepTestPage) SetUserMuted(m bool)                        { p.muted.Store(m) }
func (p *sleepTestPage) IsAudible() bool                            { return p.audible.Load() }
func (p *sleepTestPage) IsAudioMuted() bool                         { return p.muted.Load() }
func (p *sleepTestPage) Favicon() *ui.Bitmap                        { return p.fav }
func (p *sleepTestPage) SessionState() ([]byte, error)              { return bytes.Clone(p.sessionState), nil }
func (p *sleepTestPage) PendingCertError() *CertErrorPrompt         { return p.certErr }
func (p *sleepTestPage) TrustPendingCertAndReload() bool            { return false }
func (p *sleepTestPage) DismissPendingCertError()                   { p.certErr = nil }
func (p *sleepTestPage) PendingAuthPrompt() *AuthPrompt             { return nil }
func (p *sleepTestPage) SubmitAuthAndReload(string, string) bool    { return false }
func (p *sleepTestPage) DismissAuthPrompt()                         {}
func (p *sleepTestPage) PendingPermissionPrompt() *PermissionPrompt { return nil }
func (p *sleepTestPage) GrantPendingPermission(bool) bool           { return false }
func (p *sleepTestPage) DenyPendingPermission() bool                { return false }

func newSleepTestService(t *testing.T, clock func() time.Time) (*Service, *fakePageDriver, *[]BrowserPageCreateRequest) {
	t.Helper()
	drv := newFakePageDriver()
	var reqMu sync.Mutex
	var reqs []BrowserPageCreateRequest
	drv.onBrowserCreate = func(_ context.Context, req BrowserPageCreateRequest) (BrowserPageHandle, error) {
		reqMu.Lock()
		reqs = append(reqs, req)
		reqMu.Unlock()
		return &sleepTestPage{
			url:          req.Target.URL,
			title:        req.Target.DisplayLabel,
			sessionState: []byte("state:" + req.Target.URL),
		}, nil
	}
	svc := NewService(ServiceOptions{
		DataDir:    t.TempDir(),
		PageDriver: drv,
		Now:        clock,
	})
	t.Cleanup(svc.Close)
	return svc, drv, &reqs
}

func TestBrowserTabSleepEnforcesFiveHiddenLimitAndCapturesSessionState(t *testing.T) {
	now := time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)
	svc, _, reqs := newSleepTestService(t, func() time.Time { return now })
	mgr := svc.BrowserManager()
	ctx := context.Background()

	const sid = "sess-sleep-cap"
	const surf = "ext:plume.browser:browser-panel:1"
	mgr.SetSurfaceVisible(sid, surf, true)
	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	// 在同一可见浏览器面板中连续打开 8 个标签：1 个屏幕可见 + 5 个后台保活 = 6 个存活，最旧 2 个必须休眠。
	var tabIDs []string
	var firstPage *sleepTestPage
	cachedFav := &ui.Bitmap{}
	for i := range 8 {
		now = now.Add(time.Second)
		tgt, err := webpage.ResolveTarget(fmt.Sprintf("https://tab%d.example.com/start", i), webpage.PolicyOptions{})
		if err != nil {
			t.Fatal(err)
		}
		info, h, err := mgr.OpenTabWithLease(ctx, lease, sid, surf, tgt, true, false)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstPage = h.(*sleepTestPage)
			firstPage.mu.Lock()
			firstPage.url = "https://tab0.example.com/spa/detail/42"
			firstPage.title = "Detail #42"
			firstPage.fav = cachedFav
			firstPage.sessionState = []byte("mygo-session-snapshot-tab0")
			firstPage.mu.Unlock()
		}
		tabIDs = append(tabIDs, info.ID)
	}

	tabs := mgr.ListTabsForSurface(sid, surf)
	loadedCount, sleepingCount := 0, 0
	for _, tab := range tabs {
		if tab.Loaded {
			loadedCount++
		}
		if tab.Sleeping {
			sleepingCount++
		}
	}
	if loadedCount != MaxHiddenBrowserTabs+1 || sleepingCount != 2 {
		t.Fatalf("可见面板打开 8 页后期望 6 活(1可见+5后台)与 2 休眠，实际 loaded=%d sleeping=%d", loadedCount, sleepingCount)
	}
	if !firstPage.closed.Load() {
		t.Fatal("最旧的第 0 页应已销毁句柄进入休眠")
	}

	// 验证休眠前已回写最新 SPA URL、标题与 Favicon 缓存。
	info0, ok := mgr.TabInfoByID(sid, tabIDs[0])
	if !ok || !info0.Sleeping || info0.Loaded {
		t.Fatalf("第 0 页状态异常：ok=%v info=%+v", ok, info0)
	}
	if info0.URL != "https://tab0.example.com/spa/detail/42" || info0.Title != "Detail #42" {
		t.Fatalf("休眠前未回写最新路由/标题：url=%q title=%q", info0.URL, info0.Title)
	}
	if mgr.CachedTabFavicon(sid, tabIDs[0]) != cachedFav {
		t.Fatal("休眠前应缓存站点 Favicon 供顶栏标签继续展示")
	}

	// 唤醒休眠的第 0 页，必须携带休眠前抓取的 SessionState 并以最新 URL 重建。
	reqBefore := len(*reqs)
	wokenInfo, _, err := mgr.ResolveHandle(ctx, sid, tabIDs[0], false)
	if err != nil {
		t.Fatal(err)
	}
	if !wokenInfo.Loaded || wokenInfo.Sleeping {
		t.Fatalf("唤醒后应恢复已加载非休眠态：%+v", wokenInfo)
	}
	if len(*reqs) != reqBefore+1 {
		t.Fatalf("期望触发 1 次新建页请求，实际 %d", len(*reqs)-reqBefore)
	}
	wakeReq := (*reqs)[len(*reqs)-1]
	if string(wakeReq.SessionState) != "mygo-session-snapshot-tab0" {
		t.Fatalf("唤醒请求应透传 SessionState，实际 %q", string(wakeReq.SessionState))
	}
	if wakeReq.Target.URL != "https://tab0.example.com/spa/detail/42" {
		t.Fatalf("唤醒目标 URL 应为休眠前最新地址，实际 %q", wakeReq.Target.URL)
	}
}

func TestBrowserTabSleepRespectsIdleTTLAndExemptions(t *testing.T) {
	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 28, 19, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		curNow = curNow.Add(d)
		clockMu.Unlock()
	}

	svc, _, _ := newSleepTestService(t, getNow)
	mgr := svc.BrowserManager()
	ctx := context.Background()
	lease := webpage.Lease{PluginID: webpage.BrowserPluginID, InstanceGen: 1}
	svc.RegisterLease(lease)

	const sid = "sess-exempt"
	const surf = "ext:plume.browser:browser-panel:2"
	mgr.SetSurfaceVisible(sid, surf, true)

	open := func(u string) (TabInfo, *sleepTestPage) {
		tgt, err := webpage.ResolveTarget(u, webpage.PolicyOptions{})
		if err != nil {
			t.Fatal(err)
		}
		info, h, err := mgr.OpenTabWithLease(ctx, lease, sid, surf, tgt, true, false)
		if err != nil {
			t.Fatal(err)
		}
		return info, h.(*sleepTestPage)
	}

	tabIdle, pageIdle := open("https://idle.example.com")
	tabAudio, pageAudio := open("https://audio.example.com")
	_, pageCert := open("https://cert.example.com")
	_, pageVisible := open("https://visible.example.com")

	pageAudio.audible.Store(true)
	pageCert.certErr = &CertErrorPrompt{Host: "cert.example.com", Error: "self-signed"}

	// 推进 19 分钟：均未超过 20 分钟，普通后台页仍存活。
	advance(19 * time.Minute)
	if n := mgr.SweepIdleTabs(); n != 0 {
		t.Fatalf("19 分钟未满 20 分钟不应休眠任何标签，实际 %d", n)
	}

	// 再推进 2 分钟（总 21 分钟）：普通后台页休眠；可见页、发声页、证书弹窗页均必须豁免。
	advance(2 * time.Minute)
	if n := mgr.SweepIdleTabs(); n != 1 {
		t.Fatalf("满 21 分钟后应仅休眠 1 个普通后台页，实际 %d", n)
	}
	if !pageIdle.closed.Load() {
		t.Fatalf("空闲页 %s 应已休眠", tabIdle.ID)
	}
	if pageVisible.closed.Load() || pageAudio.closed.Load() || pageCert.closed.Load() {
		t.Fatalf("可见/发声/弹窗页不得休眠：vis=%v audio=%v cert=%v",
			pageVisible.closed.Load(), pageAudio.closed.Load(), pageCert.closed.Load())
	}

	// 切走长期观看的 tabVisible 时，tabVisible 从离开屏幕此刻起重算 20 分钟，不得立刻被杀。
	_, _ = mgr.SwitchTab(sid, tabAudio.ID, false)
	if pageVisible.closed.Load() {
		t.Fatal("刚从屏幕切走的旧活跃页应从切走时刻重新起算 20 分钟，不得立即休眠")
	}

	// 静音发声页 + 关闭弹窗并隐藏面板：已离屏 21 分钟的 tabCert 立即休眠，其余 2 页从离屏时刻起重算 20 分钟。
	pageAudio.muted.Store(true)
	pageCert.certErr = nil
	mgr.SetSurfaceVisible(sid, surf, false)
	if !pageCert.closed.Load() {
		t.Fatal("解除证书弹窗拦截后，已离屏超 20 分钟的 tabCert 应立即休眠")
	}
	if pageVisible.closed.Load() || pageAudio.closed.Load() {
		t.Fatal("刚切走/刚隐藏的 tabVisible 与 tabAudio 在未满 20 分钟前不应休眠")
	}
	advance(21 * time.Minute)
	if n := mgr.SweepIdleTabs(); n != 2 {
		t.Fatalf("面板隐藏并超时后其余 2 页应全部休眠，实际 %d", n)
	}
	if !pageVisible.closed.Load() || !pageAudio.closed.Load() || !pageCert.closed.Load() {
		t.Fatalf("预期全部句柄已关闭：vis=%v audio=%v cert=%v",
			pageVisible.closed.Load(), pageAudio.closed.Load(), pageCert.closed.Load())
	}
}

func TestBrowserTabSleepTimerAutoFiresAndSkipsLocalHTMLSessionState(t *testing.T) {
	svc, _, reqs := newSleepTestService(t, nil)
	mgr := svc.BrowserManager()
	mgr.SetSleepLimits(MaxHiddenBrowserTabs, 30*time.Millisecond)
	ctx := context.Background()

	// 验证单次后台到期定时器自动触发休眠（无需手动 SweepIdleTabs）。
	tmpDir := t.TempDir()
	localPath := filepath.Join(tmpDir, "demo.html")
	if err := os.WriteFile(localPath, []byte("<h1>demo</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	localTgt, err := webpage.ResolveTarget(localPath, webpage.PolicyOptions{CWD: tmpDir})
	if err != nil {
		t.Fatal(err)
	}
	info, h, err := mgr.OpenTab(ctx, "sess-timer", localTgt, true, false)
	if err != nil {
		t.Fatal(err)
	}
	page := h.(*sleepTestPage)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !page.closed.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if !page.closed.Load() {
		t.Fatal("后台单次空闲定时器应自动触发休眠释放本地 HTML 标签句柄")
	}

	// 本地 HTML 唤醒时绝不能透传旧的 SessionState（防止复用已吊销的 plume-local 临时令牌）。
	reqBefore := len(*reqs)
	if _, _, err := mgr.ResolveHandle(ctx, "sess-timer", info.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(*reqs) != reqBefore+1 {
		t.Fatalf("期望重新建页 1 次，实际 %d", len(*reqs)-reqBefore)
	}
	if len((*reqs)[len(*reqs)-1].SessionState) != 0 {
		t.Fatalf("本地 HTML 唤醒不应透传 SessionState，实际 len=%d", len((*reqs)[len(*reqs)-1].SessionState))
	}
}

func TestBrowserTabSleepProtectsAgentTurnAndResumesAfterTurnFinished(t *testing.T) {
	now := time.Date(2026, 12, 28, 20, 0, 0, 0, time.UTC)
	svc, _, _ := newSleepTestService(t, func() time.Time { return now })
	mgr := svc.BrowserManager()
	ctx := context.Background()

	tgt, _ := webpage.ResolveTarget("https://agent.example.com", webpage.PolicyOptions{})
	_, h, err := mgr.OpenTab(ctx, "sess-agent", tgt, true, true)
	if err != nil {
		t.Fatal(err)
	}
	page := h.(*sleepTestPage)

	// Agent 轮次进行中即使超过 20 分钟也不得休眠。
	now = now.Add(30 * time.Minute)
	if n := mgr.SweepIdleTabs(); n != 0 || page.closed.Load() {
		t.Fatalf("Agent 轮次进行中不得休眠：n=%d closed=%v", n, page.closed.Load())
	}

	// 轮次结束后重新起算空闲时长，再过 21 分钟自动休眠。
	mgr.OnTurnFinished("sess-agent")
	now = now.Add(21 * time.Minute)
	if n := mgr.SweepIdleTabs(); n != 1 || !page.closed.Load() {
		t.Fatalf("Agent 轮次结束超 20 分钟后应休眠：n=%d closed=%v", n, page.closed.Load())
	}
}

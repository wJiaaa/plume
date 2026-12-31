// settings_fda_test.go 无头验证浏览器原生设置页 macOS Chrome 登录态同步的 FDA 权限引导、
// 授权完成后自动重试、原始英文协议报错拦截、防循环保护以及引导竞态与卸载取消。
package browser

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func setFDAGuideRunnerForTest(fn fdaGuideFunc) fdaGuideFunc {
	var prev fdaGuideFunc
	if cur := fdaGuideRunner.Load(); cur != nil {
		prev = *cur
	}
	if fn == nil {
		fdaGuideRunner.Store(nil)
		return prev
	}
	cp := fn
	fdaGuideRunner.Store(&cp)
	return prev
}

func init() {
	// 因为单元测试严禁拉起真实 macOS 系统设置窗口，所以默认注入无副作用桩函数。
	setFDAGuideRunnerForTest(func(context.Context, permissionflow.Permission, permissionflow.GuideOptions) (permissionflow.Status, error) {
		return permissionflow.Denied, nil
	})
}

type fdaGuideInvocation struct {
	ctx  context.Context
	perm permissionflow.Permission
	opts permissionflow.GuideOptions
}

func installTestFDAGuide(t *testing.T, fn fdaGuideFunc) {
	t.Helper()
	prev := setFDAGuideRunnerForTest(fn)
	t.Cleanup(func() {
		setFDAGuideRunnerForTest(prev)
	})
}

func waitFDAGuideCall(t *testing.T, ch <-chan fdaGuideInvocation) fdaGuideInvocation {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case got := <-ch:
		return got
	case <-timer.C:
		t.Fatal("timed out waiting for permissionflow.Guide call")
		return fdaGuideInvocation{}
	}
}

func pumpUntil(t *testing.T, tt *ui.Tester, desc string, cond func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		tt.Frame()
		if cond() {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s; texts=%v", desc, tt.Texts())
		case <-ticker.C:
		}
	}
}

func assertNoRawSyncProtocolLeak(t *testing.T, texts []string) {
	t.Helper()
	joined := strings.Join(texts, "\n")
	for _, needle := range []string{"permission_denied", "webhost:", "Full Disk Access", "Keychain unavailable"} {
		if strings.Contains(joined, needle) {
			t.Fatalf("unexpected raw protocol error %q leaked into UI texts=%v", needle, texts)
		}
	}
}

func TestBrowserSettingsEnableChromeSyncAutoGuidesFDAAndAutoRetriesOnGrant(t *testing.T) {
	h := newSettingsHarness()
	h.snap.ChromeProfiles = []ChromeProfile{}
	owner := NewState()
	palSig := ui.NewSignal(settingsLightPalette())
	mZH := locales.In("zh-Hans")

	guideCalls := make(chan fdaGuideInvocation, 4)
	releaseGuide := make(chan permissionflow.Status, 1)
	var guideCount atomic.Int32
	installTestFDAGuide(t, func(ctx context.Context, perm permissionflow.Permission, opts permissionflow.GuideOptions) (permissionflow.Status, error) {
		guideCount.Add(1)
		guideCalls <- fdaGuideInvocation{ctx: ctx, perm: perm, opts: opts}
		select {
		case st := <-releaseGuide:
			return st, nil
		case <-ctx.Done():
			return permissionflow.Denied, ctx.Err()
		}
	})

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		theme.Bind(palSig)
		BuildPage(owner, h.host())
	}, 760, 960)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 开启开关并点击「允许同步」：尚未回报 NeedsFDA 时不提前拉起引导。
	clickRoleByName(t, tt, mZH.BrowserSettingsChromeSyncTitle(), ui.RoleSwitch)
	tt.Frame()
	if err := tt.Click(mZH.BrowserSettingsChromeAllow()); err != nil {
		t.Fatalf("click allow sync failed: %v", err)
	}
	tt.Frame()
	if guideCount.Load() != 0 {
		t.Fatalf("guide should wait for NeedsFDA status before launching, got count=%d", guideCount.Load())
	}

	// 2. 宿主首次探测返回 NeedsFDA：自动拉起系统设置授权引导，重复刷新不重复弹窗。
	h.snap.ChromeSync = &ChromeSyncStatus{
		Supported:      true,
		Enabled:        true,
		NeedsFDA:       true,
		Paused:         true,
		LastErrMessage: "browser: macOS Full Disk Access permission required to read Chrome cookies",
	}
	uiCtx.Post(h.bumpExternalRev)
	tt.Frame()
	tt.Frame()

	call := waitFDAGuideCall(t, guideCalls)
	if call.perm != permissionflow.FullDiskAccess || call.opts.Name != "Plume" {
		t.Fatalf("expected FullDiskAccess guide with Name=Plume, got perm=%v opts=%+v", call.perm, call.opts)
	}
	uiCtx.Post(h.bumpExternalRev)
	tt.Frame()
	tt.Frame()
	if guideCount.Load() != 1 {
		t.Fatalf("duplicate NeedsFDA refresh must not re-open guide, got count=%d", guideCount.Load())
	}

	// 3. 授权返回 Granted：自动触发一次 SyncChromeNow 并清除 FDA 提示。
	h.onSyncChrome = func(snap *Snapshot) {
		snap.ChromeProfiles = []ChromeProfile{
			{Dir: "Default", DisplayName: "Personal", Active: true, HasCookies: true},
		}
		snap.ChromeSync = &ChromeSyncStatus{
			Supported:      true,
			Enabled:        true,
			NeedsFDA:       false,
			Paused:         false,
			SyncedCount:    3,
			LastSyncAtUnix: 1797510500,
			ActiveProfile:  "Default",
		}
	}
	releaseGuide <- permissionflow.Granted

	pumpUntil(t, tt, "post-grant auto sync completion", func() bool {
		return tt.HasText(mZH.BrowserSettingsChromeCount(3))
	})
	if h.syncCount != 1 {
		t.Fatalf("expected 1 automatic SyncChromeNow after FDA grant, got %d", h.syncCount)
	}
	if tt.HasText(mZH.BrowserSettingsChromeFdaNeeded()) {
		t.Fatalf("FDA hint should clear after auto sync succeeds, texts=%v", tt.Texts())
	}
	assertNoRawSyncProtocolLeak(t, tt.Texts())
	assertCleanSettingsSignals(t, tt)
}

func TestBrowserSettingsRetryChromeSyncFDAErrorNoLoopAndDisposedCancel(t *testing.T) {
	h := newSettingsHarness()
	h.snap.Settings.ChromeCookieSync = true
	h.snap.Settings.ChromeSyncConfirmed = true
	h.snap.ChromeSync = &ChromeSyncStatus{
		Supported:      true,
		Enabled:        true,
		NeedsFDA:       true,
		Paused:         true,
		LastErrMessage: "browser: macOS Full Disk Access permission required to read Chrome cookies",
	}
	owner := NewState()
	palSig := ui.NewSignal(settingsLightPalette())
	mZH := locales.In("zh-Hans")

	guideCalls := make(chan fdaGuideInvocation, 4)
	releaseGuide := make(chan permissionflow.Status, 1)
	canceledCh := make(chan struct{}, 1)
	var guideCount atomic.Int32
	installTestFDAGuide(t, func(ctx context.Context, perm permissionflow.Permission, opts permissionflow.GuideOptions) (permissionflow.Status, error) {
		n := guideCount.Add(1)
		guideCalls <- fdaGuideInvocation{ctx: ctx, perm: perm, opts: opts}
		if n == 1 {
			select {
			case st := <-releaseGuide:
				return st, nil
			case <-ctx.Done():
				return permissionflow.Denied, ctx.Err()
			}
		}
		<-ctx.Done()
		canceledCh <- struct{}{}
		return permissionflow.Granted, nil
	})

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(owner, h.host())
	}, 760, 960)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 点击重试遇到 FDA 错误：隐藏原始英文协议串并拉起引导；授权后若仍报错不再循环拉起。
	rawFDAErr := errors.New("permission_denied: webhost: browser: macOS Full Disk Access permission required")
	h.nextSyncErr = rawFDAErr
	if err := tt.Click(mZH.CommonRetry()); err != nil {
		t.Fatalf("click retry failed: %v", err)
	}
	tt.Frame()
	assertNoRawSyncProtocolLeak(t, tt.Texts())
	waitFDAGuideCall(t, guideCalls)

	h.nextSyncErr = rawFDAErr
	beforeSync := h.syncCount
	releaseGuide <- permissionflow.Granted
	pumpUntil(t, tt, "post-guide retry attempt", func() bool {
		return h.syncCount > beforeSync
	})
	tt.Frame()
	assertNoRawSyncProtocolLeak(t, tt.Texts())
	if guideCount.Load() != 1 {
		t.Fatalf("post-guide retry FDA failure must not loop opening guide, got count=%d", guideCount.Load())
	}

	// 2. 手动打开引导后关闭页面：后台 guide 上下文须立即取消，且不再触发同步。
	if err := tt.Click(mZH.BrowserSettingsChromeFdaGuide()); err != nil {
		t.Fatalf("click fda guide failed: %v", err)
	}
	tt.Frame()
	waitFDAGuideCall(t, guideCalls)
	syncBeforeClose := h.syncCount
	tt.Close()

	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case <-canceledCh:
	case <-timer.C:
		t.Fatal("closing settings view must cancel in-flight FDA guide context")
	}
	if h.syncCount != syncBeforeClose {
		t.Fatalf("disposed settings view must not trigger SyncChromeNow: before=%d after=%d", syncBeforeClose, h.syncCount)
	}
}

// 后台还会自己再试时不能说「已暂停」，真停下来等用户时才说。
func TestBrowserSettingsSyncNowTellsRetryingFromPaused(t *testing.T) {
	mZH := locales.In("zh-Hans")
	for _, paused := range []bool{false, true} {
		h := newSettingsHarness()
		h.snap.Settings.ChromeCookieSync = true
		h.snap.Settings.ChromeSyncConfirmed = true
		h.snap.ChromeSync = &ChromeSyncStatus{Supported: true, Enabled: true, SyncedCount: 2, ActiveProfile: "Default"}
		owner := NewState()
		palSig := ui.NewSignal(settingsLightPalette())
		tt := ui.NewTester(func() {
			theme.Bind(palSig)
			BuildPage(owner, h.host())
		}, 760, 960)
		tt.SetLocale("zh-Hans")
		tt.Frame()
		tt.Frame()

		h.nextSyncErr = errors.New("browser: macOS Keychain unavailable to decrypt Chrome cookies")
		h.snap.ChromeSync = &ChromeSyncStatus{Supported: true, Enabled: true, Paused: paused, SyncedCount: 2, ActiveProfile: "Default"}
		if err := tt.Click(mZH.BrowserSettingsChromeSyncNow()); err != nil {
			t.Fatalf("点击立即同步失败: %v", err)
		}
		want := mZH.BrowserSettingsChromeRetrying()
		if paused {
			want = mZH.BrowserSettingsChromePaused()
		}
		pumpUntil(t, tt, want, func() bool { return tt.HasText(want) })
		if !paused && tt.HasText(mZH.BrowserSettingsChromePaused()) {
			t.Fatalf("还会自动重试时不该说已暂停，got %v", tt.Texts())
		}
		assertNoRawSyncProtocolLeak(t, tt.Texts())
		tt.Close()
	}
}

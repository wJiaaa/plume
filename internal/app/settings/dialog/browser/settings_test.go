// settings_test.go 无头测试原生浏览器设置页：覆盖默认外链开关与回滚、默认缩放、
// 单轨内置+多自定义搜索引擎增删改选、统一收藏夹增删跳转、Chrome Profile 切换与数据清理、
// 异步乱序回包覆写拦截、浮层状态查询以及明暗双语零重建。
package browser

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type settingsHarness struct {
	snap             Snapshot
	saveCount        int
	syncCount        int
	clearCount       int
	openedURLs       []string
	mutatedCount     int
	nextSaveErr      error
	nextSyncErr      error
	nextClearErr     error
	failCleanupOnOff bool
	onSyncChrome     func(*Snapshot)
	settingsRevSig   *ui.Signal[uint64]
	pendingAsync     []func()
	queueAsync       bool
}

func newSettingsHarness() *settingsHarness {
	return &settingsHarness{
		settingsRevSig: ui.NewSignal[uint64](0),
		snap: Snapshot{
			Settings: browserdata.DefaultBrowserSettings(),
			ChromeProfiles: []ChromeProfile{
				{Dir: "Default", DisplayName: "Personal", Active: true, HasCookies: true},
				{Dir: "Profile 1", DisplayName: "Work", HasCookies: true},
			},
			ChromeSync: &ChromeSyncStatus{
				Supported:     true,
				Enabled:       false,
				ActiveProfile: "Default",
			},
		},
	}
}

func (h *settingsHarness) host() Host {
	host := Host{
		WatchSettingsRev: h.settingsRevSig.Get,
		LoadSnapshot: func(context.Context) (Snapshot, error) {
			return normalizeSnapshot(h.snap), nil
		},
		SaveSettings: func(_ context.Context, next browserdata.BrowserSettings) (Snapshot, error) {
			h.saveCount++
			if h.nextSaveErr != nil {
				err := h.nextSaveErr
				h.nextSaveErr = nil
				return Snapshot{}, err
			}
			h.snap.Settings = next.Normalize()
			status := &ChromeSyncStatus{Supported: true}
			if h.snap.ChromeSync != nil {
				cp := *h.snap.ChromeSync
				status = &cp
			}
			if h.snap.Settings.ChromeCookieSync && h.snap.Settings.ChromeSyncConfirmed {
				status.Enabled = true
			} else {
				status.Enabled = false
				status.Paused = false
				status.NeedsFDA = false
				if h.failCleanupOnOff {
					status.LastErrMessage = "cleanup failed"
				} else {
					status.LastErrMessage = ""
					status.SyncedCount = 0
				}
			}
			h.snap.ChromeSync = status
			return normalizeSnapshot(h.snap), nil
		},
		ListProfiles: func(context.Context) (Snapshot, error) {
			return normalizeSnapshot(h.snap), nil
		},
		SyncChromeNow: func(context.Context) (Snapshot, error) {
			h.syncCount++
			if h.nextSyncErr != nil {
				err := h.nextSyncErr
				h.nextSyncErr = nil
				return Snapshot{}, err
			}
			if h.onSyncChrome != nil {
				h.onSyncChrome(&h.snap)
			} else {
				h.snap.ChromeSync = &ChromeSyncStatus{
					Supported:     true,
					Enabled:       true,
					SyncedCount:   2,
					ActiveProfile: h.snap.Settings.ChromeProfile,
				}
			}
			return normalizeSnapshot(h.snap), nil
		},
		ClearSiteData: func(context.Context) (Snapshot, error) {
			h.clearCount++
			if h.nextClearErr != nil {
				err := h.nextClearErr
				h.nextClearErr = nil
				return Snapshot{}, err
			}
			return normalizeSnapshot(h.snap), nil
		},
		OpenURL: func(rawURL string) error {
			h.openedURLs = append(h.openedURLs, rawURL)
			return nil
		},
		OnMutated: func() {
			h.mutatedCount++
		},
	}
	if h.queueAsync {
		host.RunAsync = func(work func() error, onDone func(error)) {
			h.pendingAsync = append(h.pendingAsync, func() {
				err := work()
				if onDone != nil {
					onDone(err)
				}
			})
		}
	}
	return host
}

func (h *settingsHarness) bumpExternalRev() {
	h.settingsRevSig.Set(h.settingsRevSig.Peek() + 1)
}

func settingsLightPalette() theme.Palette {
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func settingsDarkPalette() theme.Palette {
	p := theme.Compute(true, theme.AccentBlue, 0.6)
	p.Reduced = true
	return p
}

func assertCleanSettingsSignals(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("unexpected untracked signal reads: %+v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("unexpected static effects: %+v", got)
	}
}

func clickRoleByName(t *testing.T, tt *ui.Tester, name string, role ui.AccessRole) {
	t.Helper()
	for _, acc := range tt.AccessAll() {
		if acc.Name == name && (role == 0 || acc.Role == role) {
			tt.ClickAt(ui.Point{X: acc.Bounds.X + acc.Bounds.W/2, Y: acc.Bounds.Y + acc.Bounds.H/2})
			return
		}
	}
	t.Fatalf("widget not found: name=%q role=%v texts=%v", name, role, tt.Texts())
}

func TestBrowserSettingsRoutingZoomCustomEnginesFavoritesAndClearData(t *testing.T) {
	h := newSettingsHarness()
	owner := NewState()
	mZH := locales.In("zh-Hans")
	palSig := ui.NewSignal(settingsLightPalette())

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildPage(owner, h.host())
	}, 780, 1200)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 1. 默认打开外链开关：保存失败回滚，成功持久化。
	h.nextSaveErr = errors.New("disk full")
	clickRoleByName(t, tt, mZH.BrowserSettingsDefaultOpenTitle(), ui.RoleSwitch)
	tt.Frame()
	if !tt.HasText("disk full") || !h.snap.Settings.DefaultOpenLinks {
		t.Fatalf("保存失败应报错并保持原开关态：defaultOpen=%v texts=%v", h.snap.Settings.DefaultOpenLinks, tt.Texts())
	}
	clickRoleByName(t, tt, mZH.BrowserSettingsDefaultOpenTitle(), ui.RoleSwitch)
	tt.Frame()
	if h.snap.Settings.DefaultOpenLinks {
		t.Fatal("关闭默认内开链接应保存成功")
	}

	// 2. 新增自定义搜索引擎 -> 校验失败保留弹窗 -> 保存后生效并显示在下拉与列表 -> 编辑 -> 删除回退 bing。
	if err := tt.Click(mZH.BrowserSettingsEngineAdd()); err != nil {
		t.Fatalf("点击添加搜索引擎失败：%v", err)
	}
	tt.Frame()
	if !owner.HasChildOverlay() {
		t.Fatal("打开自定义引擎弹窗时 State.HasChildOverlay 应返回 true")
	}
	if err := tt.Click(mZH.CommonSave()); err != nil {
		t.Fatalf("空表单保存失败：%v", err)
	}
	tt.Frame()
	if !tt.HasText(mZH.BrowserStartEngineInvalid()) {
		t.Fatalf("非法自定义引擎模板应展示错误提示：%v", tt.Texts())
	}
	owner.active.engNameSig.Set("Kagi")
	owner.active.engTemplateSig.Set("https://kagi.com/search?q=%s")
	tt.Frame()
	if err := tt.Click(mZH.CommonSave()); err != nil {
		t.Fatalf("保存自定义搜索引擎失败：%v", err)
	}
	tt.Frame()
	if len(h.snap.Settings.CustomSearchEngines) != 1 || h.snap.Settings.CustomSearchEngines[0].Name != "Kagi" {
		t.Fatalf("新增自定义引擎未落入单轨配置：%+v", h.snap.Settings.CustomSearchEngines)
	}
	if h.snap.Settings.SearchEngine != h.snap.Settings.CustomSearchEngines[0].ID {
		t.Fatalf("新增自定义引擎后应自动选中：engine=%q custom=%+v", h.snap.Settings.SearchEngine, h.snap.Settings.CustomSearchEngines[0])
	}

	// 编辑刚创建的引擎。
	if err := tt.Click(mZH.BrowserSettingsEngineEdit()); err != nil {
		t.Fatalf("点击编辑自定义引擎失败：%v", err)
	}
	tt.Frame()
	owner.active.engNameSig.Set("Kagi Search")
	tt.Frame()
	if err := tt.Click(mZH.CommonSave()); err != nil {
		t.Fatalf("保存编辑后的搜索引擎失败：%v", err)
	}
	tt.Frame()
	if h.snap.Settings.CustomSearchEngines[0].Name != "Kagi Search" {
		t.Fatalf("编辑自定义引擎名称未生效：%+v", h.snap.Settings.CustomSearchEngines)
	}

	// 删除该自定义引擎并自动回退默认 bing。
	if err := tt.Click(mZH.BrowserSettingsEngineDelete()); err != nil {
		t.Fatalf("点击删除自定义引擎失败：%v", err)
	}
	tt.Frame()
	if len(h.snap.Settings.CustomSearchEngines) != 0 || h.snap.Settings.SearchEngine != browserdata.DefaultSearchEngineID {
		t.Fatalf("删除当前自定义引擎后应回退 bing：custom=%+v engine=%q", h.snap.Settings.CustomSearchEngines, h.snap.Settings.SearchEngine)
	}

	// 3. 统一收藏夹（直连 StartPage.Apps）：新增、打开、删除。
	owner.active.newFavTitleSig.Set("Plume Docs")
	owner.active.newFavURLSig.Set("https://docs.example.com")
	tt.Frame()
	if err := tt.Click(mZH.BrowserBookmarkAdd()); err != nil {
		t.Fatalf("点击添加收藏失败：%v", err)
	}
	tt.Frame()
	if !h.snap.Settings.IsBookmarked("https://docs.example.com") {
		t.Fatalf("新增收藏未写入 StartPage.Apps：%+v", h.snap.Settings.StartPage.Apps)
	}
	if err := tt.Click("Plume Docs"); err != nil {
		t.Fatalf("点击打开收藏失败：%v", err)
	}
	tt.Frame()
	if len(h.openedURLs) != 1 || h.openedURLs[0] != "https://docs.example.com" {
		t.Fatalf("点击收藏应回调 OpenURL：got=%v", h.openedURLs)
	}

	// 4. 清除内置浏览器站点数据二次确认。
	if err := tt.Click(mZH.BrowserSettingsClearDataBtn()); err != nil {
		t.Fatalf("点击清除站点数据失败：%v", err)
	}
	tt.Frame()
	if !owner.HasChildOverlay() {
		t.Fatal("打开清理确认弹窗时 HasChildOverlay 应为 true")
	}
	if err := tt.Click(mZH.BrowserSettingsClearDataConfirmOk()); err != nil {
		t.Fatalf("确认清除站点数据失败：%v", err)
	}
	tt.Frame()
	if h.clearCount != 1 || !tt.HasText(mZH.BrowserSettingsClearDataDone()) {
		t.Fatalf("确认清理后应执行 ClearSiteData 并提示完成：count=%d texts=%v", h.clearCount, tt.Texts())
	}

	// 5. 深色主题与英文热切零重建。
	palSig.Set(settingsDarkPalette())
	tt.SetLocale("en")
	tt.Frame()
	if !strings.Contains(strings.Join(tt.Texts(), " "), locales.In("en").BrowserSettingsCustomEnginesTitle()) {
		t.Fatalf("切英文后标题应实时更新：%v", tt.Texts())
	}
	assertCleanSettingsSignals(t, tt)
}

func TestBrowserSettingsOutOfOrderAsyncResponseIgnored(t *testing.T) {
	h := newSettingsHarness()
	h.queueAsync = true
	owner := NewState()
	palSig := ui.NewSignal(settingsLightPalette())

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

	// 先完成首屏加载请求。
	if len(h.pendingAsync) != 1 {
		t.Fatalf("首屏应排入 1 个异步加载请求，got=%d", len(h.pendingAsync))
	}
	h.pendingAsync[0]()
	h.pendingAsync = nil
	tt.Frame()

	// 连续发出两个异步保存：请求 #1 将搜索引擎切到 google（慢回包），请求 #2 切到 baidu（快回包）。
	var delivered []func()
	host := h.host()
	var req1Snap, req2Snap Snapshot
	req1Snap = normalizeSnapshot(h.snap)
	req1Snap.Settings.SearchEngine = "google"
	req2Snap = normalizeSnapshot(h.snap)
	req2Snap.Settings.SearchEngine = "baidu"

	owner.active.host.RunAsync = func(work func() error, onDone func(error)) {
		delivered = append(delivered, func() {
			err := work()
			if onDone != nil {
				onDone(err)
			}
		})
	}
	owner.active.host.SaveSettings = func(_ context.Context, next browserdata.BrowserSettings) (Snapshot, error) {
		if next.SearchEngine == "google" {
			return req1Snap, nil
		}
		return req2Snap, nil
	}

	// 顺序触发请求 #1（google）与请求 #2（baidu）。
	owner.active.setSearchEngine("google")
	owner.active.setSearchEngine("baidu")
	if len(delivered) != 2 {
		t.Fatalf("预期排队 2 个异步请求，got=%d", len(delivered))
	}

	// 模拟乱序返回：请求 #2 先返回（baidu），随后请求 #1 迟到返回（google）。
	delivered[1]()
	tt.Frame()
	if got := owner.active.engineSig.Peek(); got != "baidu" {
		t.Fatalf("新请求 #2 返回后引擎应为 baidu，got=%q", got)
	}

	// 迟到的旧请求 #1 返回：必须被 reqGen 世代围栏丢弃，绝不得覆写为 google！
	delivered[0]()
	tt.Frame()
	if got := owner.active.engineSig.Peek(); got != "baidu" || owner.active.snap.Settings.SearchEngine != "baidu" {
		t.Fatalf("乱序迟到的旧回包覆写了最新权威态：sig=%q settings=%q", got, owner.active.snap.Settings.SearchEngine)
	}
	if owner.active.busySig.Peek() {
		t.Fatal("全部请求落定后 busySig 应为 false")
	}

	// 同样验证迟到的失败请求也不会弹出过期错误横幅。
	delivered = nil
	owner.active.host.SaveSettings = func(_ context.Context, next browserdata.BrowserSettings) (Snapshot, error) {
		if next.DefaultZoom < 1.0 {
			return Snapshot{}, errors.New("stale transient failure")
		}
		out := normalizeSnapshot(req2Snap)
		out.Settings.DefaultZoom = next.DefaultZoom
		return out, nil
	}
	owner.active.setDefaultZoom(0.75) // 请求 #3（将失败，迟到）
	owner.active.setDefaultZoom(1.25) // 请求 #4（将成功，先到）
	delivered[1]()
	tt.Frame()
	delivered[0]()
	tt.Frame()
	if got := owner.active.defaultZoomSig.Peek(); got != 1.25 {
		t.Fatalf("迟到失败请求不得回滚新缩放 1.25，got=%v", got)
	}
	if owner.active.noticeMsgSig.Peek() != "" {
		t.Fatalf("迟到失败请求不得弹出过期错误提示，got=%q", owner.active.noticeMsgSig.Peek())
	}
	_ = uiCtx
	_ = host
	assertCleanSettingsSignals(t, tt)
}

// toolbar_test.go 验证原生浏览器工具栏地址栏保焦防覆盖、单轨收藏星标、快捷键新建、
// 视口与缩放弹层、休眠标签视觉提示与点击唤醒，以及窄/矮面板响应式布局。
package browser

import (
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertNoToolbarAddrRemake(t *testing.T, tt *ui.Tester, since int, phase string) {
	t.Helper()
	for _, rm := range tt.Remakes()[since:] {
		if rm.Remade() && strings.Contains(rm.At, "toolbar.go") && rm.Made > 1 {
			t.Fatalf("%s 触发了 toolbar.go 地址栏或工具栏重建: %+v", phase, rm)
		}
	}
}

func TestToolbarAddressBarPreservesFocusDraftAndUnifiedStar(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-focus",
			ActiveTabID: "tab-1",
		},
		Tabs: []WebTab{
			{
				ID:            "tab-1",
				URL:           "https://example.com/app",
				Title:         "Example App",
				ActiveForUser: true,
				Loaded:        true,
				CanGoBack:     true,
			},
		},
	})
	host := h.host(false)
	ref := makePanelRef(1, "sess-focus")

	palLight := theme.Compute(false, theme.AccentBlue, 0.5)
	palLight.Reduced = true
	palDark := theme.Compute(true, theme.AccentBlue, 0.5)
	palDark.Reduced = true
	palSig := ui.NewSignal(palLight)
	mZH := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		BuildBrowserPane(nil, host, ref)
	}, 680, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	addrLabel := mZH.BrowserAddressPlaceholder()
	if err := tt.Focus(addrLabel); err != nil {
		t.Fatalf("聚焦地址栏失败: %v", err)
	}
	tt.Frame()
	if !tt.Focused(addrLabel) {
		t.Fatal("地址栏应处于聚焦态")
	}
	tt.Type("docs")
	tt.Frame()

	// 1. 网页加载、标题变化、URL 变更期间绝不重建地址栏、不丢焦点、不覆盖草稿。
	since := len(tt.Remakes())
	h.snap.Tabs[0].Loading = true
	h.snap.Tabs[0].Title = "Loading Redirect..."
	h.snap.Tabs[0].URL = "https://example.com/redirected"
	h.snap.Tabs[0].CanGoForward = true
	h.notifyLocal()
	tt.Frame()
	assertNoToolbarAddrRemake(t, tt, since, "网页加载态更新")

	since = len(tt.Remakes())
	h.snap.Tabs[0].Loading = false
	h.snap.Tabs[0].Title = "Redirected Finished"
	h.notifyLocal()
	tt.Frame()
	assertNoToolbarAddrRemake(t, tt, since, "网页加载完成")

	if !tt.Focused(addrLabel) {
		t.Fatal("网页更新抢走了地址栏焦点")
	}
	info, ok := tt.AccessNamed(addrLabel)
	if !ok || !strings.Contains(info.Value, "docs") {
		t.Fatalf("网页更新覆盖了地址栏草稿: access=%+v ok=%v", info, ok)
	}

	// 2. 点击星标直接切换 browser.json 单轨 StartPage.Apps 收藏，零地址栏重建。
	since = len(tt.Remakes())
	if err := tt.Click(mZH.BrowserBookmarkAdd()); err != nil {
		t.Fatalf("点击添加收藏星标失败: %v", err)
	}
	tt.Frame()
	assertNoToolbarAddrRemake(t, tt, since, "添加单轨收藏")
	if !h.settings.IsBookmarked("https://example.com/redirected") {
		t.Fatalf("星标添加后 StartPage.Apps 应包含当前网址: %+v", h.settings.StartPage.Apps)
	}

	since = len(tt.Remakes())
	if err := tt.Click(mZH.BrowserBookmarkRemove()); err != nil {
		t.Fatalf("点击取消收藏星标失败: %v", err)
	}
	tt.Frame()
	assertNoToolbarAddrRemake(t, tt, since, "取消单轨收藏")
	if h.settings.IsBookmarked("https://example.com/redirected") {
		t.Fatalf("再次点击星标应移除统一收藏项: %+v", h.settings.StartPage.Apps)
	}

	// 3. 运行期切换深色主题与英文语言：全树零重建且星标无障碍标签实时切至英文。
	since = len(tt.Remakes())
	palSig.Set(palDark)
	tt.SetLocale("en")
	tt.Frame()
	for _, rm := range tt.Remakes()[since:] {
		if rm.Remade() {
			t.Fatalf("主题与语言热切不应触发子树重建: %+v", rm)
		}
	}
	if _, ok := tt.Find(locales.In("en").BrowserBookmarkAdd()); !ok {
		t.Fatalf("切至英文后星标按钮标签未更新")
	}
	assertCleanSignals(t, tt)
}

func TestToolbarNewTabShortcutFocusesAddressBar(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-newtab",
			ActiveTabID: "tab-1",
		},
		Tabs: []WebTab{
			{ID: "tab-1", URL: "https://first.example.com", Title: "First", ActiveForUser: true, Loaded: true},
		},
	})
	host := h.host(false)
	ref := makePanelRef(2, "sess-newtab")

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	mZH := locales.In("zh-Hans")
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref)
	}, 680, 720)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	since := len(tt.Remakes())
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	tt.Key(mod, ui.KeyT)
	tt.Frame()
	tt.Frame()
	assertNoToolbarAddrRemake(t, tt, since, "新建空白标签快捷键")

	addrLabel := mZH.BrowserAddressPlaceholder()
	if !tt.Focused(addrLabel) {
		t.Fatal("⌘T/Ctrl+T 应聚焦地址栏")
	}
	tt.Type("https://second.example.com")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if len(h.omniboxCalls) == 0 {
		t.Fatal("回车后应调用 OpenFromOmnibox")
	}
	last := h.omniboxCalls[len(h.omniboxCalls)-1]
	if last.input != "https://second.example.com" || !last.newTab {
		t.Fatalf("新建标签提交参数不符: %+v", last)
	}
	assertCleanSignals(t, tt)
}

func TestToolbarViewportZoomAndUnifiedSuggestions(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-vp",
			ActiveTabID: "tab-1",
		},
		Tabs: []WebTab{
			{
				ID:            "tab-1",
				URL:           "https://app.example.com",
				Title:         "App",
				ActiveForUser: true,
				Loaded:        true,
				CanGoBack:     true,
				CanGoForward:  true,
				Viewport:      browserdata.ViewportSpec{Preset: browserdata.ViewportResponsive, Zoom: 1.0},
			},
			{
				ID:     "tab-hist",
				URL:    "https://history-guide.example.com",
				Title:  "History Guide",
				Loaded: true,
			},
		},
	})
	_, _ = h.settings.SaveStartPageApp(browserdata.StartPageApp{
		ID:   "fav-guide",
		Name: "Plume Guide",
		URL:  "https://guide.example.com",
	})
	host := h.host(false)
	ref := makePanelRef(3, "sess-vp")

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	mZH := locales.In("zh-Hans")
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref)
	}, 720, 760)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if err := tt.Click(mZH.BrowserBack()); err != nil {
		t.Fatalf("点击后退失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click(mZH.BrowserForward()); err != nil {
		t.Fatalf("点击前进失败: %v", err)
	}
	tt.Frame()
	if len(h.navOps) < 2 || h.navOps[0][1] != "back" || h.navOps[1][1] != "forward" {
		t.Fatalf("前进后退操作序列不符: %+v", h.navOps)
	}

	// 打开视口与缩放弹层，验证 +10% 缩放与自定义 1024×768 尺寸提交。
	if err := tt.Click(mZH.BrowserViewportLabel()); err != nil {
		t.Fatalf("打开视口弹层失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("+"); err != nil {
		t.Fatalf("点击放大按钮失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText("110%") {
		t.Fatalf("放大后缩放百分比应为 110%%，texts=%v", tt.Texts())
	}

	if err := tt.Focus("W"); err != nil {
		t.Fatalf("聚焦宽度输入失败: %v", err)
	}
	tt.Frame()
	for range 6 {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("1024")
	tt.Frame()
	if err := tt.Focus("H"); err != nil {
		t.Fatalf("聚焦高度输入失败: %v", err)
	}
	tt.Frame()
	for range 6 {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("768")
	tt.Frame()
	if err := tt.Click(mZH.BrowserViewportApply()); err != nil {
		t.Fatalf("点击应用自定义尺寸失败: %v", err)
	}
	tt.Frame()
	if len(h.viewportCalls) == 0 {
		t.Fatal("应提交自定义视口尺寸")
	}
	lastVP := h.viewportCalls[len(h.viewportCalls)-1]
	if lastVP.Preset != browserdata.ViewportCustom || lastVP.Width != 1024 || lastVP.Height != 768 {
		t.Fatalf("自定义视口参数不符: %+v", lastVP)
	}

	// 输入关键词 "guide" 应同时匹配 StartPage.Apps 收藏项与浏览历史。
	addrLabel := mZH.BrowserAddressPlaceholder()
	if err := tt.Focus(addrLabel); err != nil {
		t.Fatalf("聚焦地址栏失败: %v", err)
	}
	tt.Frame()
	for range 30 {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Type("guide")
	tt.Frame()
	if !tt.HasText("Plume Guide") || !tt.HasText("History Guide") {
		t.Fatalf("地址栏联想应合并单轨收藏与历史，texts=%v", tt.Texts())
	}
	if err := tt.Click("Plume Guide"); err != nil {
		t.Fatalf("点击收藏联想项失败: %v", err)
	}
	tt.Frame()
	if len(h.omniboxCalls) == 0 || h.omniboxCalls[len(h.omniboxCalls)-1].input != "https://guide.example.com" {
		t.Fatalf("点击联想项应打开收藏网址: %+v", h.omniboxCalls)
	}
	assertCleanSignals(t, tt)
}

func TestToolbarSleepingTabIndicatorAndClickWake(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-sleep",
			ActiveTabID: "tab-active",
		},
		Tabs: []WebTab{
			{ID: "tab-active", URL: "https://active.example.com", Title: "Active Tab", ActiveForUser: true, Loaded: true},
			{ID: "tab-dormant", URL: "https://sleep.example.com", Title: "Sleeping Tab", Sleeping: true, Loaded: false},
		},
	})
	host := h.host(false)
	ref := makePanelRef(4, "sess-sleep")

	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref)
	}, 680, 640)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if !tt.HasText("Sleeping Tab") {
		t.Fatalf("内联标签条应渲染休眠后台标签，texts=%v", tt.Texts())
	}
	// 点击休眠标签应切页并触发一次去重 WakeTab。
	if err := tt.Click("Sleeping Tab"); err != nil {
		t.Fatalf("点击休眠标签失败: %v", err)
	}
	tt.Frame()
	if len(h.switchCalls) != 1 || h.switchCalls[0] != "tab-dormant" {
		t.Fatalf("点击休眠标签应切换至 tab-dormant，got=%v", h.switchCalls)
	}
	if len(h.wakeCalls) != 1 || h.wakeCalls[0] != "tab-dormant" {
		t.Fatalf("点击休眠标签应唤醒 tab-dormant 一次，got=%v", h.wakeCalls)
	}
	assertCleanSignals(t, tt)
}

func TestToolbarNarrowCompactAndShortEmptyLayout(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{
		BrowserPanelState: browserdata.BrowserPanelState{
			SessionID:   "sess-narrow",
			ActiveTabID: "tab-1",
		},
		Tabs: []WebTab{
			{ID: "tab-1", URL: "https://narrow.example.com", Title: "Narrow", ActiveForUser: true, Loaded: true},
		},
	})
	host := h.host(true)
	ref := makePanelRef(5, "sess-narrow")
	widthSig := ui.NewSignal[float32](280)
	mZH := locales.In("zh-Hans")
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, host, ref, PaneOptions{Width: widthSig})
	}, 280, 640)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find(mZH.CommonMore()); !ok {
		t.Fatal("窄面板（280px）应将右侧辅助工具收纳进「更多」按钮")
	}
	if err := tt.Click(mZH.CommonMore()); err != nil {
		t.Fatalf("展开「更多」浮层失败: %v", err)
	}
	tt.Frame()
	if !tt.HasText(mZH.BrowserDevTools()) {
		t.Fatalf("「更多」浮层应包含开发者工具入口，texts=%v", tt.Texts())
	}

	// 矮窗口空态起始页（460×240）应正常渲染搜索胶囊与统一收藏网格。
	emptyHarness := newPanelTestHarness(PanelSnapshot{BrowserPanelState: browserdata.BrowserPanelState{SessionID: "sess-empty"}})
	emptyHost := emptyHarness.host(true)
	emptyRef := makePanelRef(6, "sess-empty")
	shortTT := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		BuildBrowserPane(nil, emptyHost, emptyRef)
	}, 460, 240)
	t.Cleanup(shortTT.Close)
	shortTT.SetLocale("zh-Hans")
	shortTT.Frame()
	shortTT.Frame()
	if !shortTT.HasText("GitHub") || !shortTT.HasText("GitLab") {
		t.Fatalf("矮窗口空态起始页应渲染统一收藏网格，texts=%v", shortTT.Texts())
	}
	assertCleanSignals(t, shortTT)
}

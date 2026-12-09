// regression_p8_test.go 覆盖 P8-W3 内置浏览器 MyGo 1.0 保留模式回归验证：
// 地址栏与收藏星标脱离整页 DynamicOn（输入与点星标不重建工具栏/地址栏、不破坏 Tooltip 身份）、
// 声明式 AutoFocus + c.Post 焦点管理、响应式主题与多语言热切换及零 Untracked/StaticEffects/OwnedWrites。
package browser

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/theme"
)

func TestP8BrowserToolbarStarAndOmniboxPreserveFocusAndIdentity(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	if err := p.OpenURLInPanel("sess-ui-1", "https://example.com/app", true); err != nil {
		t.Fatalf("OpenURLInPanel failed: %v", err)
	}

	palLight := theme.Compute(false, theme.AccentBlue, 0.5)
	palLight.Reduced = true
	palDark := theme.Compute(true, theme.AccentBlue, 0.5)
	palDark.Reduced = true
	palSig := ui.NewSignal(palLight)
	mZH := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
			TabID: 1, Kind: domain.PanelKind, SessionID: "sess-ui-1", PanelW: 640, PanelH: 720, Shown: true,
		})
	}, 640, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	addrPtr := p.addrEls["sess-ui-1"]
	if addrPtr == nil || !addrPtr.Valid() {
		t.Fatal("地址栏输入框元素未挂载")
	}
	addrBefore := *addrPtr

	// 1. 聚焦地址栏并输入文本，验证输入框元素身份不变且持续保焦。
	addrPtr.Focus()
	tester.Frame()
	if !addrPtr.Focused() {
		t.Fatal("地址栏应处于聚焦态")
	}
	tester.Type("docs")
	tester.Frame()
	if *p.addrEls["sess-ui-1"] != addrBefore {
		t.Fatal("地址栏输入期间发生重建，元素身份改变")
	}
	if !p.addrEls["sess-ui-1"].Focused() {
		t.Fatal("地址栏输入后丢失焦点")
	}

	// 2. 点击收藏星标按钮添加与取消收藏：工具栏与地址栏严禁重建（元素身份不变），Tooltip/Label 响应式更新。
	if err := tester.Click(mZH.BrowserBookmarkAdd()); err != nil {
		t.Fatalf("点击添加书签星标失败: %v", err)
	}
	tester.Frame()
	if !p.SettingsStore().HasBookmark("https://example.com/app") {
		t.Fatal("点击星标后应成功收藏当前 URL")
	}
	if *p.addrEls["sess-ui-1"] != addrBefore {
		t.Fatal("点击收藏星标触发了工具栏/地址栏整页重建")
	}
	if err := tester.Click(mZH.BrowserBookmarkRemove()); err != nil {
		t.Fatalf("取消书签星标失败（Label/Tooltip 应已响应式更新）: %v", err)
	}
	tester.Frame()
	if p.SettingsStore().HasBookmark("https://example.com/app") {
		t.Fatal("再次点击星标后应移除书签")
	}
	if *p.addrEls["sess-ui-1"] != addrBefore {
		t.Fatal("取消收藏星标触发了工具栏/地址栏整页重建")
	}

	// 3. startNewBlankTab 通过 focusRev + c.Post 异步聚焦已挂载的地址栏，不触发同步构建期 Focus 与整页重建。
	p.startNewBlankTab("sess-ui-1")
	tester.Frame()
	tester.Frame()
	if *p.addrEls["sess-ui-1"] != addrBefore {
		t.Fatal("新建空白标签触发焦点请求不应重建地址栏")
	}
	if !p.addrEls["sess-ui-1"].Focused() {
		t.Fatal("startNewBlankTab 后应通过 c.Post 将焦点落到地址栏")
	}

	// 4. 运行期热切深色主题与英文语言，验证无重建且文案实时更新。
	palSig.Set(palDark)
	tester.SetLocale("en")
	tester.Frame()
	if *p.addrEls["sess-ui-1"] != addrBefore {
		t.Fatal("主题/语言热切不应重建地址栏")
	}
	mEN := locales.In("en")
	if _, ok := tester.Find(mEN.BrowserBookmarkAdd()); !ok {
		t.Fatalf("切至英文后星标按钮无障碍标签应更新为 %q", mEN.BrowserBookmarkAdd())
	}
	assertCleanBrowserSignals(t, tester)
}

func TestP8BrowserEmptyStartViewAutoFocusAndBookmarkChips(t *testing.T) {
	_, p, _ := newTestAppAndPlugin(t)
	p.addrFocused["sess-empty"] = true

	palLight := theme.Compute(false, theme.AccentBlue, 0.5)
	palLight.Reduced = true
	palSig := ui.NewSignal(palLight)
	mZH := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		theme.Bind(palSig)
		p.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
			TabID: 2, Kind: domain.PanelKind, SessionID: "sess-empty", PanelW: 640, PanelH: 720, Shown: true,
		})
	}, 640, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	emptyPtr := p.emptyAddrEls["sess-empty"]
	if emptyPtr == nil || !emptyPtr.Valid() {
		t.Fatal("空页搜索框未挂载")
	}
	emptyBefore := *emptyPtr
	if !emptyPtr.Focused() {
		t.Fatal("空页搜索框应通过声明式 AutoFocus 自动聚焦")
	}

	// 新增书签并递增 bookmarkRev：仅刷新书签快捷芯片，绝不重建空页搜索框或踢焦。
	_, _ = p.SettingsStore().AddBookmark("Plume Docs", "https://plume.example.com")
	p.bumpBookmark()
	tester.Frame()
	if *p.emptyAddrEls["sess-empty"] != emptyBefore {
		t.Fatal("更新书签芯片不应重建空页搜索框")
	}
	if !p.emptyAddrEls["sess-empty"].Focused() {
		t.Fatal("更新书签芯片不应踢掉空页搜索框焦点")
	}
	if !strings.Contains(strings.Join(tester.Texts(), " "), "Plume Docs") {
		t.Fatalf("空页应展示新增书签芯片，texts=%v", tester.Texts())
	}
	assertCleanBrowserSignals(t, tester)
}

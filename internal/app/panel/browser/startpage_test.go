// startpage_test.go 验证 2bA 单轨起始页：
// 单一统一收藏/快捷网址网格（无底部旧书签胶囊条）、宽窄/深浅渲染、引擎切换、
// 零闪烁弹窗保活、拖拽重排零整网重建与单次提交，以及 6 项写盘失败全量 Toast 提示。
package browser

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type spTestRig struct {
	h      *panelTestHarness
	ctrl   *startPageController
	tester *ui.Tester
	opened []string
	palSig *ui.Signal[theme.Palette]
}

func newStartPageTestRig(t *testing.T, dark, reduced bool, w, h float32) *spTestRig {
	t.Helper()
	pal := theme.Compute(dark, theme.AccentBlue, 0.6)
	pal.Reduced = reduced
	palSig := ui.NewSignal(pal)

	harness := newPanelTestHarness(PanelSnapshot{})
	rig := &spTestRig{h: harness, palSig: palSig}
	rig.ctrl = newStartPageController(harness.startPageHost(), func(raw string) {
		rig.opened = append(rig.opened, raw)
	})
	rig.tester = ui.NewTester(func() {
		theme.Bind(palSig)
		rig.ctrl.build(theme.Reader(), ui.Current(), startPageBuildParams{
			PanelKey:   "sp-test",
			InitPanelH: h,
			OnSubmit: func(query string) {
				rig.opened = append(rig.opened, query)
			},
		})
	}, w, h)
	t.Cleanup(rig.tester.Close)
	rig.tester.SetLocale("zh-Hans")
	rig.tester.Frame()
	rig.tester.Frame()
	return rig
}

func TestStartPageUnifiedFavoritesGridAndEngineSwitcher(t *testing.T) {
	m := locales.In("zh-Hans")

	wide := newStartPageTestRig(t, false, true, 960, 640)
	if wide.tester.HasText(m.BrowserEmptyTitle()) {
		t.Fatalf("起始页不应渲染冗余空态大标题，texts=%q", wide.tester.Texts())
	}
	if !wide.tester.HasText("GitHub") || !wide.tester.HasText("GitLab") {
		t.Fatalf("单轨收藏网格应渲染默认预置 GitHub 与 GitLab，texts=%q", wide.tester.Texts())
	}
	if wide.tester.HasText(m.BrowserBookmarksTitle()) {
		t.Fatalf("2bA 单轨起始页绝不可再渲染底部兼容书签栏，texts=%q", wide.tester.Texts())
	}
	if got := wide.ctrl.settings().SearchEngine; got != browserdata.DefaultSearchEngineID {
		t.Fatalf("默认搜索引擎应为 bing，got=%q", got)
	}
	assertCleanSignals(t, wide.tester)

	dark := newStartPageTestRig(t, true, true, 640, 720)
	darkPix := dark.tester.Image().RGBAAt(12, 12)
	if int(darkPix.R)+int(darkPix.G)+int(darkPix.B) > 180 {
		t.Fatalf("深色纯底背景不得透白: rgb=(%d,%d,%d)", darkPix.R, darkPix.G, darkPix.B)
	}
	assertCleanSignals(t, dark.tester)

	// 打开搜索引擎浮层并校验单行对齐。
	if err := wide.tester.Click(m.BrowserStartEngineTitle()); err != nil {
		t.Fatalf("点击引擎切换按钮失败: %v", err)
	}
	wide.tester.Frame()
	wide.tester.Frame()
	bingRect, _ := wide.tester.Find(m.BrowserStartEngineBing())
	addRect, _ := wide.tester.Find(m.BrowserStartEngineAdd())
	if math.Abs(float64(bingRect.Y-addRect.Y)) > 2 {
		t.Fatalf("引擎浮层「添加」项不应异常换行: bing=%+v add=%+v", bingRect, addRect)
	}

	// 切换 Google + 新增自定义引擎（空表单校验不重建弹窗）+ 删除回退 bing。
	if err := wide.tester.Click(m.BrowserStartEngineGoogle()); err != nil {
		t.Fatalf("点击 Google 失败: %v", err)
	}
	wide.tester.Frame()
	if got := wide.ctrl.settings().SearchEngine; got != "google" {
		t.Fatalf("切换 Google 后引擎应为 google，got=%q", got)
	}

	if err := wide.tester.Click(m.BrowserStartEngineTitle()); err != nil {
		t.Fatalf("重新打开引擎浮层失败: %v", err)
	}
	wide.tester.Frame()
	if err := wide.tester.Click(m.BrowserStartEngineAdd()); err != nil {
		t.Fatalf("点击添加引擎失败: %v", err)
	}
	wide.tester.Frame()
	if err := wide.tester.Click(m.CommonSave()); err != nil {
		t.Fatalf("空表单触发校验失败: %v", err)
	}
	wide.tester.Frame()
	if wide.ctrl.engineModalMountCount != 1 {
		t.Fatalf("新增引擎弹窗内报错不得重建，mountCount=%d", wide.ctrl.engineModalMountCount)
	}

	wide.ctrl.engineModal.nameSig.Set("Kagi")
	wide.ctrl.engineModal.urlSig.Set("https://kagi.com/search?q=%s")
	wide.tester.Frame()
	if err := wide.tester.Click(m.CommonSave()); err != nil {
		t.Fatalf("保存自定义引擎失败: %v", err)
	}
	wide.tester.Frame()
	if len(wide.ctrl.settings().CustomSearchEngines) != 1 {
		t.Fatalf("应新增 1 条自定义引擎: %+v", wide.ctrl.settings().CustomSearchEngines)
	}

	if err := wide.tester.Click(m.BrowserStartEngineTitle()); err != nil {
		t.Fatalf("展开引擎浮层准备删除失败: %v", err)
	}
	wide.tester.Frame()
	engRect, ok := wide.tester.Find("Kagi")
	if !ok {
		t.Fatal("浮层应展示 Kagi")
	}
	wide.tester.MoveTo(ui.Point{X: engRect.X + engRect.W/2, Y: engRect.Y + engRect.H/2})
	wide.tester.Frame()
	if err := wide.tester.Click(m.BrowserStartEngineRemoveTip()); err != nil {
		t.Fatalf("删除自定义引擎失败: %v", err)
	}
	wide.tester.Frame()
	if len(wide.ctrl.settings().CustomSearchEngines) != 0 || wide.ctrl.settings().SearchEngine != "bing" {
		t.Fatalf("删除自定义引擎后应回退 bing: %+v", wide.ctrl.settings())
	}
	assertCleanSignals(t, wide.tester)
}

func TestStartPageNoFlickerModalsDragReorderAndBgPopover(t *testing.T) {
	rig := newStartPageTestRig(t, false, false, 640, 720)
	m := locales.In("zh-Hans")

	// 1. 右键空白 -> 添加收藏 -> 连续切换图标模式与色板，弹窗零重建。
	rig.tester.RightClickAt(ui.Point{X: 36, Y: 48})
	rig.tester.Frame()
	if err := rig.tester.Click(m.BrowserStartMenuAddApp()); err != nil {
		t.Fatalf("点击添加应用失败: %v", err)
	}
	rig.tester.Frame()
	rig.ctrl.appModal.urlSig.Set("https://linear.app")
	rig.ctrl.appModal.nameSig.Set("Linear")
	rig.tester.Frame()
	for _, lbl := range []string{m.BrowserStartAppIconText(), "violet", "emerald", m.BrowserStartAppIconUpload(), m.BrowserStartAppIconText()} {
		if err := rig.tester.Click(lbl); err != nil {
			t.Fatalf("切换弹窗控件 %q 失败: %v", lbl, err)
		}
		rig.tester.Frame()
	}
	if rig.ctrl.appModalMountCount != 1 {
		t.Fatalf("应用编辑弹窗连续交互不得重建，mountCount=%d", rig.ctrl.appModalMountCount)
	}
	if err := rig.tester.Click(m.CommonSave()); err != nil {
		t.Fatalf("保存新增应用失败: %v", err)
	}
	rig.tester.Frame()
	if !rig.tester.HasText("Linear") {
		t.Fatalf("保存后网格应显示 Linear，texts=%v", rig.tester.Texts())
	}

	// 2. 长按进入编辑模式 -> 拖拽重排（验证拖拽中零整网重建，且松手才写盘 1 次）-> 删除确认 -> Esc 退出。
	ghRect, ok := rig.tester.Find("GitHub")
	if !ok {
		t.Fatal("未找到 GitHub")
	}
	glRect, ok := rig.tester.Find("GitLab")
	if !ok {
		t.Fatal("未找到 GitLab")
	}
	ghPt := ui.Point{X: ghRect.X + ghRect.W/2, Y: ghRect.Y + ghRect.H/2}
	glPt := ui.Point{X: glRect.X + glRect.W/2, Y: glRect.Y + glRect.H/2}

	rig.tester.PressButton(ghPt, 0, 1)
	rig.tester.Advance(450 * time.Millisecond)
	rig.tester.Frame()
	rig.tester.ReleaseButton(ghPt, 0)
	rig.tester.Frame()
	if !rig.ctrl.editMode() {
		t.Fatal("长按应用后应进入编辑模式")
	}

	sinceDrag := len(rig.tester.Remakes())
	rig.tester.PressButton(ghPt, 0, 1)
	rig.tester.Frame()
	rig.tester.MoveTo(ui.Point{X: (ghPt.X + glPt.X) / 2, Y: ghPt.Y})
	rig.tester.Frame()
	rig.tester.MoveTo(glPt)
	rig.tester.Frame()
	if len(rig.h.reorderCalls) != 0 {
		t.Fatalf("拖拽中不应反复写盘，got=%+v", rig.h.reorderCalls)
	}
	for _, rm := range rig.tester.Remakes()[sinceDrag:] {
		if rm.Remade() && strings.Contains(rm.At, "startpage_grid.go") && rm.Made > 1 {
			t.Fatalf("拖拽重排期间严禁触发 startpage_grid 整网重建: %+v", rm)
		}
	}
	rig.tester.ReleaseButton(glPt, 0)
	rig.tester.Frame()
	if len(rig.h.reorderCalls) != 1 {
		t.Fatalf("松手时应一次性落盘 ReorderApps，got=%+v", rig.h.reorderCalls)
	}
	if apps := rig.ctrl.settings().StartPage.Apps; len(apps) < 2 || apps[0].ID != "preset-gitlab" {
		t.Fatalf("拖拽后 GitLab 应排首位: %+v", apps)
	}

	delLabel := m.BrowserStartMenuDeleteApp() + " Linear"
	if err := rig.tester.Click(delLabel); err != nil {
		t.Fatalf("点击 Linear 删除角标失败: %v", err)
	}
	rig.tester.Frame()
	if err := rig.tester.Click(m.CommonDelete()); err != nil {
		t.Fatalf("确认删除 Linear 失败: %v", err)
	}
	rig.tester.Frame()
	if rig.tester.HasText("Linear") {
		t.Fatal("删除后 Linear 应已移除")
	}
	rig.tester.Key(0, ui.KeyEscape)
	rig.tester.Frame()
	if rig.ctrl.editMode() {
		t.Fatal("按 Esc 应退出编辑模式")
	}

	// 3. 背景面板连续 5 次切换背景与模糊度，mountCount 恒为 1。
	if err := rig.tester.Click(m.BrowserStartBgTitle()); err != nil {
		t.Fatalf("打开背景面板失败: %v", err)
	}
	rig.tester.Frame()
	rig.tester.Frame()
	for _, lbl := range []string{m.BrowserStartBgMist(), m.BrowserStartBgAurora(), m.BrowserStartBgDawn(), m.BrowserStartBgForest(), m.BrowserStartBgBlurToggle()} {
		if err := rig.tester.Click(lbl); err != nil {
			t.Fatalf("切换背景选项 %q 失败: %v", lbl, err)
		}
		rig.tester.Frame()
	}
	if rig.ctrl.bgPanelMountCount != 1 {
		t.Fatalf("背景浮层连续切换不得重建，mountCount=%d", rig.ctrl.bgPanelMountCount)
	}
	if err := rig.tester.Click(m.BrowserStartBgUpload()); err != nil {
		t.Fatalf("上传自定义背景失败: %v", err)
	}
	rig.tester.Frame()
	if rig.ctrl.settings().StartPage.Background.Mode != browserdata.StartPageBgModeCustom {
		t.Fatalf("上传后应切入 custom 背景模式: %+v", rig.ctrl.settings().StartPage.Background)
	}
	if err := rig.tester.Click(m.BrowserStartBgReset()); err != nil {
		t.Fatalf("重置背景失败: %v", err)
	}
	rig.tester.Frame()
	if rig.ctrl.settings().StartPage.Background.Mode != browserdata.StartPageBgModeNone {
		t.Fatalf("重置后应回到 none 背景模式: %+v", rig.ctrl.settings().StartPage.Background)
	}
	assertCleanSignals(t, rig.tester)
}

func TestStartPagePersistenceErrorsNotifyToast(t *testing.T) {
	h := newPanelTestHarness(PanelSnapshot{})
	boom := errors.New("disk full")
	h.deleteAppErr = boom
	h.reorderAppsErr = boom
	h.toggleFavErr = boom
	h.updateBgErr = boom
	h.resetBgErr = boom
	h.setEngineErr = boom
	h.removeEngineErr = boom

	ctrl := newStartPageController(h.startPageHost(), nil)

	blurOn := true
	cases := []struct {
		name string
		fn   func() error
	}{
		{"deleteApp", func() error { return ctrl.deleteApp("preset-github") }},
		{"reorderApps", func() error { return ctrl.reorderApps("preset-github", "preset-gitlab") }},
		{"toggleFavorite", func() error { _, err := ctrl.toggleFavorite("Docs", "https://docs.example.com"); return err }},
		{"updateBackground", func() error {
			return ctrl.updateBackground(browserdata.StartPageBgModePreset, browserdata.StartPageBgPresetMist, "", &blurOn, 2)
		}},
		{"resetBackground", func() error { return ctrl.resetBackground() }},
		{"setSearchEngine", func() error { return ctrl.setSearchEngine("google") }},
		{"removeSearchEngine", func() error { return ctrl.removeSearchEngine("custom-1") }},
	}

	for i, tc := range cases {
		err := tc.fn()
		if !errors.Is(err, boom) {
			t.Fatalf("%s 应回传原始 error，got=%v", tc.name, err)
		}
		if len(h.toasts) != i+1 {
			t.Fatalf("%s 失败后应触发错误 Toast，toasts=%+v", tc.name, h.toasts)
		}
		last := h.toasts[len(h.toasts)-1]
		if !last.isErr || !strings.Contains(last.text, "disk full") {
			t.Fatalf("%s Toast 应标记 isErr 并包含原因: %+v", tc.name, last)
		}
	}
}

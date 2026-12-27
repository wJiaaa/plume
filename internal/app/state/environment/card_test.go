package environment

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func testMessages() locales.Messages {
	return locales.In("zh-Hans")
}

func makeTestBitmap(c color.RGBA) *ui.Bitmap {
	src := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			src.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(src)
}

func hasPixelCloseTo(img image.Image, rect ui.Rect, want s.Color, tol int) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(rect.X))))
	y0 := max(b.Min.Y, int(math.Floor(float64(rect.Y))))
	x1 := min(b.Max.X, int(math.Ceil(float64(rect.X+rect.W))))
	y1 := min(b.Max.Y, int(math.Ceil(float64(rect.Y+rect.H))))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r16, g16, b16, _ := img.At(x, y).RGBA()
			dr := absInt(int(r16>>8) - int(want.R))
			dg := absInt(int(g16>>8) - int(want.G))
			db := absInt(int(b16>>8) - int(want.B))
			if dr <= tol && dg <= tol && db <= tol {
				return true
			}
		}
	}
	return false
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func assertCleanTester(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestBuildToggleAttentionDotAndClickToggle(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: false}, nil)
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-1",
			CWD:       "/repo/demo",
			Reduced:   true,
			Prefs:     prefsSig.Get,
			OnSavePrefs: func(next Prefs) {
				prefsSig.Set(next)
			},
		},
	}
	extra := []SectionSnapshot{
		{ID: SectionReferences, Place: PlaceOutput, Order: 90, Label: "引用", HasContent: true, Attention: "2 个新引用"},
		{ID: "bg/watch", Place: PlaceBackground, Order: 10, Label: "监控", HasContent: true, Attention: "等待构建"},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Key("bar").Style(s.Padding(12)).Children(func() {
			BuildToggle(m, st, host, extra)
		})
	}, 400, 120)
	tester.Frame()

	wantLabel := m.EnvToggleLabel() + " · 等待构建 · 2 个新引用"
	btnRect, ok := tester.Find(wantLabel)
	if !ok {
		t.Fatalf("收起态应拼接未隐藏分区提醒文案 %q，实际节点=%q", wantLabel, tester.Texts())
	}
	dotArea := ui.Rect{X: btnRect.X + btnRect.W - 11, Y: btnRect.Y, W: 11, H: 12}
	if !hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("收起态存在提醒时图标右上角应渲染强调色圆点")
	}

	// 隐藏其中一个提醒分区：标签同步剔除该提醒，圆点仍亮。
	prefsSig.Set(prefsSig.Peek().ToggleHidden("bg/watch"))
	tester.Frame()
	wantOne := m.EnvToggleLabel() + " · 2 个新引用"
	if _, ok := tester.Find(wantOne); !ok {
		t.Fatalf("隐藏 bg/watch 后标签应为 %q", wantOne)
	}
	if !hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("仍有可见提醒分区时圆点应保持点亮")
	}

	// 隐藏全部提醒分区：标签还原为基础名称且圆点熄灭。
	prefsSig.Set(prefsSig.Peek().ToggleHidden(SectionReferences))
	tester.Frame()
	if _, ok := tester.Find(m.EnvToggleLabel()); !ok {
		t.Fatalf("全部提醒隐藏后应恢复基础标签 %q", m.EnvToggleLabel())
	}
	if hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("隐藏全部提醒分区后强调色圆点应熄灭")
	}

	// 恢复提醒后点击开关打开卡片：打开态不亮圆点；再次点击收起并关闭子菜单。
	prefsSig.Set(Prefs{Open: false})
	st.OpenInMenu = true
	st.Touch()
	tester.Frame()
	if err := tester.Click(wantLabel); err != nil {
		t.Fatalf("点击环境开关失败: %v", err)
	}
	if !prefsSig.Peek().Open {
		t.Fatalf("点击环境开关应将 Prefs.Open 切换为 true")
	}
	tester.Frame()
	if hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("卡片展开态不应继续显示收起提醒圆点")
	}
	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("再次点击环境开关收起失败: %v", err)
	}
	if prefsSig.Peek().Open {
		t.Fatalf("再次点击环境开关应将 Prefs.Open 切换为 false")
	}
	if st.HasOpenMenu() {
		t.Fatalf("收起卡片时应同步关闭全部子菜单")
	}
	assertCleanTester(t, tester)
}

func TestOpenInSplitRowAndMenuPersistence(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	selectedSig := ui.NewSignal("zed")
	var openedTarget, openedCWD, savedTarget string
	zedBmp := makeTestBitmap(color.RGBA{R: 40, G: 130, B: 230, A: 255})

	hostBase := Host{
		ContextHost: ContextHost{
			SessionID:   "sess-openin",
			CWD:         "/work/plume",
			Reduced:     true,
			Prefs:       prefsSig.Get,
			OnSavePrefs: func(next Prefs) { prefsSig.Set(next) },
		},
		OpenTargetHost: OpenTargetHost{
			OpenTargets: []OpenTarget{
				{ID: "zed", Label: "Zed", Icon: zedBmp},
				{ID: "vscode", Label: "VS Code"},
				{ID: "reveal", Label: "在访达中显示"},
			},
			OnOpenProject: func(targetID, cwd string) {
				openedTarget = targetID
				openedCWD = cwd
			},
			OnSelectOpenTarget: func(targetID string) {
				savedTarget = targetID
				selectedSig.Set(targetID)
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.DynamicOn(selectedSig.Get, func(selID string) {
			host := hostBase
			host.SelectedOpenID = selID
			sections := BuildSections(m, st, host)
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				BuildCard(m, st, host, 800, sections)
			})
			ui.Overlay(func() {})
			BuildOverlays(m, st, host, sections)
		})
	}, 800, 560)
	tester.Frame()

	zedTitle := m.EnvOpenInApp("Zed")
	if !tester.HasText(zedTitle) {
		t.Fatalf("应展示 %q，实际文本=%q", zedTitle, tester.Texts())
	}
	if err := tester.Click(zedTitle); err != nil {
		t.Fatalf("点击主按钮失败: %v", err)
	}
	if openedTarget != "zed" || openedCWD != "/work/plume" {
		t.Fatalf("左击主按钮回调异常: target=%q cwd=%q", openedTarget, openedCWD)
	}

	rowRect, ok := tester.Find(zedTitle)
	if !ok {
		t.Fatalf("找不到打开方式主按钮")
	}
	tester.ClickAt(ui.Point{X: rowRect.X + rowRect.W + 16, Y: rowRect.Y + rowRect.H/2})
	tester.Frame()
	if !st.OpenInMenu {
		t.Fatalf("点击右侧下拉箭头应打开 OpenInMenu")
	}
	if !tester.HasText("VS Code") || !tester.HasText("在访达中显示") {
		t.Fatalf("打开方式菜单应列出全部目标，实际=%q", tester.Texts())
	}
	if err := tester.Click("在访达中显示"); err != nil {
		t.Fatalf("点击菜单目标「在访达中显示」失败: %v", err)
	}
	tester.Frame()
	if st.OpenInMenu {
		t.Fatalf("选择目标后应关闭 OpenInMenu")
	}
	if savedTarget != "reveal" || openedTarget != "reveal" {
		t.Fatalf("选择 reveal 后应同步持久化并立即打开: saved=%q opened=%q", savedTarget, openedTarget)
	}
	if !tester.HasText("在访达中显示") || tester.HasText(m.EnvOpenInApp("在访达中显示")) {
		t.Fatalf("reveal 目标文案异常，实际=%q", tester.Texts())
	}
	assertCleanTester(t, tester)
}

func TestCardRightClickSectionsMenuAndEmptyRecovery(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	host := Host{
		ContextHost: ContextHost{
			SessionID:   "sess-menu",
			CWD:         "/work/plume",
			Reduced:     true,
			Prefs:       prefsSig.Get,
			OnSavePrefs: func(next Prefs) { prefsSig.Set(next) },
		},
		OpenTargetHost: OpenTargetHost{
			OpenTargets: []OpenTarget{
				{ID: "zed", Label: "Zed"},
				{ID: "reveal", Label: "在访达中显示"},
			},
			SelectedOpenID: "zed",
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		sections := BuildSections(m, st, host)
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 800, sections)
		})
		ui.Overlay(func() {})
		BuildOverlays(m, st, host, sections)
	}, 800, 560)
	tester.Frame()

	openRect, ok := tester.Find(m.EnvOpenInApp("Zed"))
	if !ok {
		t.Fatalf("找不到 openIn 按钮")
	}
	tester.RightClickAt(ui.Point{X: openRect.X + openRect.W/2, Y: openRect.Y + openRect.H/2})
	tester.Frame()
	if !st.SectionsMenu || !st.UsePointAnchor {
		t.Fatalf("右键卡片应打开坐标锚定的显隐菜单: open=%v pointAnchor=%v", st.SectionsMenu, st.UsePointAnchor)
	}
	popRect, ok := tester.Find(m.EnvSectionsTitle())
	if !ok {
		t.Fatalf("显隐菜单应展示标题 %q，实际=%q", m.EnvSectionsTitle(), tester.Texts())
	}
	tester.ClickAt(ui.Point{X: popRect.X + popRect.W/2, Y: popRect.Y + 40})
	tester.Frame()
	if !prefsSig.Peek().IsHidden(SectionOpenIn) {
		t.Fatalf("点击后应将 openIn 写入 Prefs.Hidden（popRect=%+v, open=%v）", popRect, st.SectionsMenu)
	}
	if !st.SectionsMenu {
		t.Fatalf("勾选菜单项后应保持显隐菜单打开")
	}
	if !tester.HasText(m.EnvChooseSections()) {
		t.Fatalf("全部内容隐藏后卡片应露出空态按钮 %q，实际=%q", m.EnvChooseSections(), tester.Texts())
	}

	st.CloseMenus()
	tester.Frame()
	if err := tester.Click(m.EnvChooseSections()); err != nil {
		t.Fatalf("点击空态按钮失败: %v", err)
	}
	tester.Frame()
	if !st.SectionsMenu || st.UsePointAnchor {
		t.Fatalf("点击空态按钮应以锚点模式打开菜单: open=%v pointAnchor=%v", st.SectionsMenu, st.UsePointAnchor)
	}
	popRect, ok = tester.Find(m.EnvSectionsTitle())
	if !ok {
		t.Fatalf("从空态打开的显隐菜单应展示标题 %q", m.EnvSectionsTitle())
	}
	tester.ClickAt(ui.Point{X: popRect.X + popRect.W/2, Y: popRect.Y + 40})
	tester.Frame()
	if prefsSig.Peek().IsHidden(SectionOpenIn) {
		t.Fatalf("再次点击应取消隐藏 openIn")
	}
	if !st.SectionsMenu {
		t.Fatalf("从空态恢复分区后显隐菜单仍应保持打开")
	}
	if !tester.HasText(m.EnvOpenInApp("Zed")) {
		t.Fatalf("恢复后卡片应重新展示 openIn，实际=%q", tester.Texts())
	}
	assertCleanTester(t, tester)
}

func TestCardGroupCollapseRunningDotAndExitMotion(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-group",
			CWD:       "/work/plume",
			Reduced:   false,
			Prefs:     prefsSig.Get,
			OnSavePrefs: func(next Prefs) {
				prefsSig.Set(next)
			},
		},
	}

	customSections := []SectionSnapshot{
		{
			ID:         "bg/tasks",
			Place:      PlaceBackground,
			Order:      10,
			Label:      "后台任务",
			ShowCount:  false,
			ItemCount:  3,
			HasContent: true,
			Running:    true,
			Render: func() {
				ui.Text("任务项 A").Style(s.FontSize(theme.FontSmall), s.TextColor(p.Ink))
			},
		},
		{
			ID:         SectionReferences,
			Place:      PlaceOutput,
			Order:      90,
			Label:      "引用",
			ShowCount:  true,
			ItemCount:  2,
			HasContent: true,
			Render: func() {
				ui.Text("README.md").Style(s.FontSize(theme.FontSmall), s.TextColor(p.Ink))
			},
		},
	}

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 800, customSections)
		})
	}, 800, 560)

	// 播完 150ms 入场动效，进入稳态。
	tester.Frame()
	for range 12 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}

	if !tester.HasText("任务项 A") || !tester.HasText("README.md") {
		t.Fatalf("展开态应显示两个分组内容，实际=%q", tester.Texts())
	}
	if tester.HasText("3") {
		t.Fatalf("ShowCount=false 的展开分组不应显示计数 3，实际=%q", tester.Texts())
	}
	if !tester.HasText("2") {
		t.Fatalf("ShowCount=true 的分组应显示计数 2，实际=%q", tester.Texts())
	}

	refBefore, ok := tester.Find("引用")
	if !ok {
		t.Fatalf("展开态找不到兄弟分组「引用」")
	}
	if err := tester.Click("后台任务"); err != nil {
		t.Fatalf("点击分组标题折叠失败: %v", err)
	}
	tester.Advance(55 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("任务项 A") {
		t.Fatalf("收起 55ms 途中分组内容不应被瞬间裁没")
	}
	refMid, ok := tester.Find("引用")
	if !ok {
		t.Fatalf("收起途中找不到兄弟分组「引用」")
	}
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	refClosed, ok := tester.Find("引用")
	if !ok {
		t.Fatalf("收起落定后找不到兄弟分组「引用」")
	}
	if !(refMid.Y < refBefore.Y-1 && refMid.Y > refClosed.Y+1) {
		t.Fatalf("收起 55ms 时兄弟分组应位于平滑上移中段：before=%.1f mid=%.1f closed=%.1f", refBefore.Y, refMid.Y, refClosed.Y)
	}
	if !prefsSig.Peek().IsCollapsed("bg/tasks") {
		t.Fatalf("点击标题应将 bg/tasks 加入 Prefs.Collapsed")
	}
	if tester.HasText("任务项 A") {
		t.Fatalf("收起后分组内容行应隐藏")
	}
	if !tester.HasText("3") {
		t.Fatalf("收起态即使 ShowCount=false 也应露出计数 3，实际=%q", tester.Texts())
	}
	hdrRect, ok := tester.Find("后台任务")
	if !ok {
		t.Fatalf("找不到收起后的「后台任务」标题")
	}
	if !hasPixelCloseTo(tester.Image(), hdrRect, p.Ok, 24) {
		t.Fatalf("收起态含运行行时标题行应渲染 6px 绿色运行圆点")
	}

	// 关闭卡片：先播放 120ms 退场动效，结束后卸载卡片内容。
	nextPrefs := prefsSig.Peek()
	nextPrefs.Open = false
	prefsSig.Set(nextPrefs)
	tester.Frame()
	for range 12 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	if tester.HasText("后台任务") || tester.HasText("README.md") {
		t.Fatalf("退场动效结束后卡片应完全卸载，实际=%q", tester.Texts())
	}
	assertCleanTester(t, tester)
}

func TestOpenInEmptyCWDCatalogAndBodyScrollOverflow(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	emptyHost := Host{
		ContextHost: ContextHost{
			SessionID: "sess-empty-cwd",
			CWD:       "",
			Reduced:   true,
			Prefs:     func() Prefs { return Prefs{Open: true} },
		},
	}
	var snap SectionSnapshot
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		snap = BuildOpenInSection(m, st, emptyHost)
		tallSections := []SectionSnapshot{
			snap,
			{
				ID:         SectionReferences,
				Place:      PlaceOutput,
				Order:      90,
				Label:      "引用",
				ShowCount:  true,
				ItemCount:  20,
				HasContent: true,
				Render: func() {
					for i := 0; i < 20; i++ {
						ui.Box().Style(s.Width(s.Fill), s.Height(28)).Children(func() {
							ui.Text("长条目").Style(s.FontSize(theme.FontSmall), s.TextColor(p.Ink))
						})
					}
				},
			},
		}
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, emptyHost, 600, tallSections)
		})
	}, 600, 260)
	tester.Frame()

	if snap.HasContent {
		t.Fatalf("CWD 为空时 openIn 的 HasContent 应为 false")
	}
	if snap.ID != SectionOpenIn || snap.Place != PlaceHead || snap.Order != 0 || snap.Label != m.EnvSectionOpenIn() {
		t.Fatalf("CWD 为空时应保留完整分区元数据供右键目录可见: %+v", snap)
	}
	if st.EnsureBodyScroll().MaxY() <= 0 {
		t.Fatalf("超长 body 分区应在 260px 高舞台内触发自滚动（MaxY>0），实际 MaxY=%v", st.EnsureBodyScroll().MaxY())
	}
}

func TestResponsiveCardModeOverlayDismissAndSyncStageWidth(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-responsive",
			CWD:       "/work/plume",
			Reduced:   true,
			Mode:      ModeOverlay,
			Prefs:     prefsSig.Get,
			OnSavePrefs: func(next Prefs) {
				prefsSig.Set(next)
			},
		},
	}
	sections := []SectionSnapshot{
		{
			ID:         SectionReferences,
			Place:      PlaceOutput,
			Order:      90,
			Label:      "引用",
			HasContent: true,
			Render: func() {
				ui.Text("card-item").Style(s.FontSize(theme.FontSmall), s.TextColor(p.Ink))
			},
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("bar").Style(s.Height(40), s.Width(s.Fill), s.Padding(6, 12)).Children(func() {
				ui.Box().Key("outside-area").Style(s.Width(120), s.Height(28))
				ui.Spacer()
				BuildToggle(m, st, host, sections)
			})
			ui.Box().Key("stage").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				BuildCard(m, st, host, 800, sections)
			})
		})
	}, 800, 400)

	tester.Frame()
	if tester.HasText("card-item") {
		t.Fatalf("窄屏 ModeOverlay 初始 OverlayOpen=false 时不应显示卡片")
	}

	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	if !st.OverlayOpen || !tester.HasText("card-item") {
		t.Fatalf("窄屏点击开关后应打开悬浮卡片")
	}

	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("再次点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	if st.OverlayOpen || tester.HasText("card-item") {
		t.Fatalf("再次点击顶栏开关应直接关闭悬浮卡片")
	}

	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("第三次点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	tester.ClickAt(ui.Point{X: 40, Y: 200})
	tester.Frame()
	if st.OverlayOpen || tester.HasText("card-item") {
		t.Fatalf("点击卡片外部应自动关闭悬浮卡片")
	}
	if !prefsSig.Peek().Open {
		t.Fatalf("窄屏悬浮开关与外部关闭不得污染宽屏偏好 Prefs.Open")
	}

	st.SyncStageWidth(1120)
	st.OverlayOpen = true
	st.OpenInMenu = true
	if canDock := st.SyncStageWidth(920); canDock {
		t.Fatalf("920px 不应满足 CanDock")
	}
	if st.OverlayOpen || st.OpenInMenu {
		t.Fatalf("从宽屏跌破阈值到窄屏时应清理 OverlayOpen 与子菜单")
	}
	assertCleanTester(t, tester)
}

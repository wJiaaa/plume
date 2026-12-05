package environment

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"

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

func hasPixelCloseTo(img image.Image, rect ui.Rect, want ui.Color, tol int) bool {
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

func TestBuildToggleAttentionDotAndClickToggle(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefs := Prefs{Open: false}
	host := Host{
		SessionID: "sess-1",
		CWD:       "/repo/demo",
		Reduced:   true,
		Prefs:     prefs,
		OnSavePrefs: func(next Prefs) {
			prefs = next
		},
	}
	extra := []SectionSnapshot{
		{ID: SectionReferences, Place: PlaceOutput, Order: 90, Label: "引用", HasContent: true, Attention: "2 个新引用"},
		{ID: "bg/watch", Place: PlaceBackground, Order: 10, Label: "监控", HasContent: true, Attention: "等待构建"},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		c.Root().Background(p.Shell)
		ui.Row(c.Key("bar")).Padding(12).Children(func() {
			BuildToggle(c, p, m, st, host, extra)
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
	prefs = prefs.ToggleHidden("bg/watch")
	tester.Frame()
	wantOne := m.EnvToggleLabel() + " · 2 个新引用"
	if _, ok := tester.Find(wantOne); !ok {
		t.Fatalf("隐藏 bg/watch 后标签应为 %q", wantOne)
	}
	if !hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("仍有可见提醒分区时圆点应保持点亮")
	}

	// 隐藏全部提醒分区：标签还原为基础名称且圆点熄灭。
	prefs = prefs.ToggleHidden(SectionReferences)
	tester.Frame()
	if _, ok := tester.Find(m.EnvToggleLabel()); !ok {
		t.Fatalf("全部提醒隐藏后应恢复基础标签 %q", m.EnvToggleLabel())
	}
	if hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("隐藏全部提醒分区后强调色圆点应熄灭")
	}

	// 恢复提醒后点击开关打开卡片：打开态不亮圆点；再次点击收起并关闭子菜单。
	prefs = Prefs{Open: false}
	st.OpenInMenu = true
	tester.Frame()
	if err := tester.Click(wantLabel); err != nil {
		t.Fatalf("点击环境开关失败: %v", err)
	}
	if !prefs.Open {
		t.Fatalf("点击环境开关应将 Prefs.Open 切换为 true")
	}
	tester.Frame()
	if hasPixelCloseTo(tester.Image(), dotArea, p.Accent, 24) {
		t.Fatalf("卡片展开态不应继续显示收起提醒圆点")
	}
	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("再次点击环境开关收起失败: %v", err)
	}
	if prefs.Open {
		t.Fatalf("再次点击环境开关应将 Prefs.Open 切换为 false")
	}
	if st.HasOpenMenu() {
		t.Fatalf("收起卡片时应同步关闭全部子菜单")
	}
}

func TestOpenInSplitRowAndMenuPersistence(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefs := Prefs{Open: true}
	selectedID := "zed"
	var openedTarget, openedCWD, savedTarget string
	zedBmp := makeTestBitmap(color.RGBA{R: 40, G: 130, B: 230, A: 255})

	host := Host{
		SessionID: "sess-openin",
		CWD:       "/work/plume",
		Reduced:   true,
		OpenTargets: []OpenTarget{
			{ID: "zed", Label: "Zed", Icon: zedBmp},
			{ID: "vscode", Label: "VS Code"},
			{ID: "reveal", Label: "在访达中显示"},
		},
		OnSavePrefs: func(next Prefs) { prefs = next },
		OnOpenProject: func(targetID, cwd string) {
			openedTarget = targetID
			openedCWD = cwd
		},
		OnSelectOpenTarget: func(targetID string) {
			savedTarget = targetID
			selectedID = targetID
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		host.SelectedOpenID = selectedID
		c.Root().Background(p.Shell)
		sections := BuildSections(c, p, m, st, host)
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, host, 800, sections)
		})
		ui.Overlay(c, func() {})
		BuildOverlays(c, p, m, st, host, sections)
	}, 800, 560)
	tester.Frame()

	// 左半主按钮显示「在 Zed 中打开」，左击触发 OnOpenProject。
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

	// 右半下拉按钮打开目标菜单，点击「在访达中显示」切换并持久化。
	rowRect, ok := tester.Find(zedTitle)
	if !ok {
		t.Fatalf("找不到打开方式主按钮")
	}
	// 下拉按钮紧靠主按钮右侧 32px 宽。
	tester.ClickAt(rowRect.X+rowRect.W+16, rowRect.Y+rowRect.H/2)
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
	// reveal 标题直接展示原句，不套「在 … 中打开」。
	if !tester.HasText("在访达中显示") || tester.HasText(m.EnvOpenInApp("在访达中显示")) {
		t.Fatalf("reveal 目标文案异常，实际=%q", tester.Texts())
	}
}

func TestCardRightClickSectionsMenuAndEmptyRecovery(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefs := Prefs{Open: true}
	host := Host{
		SessionID: "sess-menu",
		CWD:       "/work/plume",
		Reduced:   true,
		OpenTargets: []OpenTarget{
			{ID: "zed", Label: "Zed"},
			{ID: "reveal", Label: "在访达中显示"},
		},
		SelectedOpenID: "zed",
		OnSavePrefs:    func(next Prefs) { prefs = next },
	}

	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		c.Root().Background(p.Shell)
		sections := BuildSections(c, p, m, st, host)
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, host, 800, sections)
		})
		ui.Overlay(c, func() {})
		BuildOverlays(c, p, m, st, host, sections)
	}, 800, 560)
	tester.Frame()

	// 直接在卡片内部子按钮（openIn）上右键，验证 ObserveInput 稳定弹出显隐菜单。
	openRect, ok := tester.Find(m.EnvOpenInApp("Zed"))
	if !ok {
		t.Fatalf("找不到 openIn 按钮")
	}
	tester.RightClickAt(openRect.X+openRect.W/2, openRect.Y+openRect.H/2)
	tester.Frame()
	if !st.SectionsMenu || !st.UsePointAnchor {
		t.Fatalf("右键卡片应打开坐标锚定的显隐菜单: open=%v pointAnchor=%v", st.SectionsMenu, st.UsePointAnchor)
	}
	// 勾选隐藏「打开方式」：Popover 卡片以「显示哪些内容」命名，首项「打开方式」位于标题下方首个 28px 菜单行内。
	popRect, ok := tester.Find(m.EnvSectionsTitle())
	if !ok {
		t.Fatalf("显隐菜单应展示标题 %q，实际=%q", m.EnvSectionsTitle(), tester.Texts())
	}
	tester.ClickAt(popRect.X+popRect.W/2, popRect.Y+40)
	tester.Frame()
	if !prefs.IsHidden(SectionOpenIn) {
		t.Fatalf("点击后应将 openIn 写入 Prefs.Hidden（popRect=%+v, open=%v）", popRect, st.SectionsMenu)
	}
	if !st.SectionsMenu {
		t.Fatalf("勾选菜单项后应保持显隐菜单打开")
	}
	if !tester.HasText(m.EnvChooseSections()) {
		t.Fatalf("全部内容隐藏后卡片应露出空态按钮 %q，实际=%q", m.EnvChooseSections(), tester.Texts())
	}

	// 关闭菜单后，通过空态「选择显示的内容」按钮重新唤起并恢复「打开方式」。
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
	tester.ClickAt(popRect.X+popRect.W/2, popRect.Y+40)
	tester.Frame()
	if prefs.IsHidden(SectionOpenIn) {
		t.Fatalf("再次点击应取消隐藏 openIn")
	}
	if !st.SectionsMenu {
		t.Fatalf("从空态恢复分区后显隐菜单仍应保持打开")
	}
	if !tester.HasText(m.EnvOpenInApp("Zed")) {
		t.Fatalf("恢复后卡片应重新展示 openIn，实际=%q", tester.Texts())
	}
}

func TestCardGroupCollapseRunningDotAndExitMotion(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)

	st := &State{}
	prefs := Prefs{Open: true}
	host := Host{
		SessionID: "sess-group",
		CWD:       "/work/plume",
		Reduced:   false,
		OnSavePrefs: func(next Prefs) {
			prefs = next
		},
	}

	buildCustomSections := func() []SectionSnapshot {
		return []SectionSnapshot{
			{
				ID:         "bg/tasks",
				Place:      PlaceBackground,
				Order:      10,
				Label:      "后台任务",
				ShowCount:  false,
				ItemCount:  3,
				HasContent: true,
				Running:    true,
				Render: func(c *ui.Context, p theme.Palette) {
					ui.Text(c, "任务项 A").FontSize(theme.FontSmall).TextColor(p.Ink)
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
				Render: func(c *ui.Context, p theme.Palette) {
					ui.Text(c, "README.md").FontSize(theme.FontSmall).TextColor(p.Ink)
				},
			},
		}
	}

	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		c.Root().Background(p.Shell)
		sections := buildCustomSections()
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, host, 800, sections)
		})
	}, 800, 560)

	// 播完 150ms 入场动效，进入稳态。
	tester.Frame()
	for range 12 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}

	// 展开态：ShowCount=false 的「后台任务」不显示数字 3；ShowCount=true 的「引用」显示数字 2。
	if !tester.HasText("任务项 A") || !tester.HasText("README.md") {
		t.Fatalf("展开态应显示两个分组内容，实际=%q", tester.Texts())
	}
	if tester.HasText("3") {
		t.Fatalf("ShowCount=false 的展开分组不应显示计数 3，实际=%q", tester.Texts())
	}
	if !tester.HasText("2") {
		t.Fatalf("ShowCount=true 的分组应显示计数 2，实际=%q", tester.Texts())
	}

	// 点击「后台任务」标题折叠：中段平滑收缩（兄弟分组逐步上移且内容尚未卸载），300ms 落定后卸载内容、强制露出计数 3 并渲染 6px p.Ok 绿点。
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
	if !prefs.IsCollapsed("bg/tasks") {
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
	prefs.Open = false
	tester.Frame()
	for range 12 {
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	if tester.HasText("后台任务") || tester.HasText("README.md") {
		t.Fatalf("退场动效结束后卡片应完全卸载，实际=%q", tester.Texts())
	}
}

func TestOpenInEmptyCWDCatalogAndBodyScrollOverflow(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	emptyHost := Host{
		SessionID: "sess-empty-cwd",
		CWD:       "",
		Reduced:   true,
		Prefs:     Prefs{Open: true},
	}
	var snap SectionSnapshot
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		snap = BuildOpenInSection(c, p, m, st, emptyHost)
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
				Render: func(c *ui.Context, p theme.Palette) {
					for i := 0; i < 20; i++ {
						ui.Box(c).FillWidth().Height(28).Children(func() {
							ui.Text(c, "长条目").FontSize(theme.FontSmall).TextColor(p.Ink)
						})
					}
				},
			},
		}
		ui.Box(c.Key("stage")).Fill().Children(func() {
			BuildCard(c, p, m, st, emptyHost, 600, tallSections)
		})
	}, 600, 260)
	tester.Frame()

	if snap.HasContent {
		t.Fatalf("CWD 为空时 openIn 的 HasContent 应为 false")
	}
	if snap.ID != SectionOpenIn || snap.Place != PlaceHead || snap.Order != 0 || snap.Label != m.EnvSectionOpenIn() {
		t.Fatalf("CWD 为空时应保留完整分区元数据供右键目录可见: %+v", snap)
	}
	if st.BodyScroll.MaxY <= 0 {
		t.Fatalf("超长 body 分区应在 260px 高舞台内触发自滚动（MaxY>0），实际 MaxY=%v", st.BodyScroll.MaxY)
	}
}

func TestResponsiveCardModeOverlayDismissAndSyncStageWidth(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{}
	prefs := Prefs{Open: true}
	mode := ModeOverlay
	host := Host{
		SessionID: "sess-responsive",
		CWD:       "/work/plume",
		Reduced:   true,
		Prefs:     prefs,
		OnSavePrefs: func(next Prefs) {
			prefs = next
		},
	}
	sections := []SectionSnapshot{
		{
			ID:         SectionReferences,
			Place:      PlaceOutput,
			Order:      90,
			Label:      "引用",
			HasContent: true,
			Render: func(c *ui.Context, p theme.Palette) {
				ui.Text(c, "card-item").FontSize(theme.FontSmall).TextColor(p.Ink)
			},
		},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		host.Prefs = prefs
		host.Mode = mode
		c.Root().Background(p.Shell)
		ui.Column(c.Key("root")).Fill().Children(func() {
			ui.Row(c.Key("bar")).Height(40).FillWidth().Padding(6, 12).Children(func() {
				ui.Box(c.Key("outside-area")).Size(120, 28)
				ui.Spacer(c)
				BuildToggle(c, p, m, st, host, sections)
			})
			ui.Box(c.Key("stage")).Grow(1).FillWidth().Children(func() {
				BuildCard(c, p, m, st, host, 800, sections)
			})
		})
	}, 800, 400)

	// 1. 窄屏初始收起（即使 Prefs.Open == true）。
	tester.Frame()
	if tester.HasText("card-item") {
		t.Fatalf("窄屏 ModeOverlay 初始 OverlayOpen=false 时不应显示卡片")
	}

	// 2. 点击顶栏按钮展开悬浮态，不改写 Prefs.Open。
	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	if !st.OverlayOpen || !tester.HasText("card-item") {
		t.Fatalf("窄屏点击开关后应打开悬浮卡片")
	}

	// 3. 再次点击顶栏按钮直接关闭（不被 PressedOutside 抢关重开）。
	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("再次点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	if st.OverlayOpen || tester.HasText("card-item") {
		t.Fatalf("再次点击顶栏开关应直接关闭悬浮卡片")
	}

	// 4. 再次打开后点击卡片外部自动关闭，且保留 Prefs.Open=true。
	if err := tester.Click(m.EnvToggleLabel()); err != nil {
		t.Fatalf("第三次点击顶栏开关失败: %v", err)
	}
	tester.Frame()
	tester.ClickAt(40, 200)
	tester.Frame()
	if st.OverlayOpen || tester.HasText("card-item") {
		t.Fatalf("点击卡片外部应自动关闭悬浮卡片")
	}
	if !prefs.Open {
		t.Fatalf("窄屏悬浮开关与外部关闭不得污染宽屏偏好 Prefs.Open")
	}

	// 5. SyncStageWidth 跨阈值清理 OverlayOpen 与子菜单。
	st.SyncStageWidth(1120)
	st.OverlayOpen = true
	st.OpenInMenu = true
	if canDock := st.SyncStageWidth(920); canDock {
		t.Fatalf("920px 不应满足 CanDock")
	}
	if st.OverlayOpen || st.OpenInMenu {
		t.Fatalf("从宽屏跌破阈值到窄屏时应清理 OverlayOpen 与子菜单")
	}
}

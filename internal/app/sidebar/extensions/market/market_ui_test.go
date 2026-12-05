package market

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

func testMarketPalette() theme.Palette {
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func TestResponsiveCardGridGeometryAndTintMark(t *testing.T) {
	if got := GridColsForWidth(1120); got != 3 {
		t.Fatalf("宽屏应为 3 列，got=%d", got)
	}
	if got := GridColsForWidth(720); got != 2 {
		t.Fatalf("中屏应为 2 列，got=%d", got)
	}
	if got := GridColsForWidth(480); got != 1 {
		t.Fatalf("窄屏应为 1 列，got=%d", got)
	}
	if FirstMarkLetter("agent-browser") != "A" || FirstMarkLetter("  设计合集") != "设" {
		t.Fatalf("首字母标记提取异常")
	}

	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabSkills)
	hub.Market.SetFilter(stateext.TabSkills, stateext.FilterAll)
	entries := []coremarket.Entry{
		{ID: "pack-a", Kind: coremarket.KindSkill, Name: "Alpha Pack", Description: "技能合集 A", Author: "Plume", Category: "效率", SkillsCount: 3},
		{ID: "pack-b", Kind: coremarket.KindSkill, Name: "Beta Pack", Description: "技能合集 B", Author: "Plume", Category: "设计", SkillsCount: 2},
		{ID: "pack-c", Kind: coremarket.KindSkill, Name: "Gamma Pack", Description: "技能合集 C", Author: "Plume", Category: "工程", SkillsCount: 4},
	}
	hub.Market.Catalog = coremarket.CatalogSnapshot{Entries: entries, Loaded: true}

	var openedID, installedID string
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Padding(16).Children(func() {
			BuildCatalogView(c, p, &hub, stateext.TabSkills, 3, entries, "", "其他", CatalogCallbacks{
				OnOpenDetail: func(e coremarket.Entry) { openedID = e.ID },
				OnInstall:    func(e coremarket.Entry) { installedID = e.ID },
			})
		})
	}, 1160, 600)
	tester.Frame()

	rA, okA := tester.Find("Alpha Pack")
	rB, okB := tester.Find("Beta Pack")
	rC, okC := tester.Find("Gamma Pack")
	if !okA || !okB || !okC {
		t.Fatalf("3 张市场卡片应全部渲染：okA=%v okB=%v okC=%v", okA, okB, okC)
	}
	if rA.Y != rB.Y || rB.Y != rC.Y {
		t.Fatalf("3 列网格中同排 3 张卡片应处于同一水平行：Y=(%.1f, %.1f, %.1f)", rA.Y, rB.Y, rC.Y)
	}
	if !(rA.X < rB.X && rB.X < rC.X) {
		t.Fatalf("3 列网格卡片应从左到右排列且无重叠：X=(%.1f, %.1f, %.1f)", rA.X, rB.X, rC.X)
	}

	if err := tester.Click("安装 Alpha Pack"); err != nil {
		t.Fatalf("点击技能合集 + 安装按钮失败：%v", err)
	}
	if installedID != "pack-a" {
		t.Fatalf("应触发 pack-a 安装回调，got=%q", installedID)
	}
	if err := tester.Click("Beta Pack"); err != nil {
		t.Fatalf("点击市场卡片进入详情失败：%v", err)
	}
	if openedID != "pack-b" {
		t.Fatalf("应触发 pack-b 详情回调，got=%q", openedID)
	}
}

func TestFilterBarAndDetailViewFlow(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabSkills)
	entry := coremarket.Entry{
		ID: "pack-a", Kind: coremarket.KindSkill, Name: "Alpha Pack",
		Description: "用于验证详情页渲染", Version: "1.0.0", Author: "Plume", Category: "效率",
		Prompts: []string{"帮我审查 UI 布局"},
	}
	hub.Market.Catalog = coremarket.CatalogSnapshot{
		Entries: []coremarket.Entry{entry},
		Installed: map[string]coremarket.InstalledItem{
			"pack-a": {ID: "pack-a", Kind: coremarket.KindSkill, Name: "Alpha Pack", Version: "1.0.0"},
		},
		Loaded: true,
	}

	var triedPrompt string
	var uninstalled bool
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
			BuildFilterBar(c, p, &hub, stateext.TabSkills, []string{"效率", "设计", "工程", "文档"}, "已安装", "全部分类", "更多", "其他", 2)
			BuildDetailView(c, p, &hub, entry, "# 详细介绍\n\n这是 Markdown 正文。", false, "", "其他", DetailCallbacks{
				OnUninstall: func(coremarket.Entry) { uninstalled = true },
				OnTryPrompt: func(pr string) { triedPrompt = pr },
			})
		})
	}, 960, 760)
	tester.Frame()

	if err := tester.Click("全部分类"); err != nil {
		t.Fatalf("点击全部分类筛选失败：%v", err)
	}
	if hub.Market.FilterFor(stateext.TabSkills) != stateext.FilterAll {
		t.Fatalf("期望切换至全部分类，got=%q", hub.Market.FilterFor(stateext.TabSkills))
	}
	if err := tester.Click("帮我审查 UI 布局"); err != nil {
		t.Fatalf("点击试试这样问失败：%v", err)
	}
	if triedPrompt != "帮我审查 UI 布局" {
		t.Fatalf("期望回调提示词，got=%q", triedPrompt)
	}
	if err := tester.Click("卸载"); err != nil {
		t.Fatalf("点击卸载按钮失败：%v", err)
	}
	if !uninstalled {
		t.Fatal("应触发卸载回调")
	}
}

func TestBuildEntryIconRendersBitmapInsteadOfLetterFallback(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	img.Set(0, 0, color.NRGBA{R: 16, G: 185, B: 129, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	bmp, err := ui.DecodeBitmap(buf.Bytes())
	if err != nil || bmp == nil {
		t.Fatalf("解码测试 PNG 失败：%v", err)
	}

	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabPlugins)
	hub.Market.SetFilter(stateext.TabPlugins, stateext.FilterAll)
	iconURL := "https://example.invalid/chatgpt.png"
	hub.Market.Icons[iconURL] = bmp
	entries := []coremarket.Entry{
		{ID: "chatgpt", Kind: coremarket.KindPlugin, Name: "ChatGPT", Description: "真实图标渲染测试", IconURL: iconURL, Author: "Plume", Category: "工作流"},
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Padding(16).Children(func() {
			BuildCatalogView(c, p, &hub, stateext.TabPlugins, 2, entries, "", "其他", CatalogCallbacks{})
		})
	}, 960, 420)
	tester.Frame()

	if _, ok := tester.Find("ChatGPT"); !ok {
		t.Fatal("带真实 PNG 图标的卡片未渲染")
	}
	if _, fallbackLetter := tester.Find("C"); fallbackLetter {
		t.Fatal("已提供真实 PNG 图标时不应退化显示文字首字母 C")
	}
}

func TestBuildTintMarkNeverRendersSingleLetterFallback(t *testing.T) {
	p := testMarketPalette()
	names := []string{"agent-browser-cli", "check", "health", "hunt", "learn", "orca-cli", "orca-computer-use", "orchestration", "read", "think", "ui", "write"}
	seenOfficial := map[string]bool{}
	for _, n := range names {
		slug := OfficialPluginIconKeyFor(n)
		bmp := OfficialPluginBitmapFor(n)
		if slug == "" || bmp == nil {
			t.Fatalf("技能 %q 必须命中有效的官方 192x192 内嵌 PNG：slug=%q bmp=%v", n, slug, bmp)
		}
		seenOfficial[slug] = true
	}
	if len(seenOfficial) < 12 {
		t.Fatalf("12 个不同领域的本地技能应命中各不相同的官方高清 PNG 图标，got=%d (%v)", len(seenOfficial), seenOfficial)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Row(c).Gap(8).Padding(12).Children(func() {
			for _, n := range names {
				BuildEntryIcon(c, p, n, nil, 40, p.RBtn, false)
			}
		})
	}, 720, 120)
	tester.Frame()

	for _, forbidden := range []string{"A", "C", "H", "L", "O", "R", "T", "U", "W", "?"} {
		if _, found := tester.Find(forbidden); found {
			t.Fatalf("无图兜底严禁渲染单字符文字标记 %q", forbidden)
		}
	}
}

func TestCardGridWindowedCullsOffscreenRowsAndSupportsInstantJump(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabConnectors)
	hub.Market.SetFilter(stateext.TabConnectors, stateext.FilterAll)
	entries := make([]coremarket.Entry, 78)
	for i := range entries {
		entries[i] = coremarket.Entry{
			ID:          fmt.Sprintf("conn-%02d", i),
			Kind:        coremarket.KindConnector,
			Name:        fmt.Sprintf("Connector Service %d", i+1),
			Description: "连接器说明文字，用于验证大网格窗口化裁剪与高度稳定性。",
			Author:      "Plume",
			Category:    "工作流",
		}
	}
	hub.Market.Catalog = coremarket.CatalogSnapshot{Entries: entries, Loaded: true}

	renderedCount := 0
	tester := ui.NewTester(func(c *ui.Context) {
		renderedCount = 0
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			layout.NativeScroll(c, p, "win-grid-test", &hub.HubScroll, layout.NativeScrollOptions{
				OnScrollElement: func(sc ui.Element) {
					if sb := sc.LayoutBounds(); sb.H > 0 {
						hub.Market.ScrollViewH = sb.H
					}
				},
			}, func() {
				center := ui.Column(c.Key("win-grid-center")).FillWidth().Padding(0, 24, 48, 24)
				if cb := center.LayoutBounds(); cb.H > 0 {
					hub.Market.ScrollContentTop = cb.Y
					hub.Market.ScrollContentReady = true
				}
				center.Children(func() {
					BuildCardGridWindowed(c, "win-grid", 3, len(entries), hub.HubScroll.Y, hub.Market.ScrollContentTop, hub.Market.ScrollContentReady, hub.Market.ScrollViewH, func(idx int) {
						renderedCount++
						BuildCatalogCard(c, p, entries[idx], hub.Market.Catalog, nil, "", "其他", CatalogCallbacks{})
					})
				})
			})
		})
	}, 1160, 760)
	tester.Frame()
	tester.Frame()

	if renderedCount >= 54 {
		t.Fatalf("78 张卡片大网格必须裁剪屏幕外行以保持 120Hz，got rendered=%d", renderedCount)
	}
	if hub.HubScroll.MaxY < 2000 {
		t.Fatalf("窗口化裁剪后总滚动高度 MaxY 必须与完整网格保持一致，got=%.1f", hub.HubScroll.MaxY)
	}
	// 模拟拖拽滚动条瞬间跳到底部：当帧立即可见末张卡片，0 帧延迟露白。
	hub.HubScroll.Y = hub.HubScroll.MaxY
	tester.Frame()
	if _, ok := tester.Find("Connector Service 78"); !ok {
		t.Fatal("滚动条瞬间跳到底部后首帧应立即可见末张卡片 Connector Service 78")
	}
	if renderedCount >= 54 {
		t.Fatalf("跳到底部后仍应仅构建底部可见窗口卡片，got rendered=%d", renderedCount)
	}
}

func TestCardGridWindowedScrollbarDragAndClampNeverBlank(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabConnectors)
	hub.Market.SetFilter(stateext.TabConnectors, stateext.FilterAll)
	allEntries := make([]coremarket.Entry, 78)
	for i := range allEntries {
		allEntries[i] = coremarket.Entry{
			ID:          fmt.Sprintf("conn-%02d", i),
			Kind:        coremarket.KindConnector,
			Name:        fmt.Sprintf("Connector Service %d", i+1),
			Description: "连接器说明文字，用于验证拖拽滚动条与筛选收缩时零白屏。",
			Author:      "Plume",
			Category:    "工作流",
		}
	}
	curEntries := allEntries
	hub.Market.Catalog = coremarket.CatalogSnapshot{Entries: allEntries, Loaded: true}

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Children(func() {
			layout.NativeScroll(c, p, "win-drag-test", &hub.HubScroll, layout.NativeScrollOptions{
				OnScrollElement: func(sc ui.Element) {
					if sb := sc.LayoutBounds(); sb.H > 0 {
						hub.Market.ScrollViewH = sb.H
					}
				},
			}, func() {
				center := ui.Column(c.Key("win-drag-center")).FillWidth().Padding(0, 24, 48, 24)
				if cb := center.LayoutBounds(); cb.H > 0 {
					hub.Market.ScrollContentTop = cb.Y
					hub.Market.ScrollContentReady = true
				}
				center.Children(func() {
					ui.Box(c).FillWidth().Height(120) // 模拟页头 + 筛选条占位
					BuildCatalogView(c, p, &hub, stateext.TabConnectors, 3, curEntries, "", "其他", CatalogCallbacks{})
				})
			})
		})
	}, 1160, 760)
	tester.Frame()
	tester.Frame()

	countVisible := func(list []coremarket.Entry) int {
		n := 0
		for i := range list {
			if r, ok := tester.Find(list[i].Name); ok && r.Y+r.H > 0 && r.Y < 760 {
				n++
			}
		}
		return n
	}

	// 1. 真实唤醒并向下、再向上大幅拖动右侧 Overlay 滚动条滑块，断言每一帧视口内均零白屏。
	tester.Move(1155, 60)
	tester.Frame()
	tester.Advance(64 * time.Millisecond)
	tester.Press(1155, 60)
	tester.Move(1155, 520)
	tester.Frame()
	if n := countVisible(curEntries); n < 6 {
		t.Fatalf("大幅向下拖拽滚动条当帧发生白屏：visible=%d at Y=%.1f", n, hub.HubScroll.Y)
	}
	tester.Move(1155, 80)
	tester.Frame()
	if n := countVisible(curEntries); n < 6 {
		t.Fatalf("大幅向上回拖滚动条当帧发生白屏：visible=%d at Y=%.1f", n, hub.HubScroll.Y)
	}
	tester.Move(1155, 420)
	tester.Frame()
	tester.Release(1155, 420)
	tester.Frame()
	if hub.HubScroll.Y < 400 {
		t.Fatalf("拖拽右侧 Overlay 滚动条滑块应明显向下滚动，got Y=%.1f", hub.HubScroll.Y)
	}
	if n := countVisible(curEntries); n < 6 {
		t.Fatalf("拖拽滚动条松手后视口内必须可见至少 6 张卡片（零白屏），got visible=%d at Y=%.1f", n, hub.HubScroll.Y)
	}

	// 2. 位于高偏移处突然切换为较短筛选结果（24 张卡片触发 MaxY clamp）：首帧与次帧均绝不白屏。
	curEntries = allEntries[:24]
	tester.Frame()
	tester.Frame()
	if n := countVisible(curEntries); n < 6 {
		t.Fatalf("筛选收缩触发滚动偏移 clamp 后视口必须仍正常渲染卡片（零白屏），got visible=%d at Y=%.1f MaxY=%.1f", n, hub.HubScroll.Y, hub.HubScroll.MaxY)
	}
}

func TestMarketHeaderAndFilterBarElectronTypographyParity(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabSkills)

	// 验证所有 Electron 货架均有非空图标，且未知货架回退 Shapes。
	for _, cat := range []string{"云与运维", "媒体", "工作流", "开发", "思考", "数据", "安全", "未知货架"} {
		if shelfIconFor(cat) == nil {
			t.Fatalf("货架 %q 必须返回有效 SVG 图标", cat)
		}
	}

	shelves := []string{"云与运维", "媒体", "工作流", "开发", "思考", "数据", "安全"}
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).Fill().Padding(0, 24).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(1040).Children(func() {
				BuildKindHeader(c, p, &hub, KindHeaderSpec{
					TabPluginsLabel:    "插件",
					TabSkillsLabel:     "技能",
					TabConnectorsLabel: "连接器",
					SearchPlaceholder:  "搜索技能",
					ClearSearchLabel:   "清空搜索",
					AddSkillLabel:      "添加技能",
					ShowAddSkill:       true,
					ShowRefresh:        true,
					RefreshLabel:       "刷新",
					OnRefresh:          func() {},
				})
				BuildFilterBar(c, p, &hub, stateext.TabSkills, shelves, "已安装", "全部分类", "更多", "其他", 5)
			})
		})
	}, 1088, 220)
	tester.Frame()

	tabPlugins, okP := tester.Find("插件")
	tabSkills, okS := tester.Find("技能")
	tabConn, okC := tester.Find("连接器")
	if !okP || !okS || !okC {
		t.Fatalf("三类大标题应全部渲染：ok=(%v,%v,%v)", okP, okS, okC)
	}
	if tabPlugins.H < 32 {
		t.Fatalf("顶栏三类标题应使用 30px display 字号（高度 >= 32px），got H=%.1f", tabPlugins.H)
	}
	if tabPlugins.Y != tabSkills.Y || tabSkills.Y != tabConn.Y {
		t.Fatalf("顶栏三类标题应水平对齐：Y=(%.1f, %.1f, %.1f)", tabPlugins.Y, tabSkills.Y, tabConn.Y)
	}

	installedChip, okI := tester.Find("已安装")
	allChip, okA := tester.Find("全部分类")
	cloudChip, okCloud := tester.Find("云与运维")
	moreChip, okMore := tester.Find("更多")
	if !okI || !okA || !okCloud || !okMore {
		t.Fatalf("筛选条关键芯片应全部渲染：installed=%v all=%v cloud=%v more=%v", okI, okA, okCloud, okMore)
	}
	for name, r := range map[string]ui.Rect{"已安装": installedChip, "全部分类": allChip, "云与运维": cloudChip, "更多": moreChip} {
		if r.H < 31 || r.H > 33 {
			t.Fatalf("筛选条芯片 %q 应对齐 Electron 32px 高度，got H=%.1f", name, r.H)
		}
	}
	if moreChip.X+moreChip.W > 1064 {
		t.Fatalf("1040px 容器内 5 个内联货架 + 更多芯片不应溢出右边界：right=%.1f", moreChip.X+moreChip.W)
	}
}

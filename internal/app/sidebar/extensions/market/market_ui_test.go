package market

import (
	"testing"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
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

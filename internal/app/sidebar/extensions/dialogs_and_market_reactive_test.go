// dialogs_and_market_reactive_test.go 验证扩展弹窗两段 Esc 退焦关闭、连接器变量输入防失焦与市场详情/筛选条响应式稳定性。
package extensions

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
)

func TestExtensionDialogsTwoStageEscape(t *testing.T) {
	p := testPalette()

	// 1. 钩子运行记录弹窗：搜索框聚焦 → 第 1 次 Esc 退焦到 dialog（不关窗）→ 第 2 次 Esc 正常关闭。
	runs := &stateext.HookRunsModalState{}
	runs.Show("s1")
	runs.FocusField = "search"
	runsTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHookRunsModal(runs, HookRunsHost{})
	}, 960, 760)
	runsTester.Frame()

	runsTester.Key(0, ui.KeyEscape)
	runsTester.Frame()
	if !runs.Open || runs.FocusField != "dialog" {
		t.Fatalf("HookRuns 第 1 次 Esc 应先退焦不关窗：open=%v focus=%q", runs.Open, runs.FocusField)
	}
	runsTester.Key(0, ui.KeyEscape)
	runsTester.Frame()
	if runs.Open {
		t.Fatal("HookRuns 第 2 次 Esc 应正常关闭弹窗（不能被 OnShortcut 吞掉）")
	}
	assertCleanExtSignals(t, runsTester)

	// 2. 技能编辑弹窗：文本域聚焦 → 第 1 次 Esc 退焦到 dialog → 第 2 次 Esc 关闭。
	hub := &stateext.HubState{ActiveTab: stateext.TabSkills}
	hub.EnsureInit()
	hub.SkillEditor = stateext.SkillEditorState{
		Open: true, SkillName: "demo-skill", SkillPath: "/tmp/demo/SKILL.md",
		Content: "hello", Original: "hello", FocusField: "content",
	}
	skillTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, HubHost{WorkspaceContextHost: WorkspaceContextHost{Reduced: true}})
	}, 960, 760)
	skillTester.Frame()

	skillTester.Key(0, ui.KeyEscape)
	skillTester.Frame()
	if !hub.SkillEditor.Open || hub.SkillEditor.FocusField != "dialog" {
		t.Fatalf("SkillEditor 第 1 次 Esc 应先退焦不关窗：open=%v focus=%q", hub.SkillEditor.Open, hub.SkillEditor.FocusField)
	}
	skillTester.Key(0, ui.KeyEscape)
	skillTester.Frame()
	if hub.SkillEditor.Open {
		t.Fatal("SkillEditor 第 2 次 Esc 应正常关闭弹窗")
	}
	assertCleanExtSignals(t, skillTester)

	// 3. 连接器编辑弹窗：名称框聚焦 → 第 1 次 Esc 退焦到 dialog → 第 2 次 Esc 关闭。
	hub.ServerEditor.OpenNew("user")
	srvTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, HubHost{WorkspaceContextHost: WorkspaceContextHost{Reduced: true}})
	}, 960, 760)
	srvTester.Frame()

	srvTester.Key(0, ui.KeyEscape)
	srvTester.Frame()
	if !hub.ServerEditor.Open || hub.ServerEditor.FocusField != "dialog" {
		t.Fatalf("ServerDialog 第 1 次 Esc 应先退焦不关窗：open=%v focus=%q", hub.ServerEditor.Open, hub.ServerEditor.FocusField)
	}
	srvTester.Key(0, ui.KeyEscape)
	srvTester.Frame()
	if hub.ServerEditor.Open {
		t.Fatal("ServerDialog 第 2 次 Esc 应正常关闭弹窗")
	}
	assertCleanExtSignals(t, srvTester)
}

func TestServerDialogExternalRevPreservesVarInputAndFocus(t *testing.T) {
	p := testPalette()
	hub := &stateext.HubState{ActiveTab: stateext.TabConnectors}
	hub.EnsureInit()
	hub.ServerEditor.OpenNew("user")
	hub.ServerEditor.AddVarRow()
	hub.ServerEditor.Vars[0].Name = "API_KEY"
	hub.ServerEditor.FocusField = "vv-0"

	extRev := ui.NewSignal[uint64](0)
	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildHubOverlays(hub, HubHost{WorkspaceContextHost: WorkspaceContextHost{Reduced: true, Revision: extRev}})
	}, 960, 760)
	tester.Frame()

	beforeHandle := hub.ServerEditor.Vars[0].ValueHandle
	if !beforeHandle.Valid() {
		t.Fatal("变量值输入框应已挂载并捕获有效句柄")
	}
	if hub.ServerEditor.FocusField != "vv-0" {
		t.Fatalf("变量值输入框应保持聚焦：got=%q", hub.ServerEditor.FocusField)
	}

	// 外部持续触发 Revision 与 SyncHubState 刷新，不得重建变量行或踢掉焦点。
	for i := 1; i <= 3; i++ {
		extRev.Set(uint64(i))
		SyncHubState(hub)
		tester.Frame()
	}

	if hub.ServerEditor.Vars[0].ValueHandle != beforeHandle || !beforeHandle.Valid() {
		t.Fatal("外部 sig.Rev 刷新不得销毁重建 ServerDialog 环境变量输入框")
	}
	if hub.ServerEditor.FocusField != "vv-0" {
		t.Fatalf("外部 sig.Rev 刷新不得踢掉环境变量输入框焦点：got=%q", hub.ServerEditor.FocusField)
	}
	assertCleanExtSignals(t, tester)
}

func TestMarketDetailReactiveInstallAndFilterMorePreservesAnchor(t *testing.T) {
	p := testPalette()

	// A. 市场详情页安装/卸载态切换即时显示/隐藏下方已安装状态条与快捷提示词区。
	hub := &stateext.HubState{ActiveTab: stateext.TabSkills}
	hub.EnsureInit()
	entry := coremarket.Entry{
		ID: "pack-live", Kind: coremarket.KindSkill, Name: "Live Pack",
		Description: "响应式安装状态验证", Version: "1.0.0", Author: "Plume", Category: "效率",
		Prompts: []string{"试试这个已安装提示词"},
	}
	hub.Market.Catalog = coremarket.CatalogSnapshot{
		Entries:   []coremarket.Entry{entry},
		Installed: map[string]coremarket.InstalledItem{},
		Loaded:    true,
	}
	hub.Market.OpenDetail(entry.ID)

	detailTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		extmarket.BuildDetailView(hub, entry, "", false, "", "其他", extmarket.DetailCallbacks{
			OnTryPrompt: func(string) {},
		})
	}, 960, 720)
	detailTester.Frame()
	if detailTester.HasText("试试这个已安装提示词") {
		t.Fatalf("未安装态不应展示已安装提示词区，texts=%v", detailTester.Texts())
	}

	hub.Market.Catalog.Installed[entry.ID] = coremarket.InstalledItem{ID: entry.ID, Kind: entry.Kind, Name: entry.Name, Version: entry.Version}
	extmarket.SyncHubState(hub)
	detailTester.Frame()
	if !detailTester.HasText("试试这个已安装提示词") {
		t.Fatalf("切换为已安装态后应即时展示提示词区，texts=%v", detailTester.Texts())
	}

	delete(hub.Market.Catalog.Installed, entry.ID)
	extmarket.SyncHubState(hub)
	detailTester.Frame()
	if detailTester.HasText("试试这个已安装提示词") {
		t.Fatalf("卸载后应即时隐藏已安装提示词区，texts=%v", detailTester.Texts())
	}
	assertCleanExtSignals(t, detailTester)

	// B. 市场筛选条点击「更多」不自毁筛选条与 MoreShelvesAnchor 锚点元素。
	filterHub := &stateext.HubState{ActiveTab: stateext.TabPlugins}
	filterHub.EnsureInit()
	var filterEntries []coremarket.Entry
	for i, cat := range []string{"开发", "效率", "设计", "数据", "安全", "运维", "测试"} {
		filterEntries = append(filterEntries, coremarket.Entry{
			ID: "p-" + string(rune('a'+i)), Kind: coremarket.KindPlugin, Name: cat + "插件", Category: cat,
		})
	}
	filterHub.Market.Catalog = coremarket.CatalogSnapshot{Entries: filterEntries, Loaded: true}
	filterTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		extmarket.BuildTabFilterBarFor(
			filterHub, stateext.TabPlugins, true,
			func() string { return "已安装" }, func() string { return "全部" },
			func() string { return "更多" }, func() string { return "其他" },
		)
	}, 800, 120)
	filterTester.Frame()

	anchorBefore := filterHub.Market.MoreShelvesAnchor
	if !anchorBefore.Valid() {
		t.Fatal("筛选条超出内联上限时应挂载有效的 MoreShelvesAnchor")
	}
	if err := filterTester.Click("更多"); err != nil {
		t.Fatalf("点击筛选条「更多」失败：%v", err)
	}
	filterTester.Frame()
	if filterHub.Market.OpenMenu != "more-shelves" {
		t.Fatalf("点击「更多」应打开 more-shelves 菜单，got=%q", filterHub.Market.OpenMenu)
	}
	if filterHub.Market.MoreShelvesAnchor != anchorBefore || !anchorBefore.Valid() {
		t.Fatal("点击「更多」不得自毁重建筛选条及 MoreShelvesAnchor 锚点")
	}
	assertCleanExtSignals(t, filterTester)
}

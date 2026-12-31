// market_sources_ui_test.go 验证多源管理弹窗、来源筛选胶囊、第三方插件权限确认弹窗、
// 跨源冲突禁装态与删源孤立态的无头真渲染及 MyGo 1.0 信号纯净性。
package market

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestSourcesModalAndFilterStripHeadless(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.Market.Catalog = coremarket.CatalogSnapshot{
		Loaded: true,
		Sources: []coremarket.SourceStatus{
			{
				ID:         coremarket.OfficialSourceID,
				Name:       coremarket.OfficialSourceDefaultName,
				URL:        coremarket.DefaultCatalogURL,
				Enabled:    true,
				Builtin:    true,
				EntryCount: 5,
			},
			{
				ID:         "acme-team",
				Name:       "Acme Team",
				URL:        "https://plugins.example.com/registry-v2.json",
				Enabled:    true,
				Builtin:    false,
				EntryCount: 3,
				Error:      "timeout",
			},
		},
	}
	hub.Market.OpenSourcesModal("")

	var (
		refreshedID string
		removedID   string
	)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildSourceFilterStrip(&hub, true)
		BuildSourcesModal(&hub, SourcesModalCallbacks{
			OnAdd:            func(_, _ string) {},
			OnRemove:         func(id string) { removedID = id },
			OnToggle:         func(_ string, _ bool) {},
			OnRefresh:        func(id string) { refreshedID = id },
			OnSetOfficialURL: func(_ string) {},
		})
	}, 960, 760)
	tt.Frame()

	for _, want := range []string{
		locales.ExtMarketSourcesAll(),
		locales.ExtMarketSourcesTitle(),
		coremarket.OfficialSourceDefaultName,
		"Acme Team",
		"https://plugins.example.com/registry-v2.json",
		"timeout",
		locales.ExtMarketSourcesRemoveHint(),
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("多源弹窗或来源筛选条缺少文本 %q，texts=%v", want, tt.Texts())
		}
	}

	if err := tt.Click(locales.ExtMarketSourcesRefresh() + " Acme Team"); err != nil {
		t.Fatalf("点击单源刷新按钮失败：%v", err)
	}
	if refreshedID != "acme-team" {
		t.Fatalf("期望刷新 acme-team，got=%q", refreshedID)
	}
	if err := tt.Click(locales.ExtMarketSourcesRemove() + " Acme Team"); err != nil {
		t.Fatalf("点击移除自定义源按钮失败：%v", err)
	}
	if removedID != "acme-team" {
		t.Fatalf("期望移除 acme-team，got=%q", removedID)
	}
	assertCleanMarketSignals(t, tt)
}

func TestCommunityConfirmDialogAndOrphanConflictStates(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()

	communityEntry := coremarket.Entry{
		ID:              "com.acme.helper",
		Kind:            coremarket.KindPlugin,
		Name:            "Acme Helper",
		Version:         "1.2.0",
		Runtime:         coremarket.RuntimeNativeBin,
		ProtocolVersion: coremarket.ProtocolVersionV2,
		SourceID:        "acme-team",
		SourceName:      "Acme Team",
		BuildURL:        "https://downloads.example.com/acme-helper.tgz",
		Permissions:     []string{"session.observe.all", "net.fetch"},
	}
	hub.Market.OpenCommunityConfirm(&coremarket.StagedInstall{
		Entry: communityEntry,
		Package: coremarket.PluginPackage{ID: communityEntry.ID, Version: "1.2.0", Permissions: coremarket.PluginPermissions{
			Capabilities: []coremarket.PluginCapability{{Name: "session.observe.all"}, {Name: "net.fetch"}, {Name: "workspace.write", Scope: "all"}},
			Domains:      []string{"api.example.com"},
			Env:          []string{"ACME_API_KEY"},
			ObserveAll:   true,
		}},
		NeedsReview:      true,
		MissingFromIndex: []string{"workspace.write"},
	})

	var (
		confirmed coremarket.Entry
		accepted  bool
	)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildCommunityConfirmDialog(&hub, func(staged *coremarket.StagedInstall, ok bool) { confirmed, accepted = staged.Entry, ok })
	}, 880, 680)
	tt.Frame()

	for _, want := range []string{
		locales.ExtMarketCommunityConfirmTitle(),
		"Acme Team",
		"downloads.example.com",
		"net.fetch",
		"workspace.write (all)",
		"api.example.com",
		locales.ExtLocalUploadEnvLabel(),
		"ACME_API_KEY",
		locales.ExtMarketCommunityConfirmNotice(),
		locales.ExtLocalUploadObserveAllBadge(),
		locales.ExtMarketCommunityMissing("workspace.write"),
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("第三方权限确认弹窗缺少 %q，texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.ExtMarketCommunityConfirmInstall()); err != nil {
		t.Fatalf("点击确认安装按钮失败：%v", err)
	}
	if confirmed.ID != communityEntry.ID || !accepted || hub.Market.CommunityConfirm.Open {
		t.Fatalf("确认安装后应关闭弹窗并回传条目：confirmed=%+v open=%v", confirmed, hub.Market.CommunityConfirm.Open)
	}
	assertCleanMarketSignals(t, tt)

	// 更新后权限变多：标题和按钮换成更新说法，新增的权限单独列出；取消时回传未同意。
	hub.Market.OpenCommunityConfirm(&coremarket.StagedInstall{
		Entry:       communityEntry,
		NeedsReview: true,
		IsUpdate:    true,
		Added:       coremarket.PluginPermissions{Capabilities: []coremarket.PluginCapability{{Name: "workspace.exec"}}},
	})
	SyncHubState(&hub)
	tt.Frame()
	for _, want := range []string{locales.ExtMarketCommunityUpdateTitle(), locales.ExtMarketCommunityAdded(), "workspace.exec", locales.ExtMarketActionUpdate()} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("更新确认弹窗缺少 %q，texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.ExtCancel()); err != nil {
		t.Fatalf("点击取消失败：%v", err)
	}
	if accepted || hub.Market.CommunityConfirm.Open {
		t.Fatalf("取消后应关闭弹窗并回传未同意：accepted=%v open=%v", accepted, hub.Market.CommunityConfirm.Open)
	}
	assertCleanMarketSignals(t, tt)

	// 验证跨源冲突态与删源孤立态状态解析。
	snap := coremarket.CatalogSnapshot{
		Sources: []coremarket.SourceStatus{{ID: coremarket.OfficialSourceID, Name: "官方", Enabled: true, Builtin: true}},
		Installed: map[string]coremarket.InstalledItem{
			"com.acme.helper": {
				ID:         "com.acme.helper",
				Kind:       coremarket.KindPlugin,
				Version:    "1.0.0",
				SourceID:   "removed-source",
				SourceName: "已删源",
			},
		},
	}
	conflictSt := ResolveCatalogItemState(snap, communityEntry, nil, nil)
	if conflictSt.Installed || conflictSt.CanUpdate || conflictSt.InstalledOtherSource != "已删源" {
		t.Fatalf("跨源同名条目应进入冲突禁装态：%+v", conflictSt)
	}

	orphanEntry := communityEntry
	orphanEntry.SourceID = "removed-source"
	orphanEntry.SourceName = "已删源"
	orphanSt := ResolveCatalogItemState(snap, orphanEntry, nil, nil)
	if !orphanSt.Installed || !orphanSt.Orphaned || orphanSt.CanUpdate {
		t.Fatalf("已移除来源的已安装条目应处于孤立态且禁止更新：%+v", orphanSt)
	}
}

func TestMarketProjectScopeAndOverflowShelvesMenuBaseFlow(t *testing.T) {
	p := testMarketPalette()
	var hub stateext.HubState
	hub.EnsureInit()
	hub.SetTab(stateext.TabSkills)
	hub.Market.SetFilter(stateext.TabSkills, stateext.FilterInstalled)

	var pickedProject string
	shelves := []string{"开发", "效率", "设计", "数据", "安全", "媒体"}
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			BuildFilterBar(
				&hub, stateext.TabSkills, shelves,
				func() string { return "已安装" }, func() string { return "全部分类" },
				func() string { return "更多" }, func() string { return "其他" }, 3,
			)
			ui.Row().Style(s.Width(s.Fill)).Children(func() {
				BuildSecondaryFilterActions(&hub, stateext.TabSkills, true, KindHeaderSpec{
					ShowProject:   func() bool { return true },
					PersonalLabel: func() string { return "个人技能" },
					ProjectsLabel: func() string { return "项目" },
					Projects: func() []stateext.ProjectOption {
						return []stateext.ProjectOption{
							{ID: "p1", Name: "Plume Core", Path: "/ws/plume"},
						}
					},
					OnSelectProject: func(path string) { pickedProject = path },
				})
			})
		})
	}, 960, 480)
	tt.Frame()

	// 1. 项目作用域菜单：RoleButton + PopupMenu、展开同步 OpenMenu、Esc 关闭、选项目回调并收起。
	projBtn, okP := tt.AccessByRole(ui.RoleButton, "个人技能")
	if !okP || projBtn.HasPopup != ui.PopupMenu {
		t.Fatalf("项目作用域按钮须保持 RoleButton + PopupMenu，got ok=%v hasPopup=%v", okP, projBtn.HasPopup)
	}
	tt.ClickAt(projBtn.Bounds.Center())
	tt.Frame()
	if hub.Market.OpenMenu != "project" {
		t.Fatalf("展开项目作用域菜单应同步 OpenMenu=project，got=%q", hub.Market.OpenMenu)
	}
	if _, ok := tt.AccessByRole(ui.RoleMenuItem, "Plume Core"); !ok {
		t.Fatalf("项目作用域菜单应包含项目条目 Plume Core，access=%+v", tt.AccessAll())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hub.Market.OpenMenu != "" {
		t.Fatalf("按 Esc 关闭项目作用域菜单应清空 OpenMenu，got=%q", hub.Market.OpenMenu)
	}
	tt.ClickAt(projBtn.Bounds.Center())
	tt.Frame()
	if err := tt.Click("Plume Core"); err != nil {
		t.Fatalf("选择项目 Plume Core 失败：%v", err)
	}
	tt.Frame()
	if pickedProject != "/ws/plume" || hub.Market.SelectedProjectPath != "/ws/plume" || hub.Market.OpenMenu != "" {
		t.Fatalf("选择项目后应落态并关闭菜单：picked=%q selected=%q open=%q",
			pickedProject, hub.Market.SelectedProjectPath, hub.Market.OpenMenu)
	}

	// 2. 货架溢出「更多」菜单：RoleButton + PopupMenu、展开同步 OpenMenu、Esc 关闭、点选溢出货架生效。
	moreBtn, okM := tt.AccessByRole(ui.RoleButton, "更多")
	if !okM || moreBtn.HasPopup != ui.PopupMenu {
		t.Fatalf("货架溢出「更多」按钮须保持 RoleButton + PopupMenu，got ok=%v hasPopup=%v", okM, moreBtn.HasPopup)
	}
	tt.ClickAt(moreBtn.Bounds.Center())
	tt.Frame()
	if hub.Market.OpenMenu != "more-shelves" {
		t.Fatalf("展开「更多」菜单应同步 OpenMenu=more-shelves，got=%q", hub.Market.OpenMenu)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hub.Market.OpenMenu != "" {
		t.Fatalf("按 Esc 关闭「更多」菜单应清空 OpenMenu，got=%q", hub.Market.OpenMenu)
	}
	tt.ClickAt(moreBtn.Bounds.Center())
	tt.Frame()
	if err := tt.Click("安全"); err != nil {
		t.Fatalf("选择溢出货架「安全」失败：%v", err)
	}
	tt.Frame()
	if hub.Market.FilterFor(stateext.TabSkills) != "安全" || hub.Market.OpenMenu != "" {
		t.Fatalf("选择溢出货架后应更新筛选并关闭菜单：filter=%q open=%q",
			hub.Market.FilterFor(stateext.TabSkills), hub.Market.OpenMenu)
	}
	assertCleanMarketSignals(t, tt)
}

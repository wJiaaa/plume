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
		theme.With(p, func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildSourceFilterStrip(&hub, true)
			BuildSourcesModal(&hub, SourcesModalCallbacks{
				OnAdd:            func(_, _ string) {},
				OnRemove:         func(id string) { removedID = id },
				OnToggle:         func(_ string, _ bool) {},
				OnRefresh:        func(id string) { refreshedID = id },
				OnSetOfficialURL: func(_ string) {},
			})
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
	hub.Market.OpenCommunityConfirm(communityEntry)

	var confirmed coremarket.Entry
	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildCommunityConfirmDialog(&hub, func(e coremarket.Entry) { confirmed = e })
		})
	}, 880, 680)
	tt.Frame()

	for _, want := range []string{
		locales.ExtMarketCommunityConfirmTitle(),
		"Acme Team",
		"downloads.example.com",
		"net.fetch",
		locales.ExtMarketObserveAllBadge(),
	} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("第三方权限确认弹窗缺少 %q，texts=%v", want, tt.Texts())
		}
	}
	if err := tt.Click(locales.ExtMarketCommunityConfirmInstall()); err != nil {
		t.Fatalf("点击确认安装按钮失败：%v", err)
	}
	if confirmed.ID != communityEntry.ID || hub.Market.CommunityConfirm.Open {
		t.Fatalf("确认安装后应关闭弹窗并回传条目：confirmed=%+v open=%v", confirmed, hub.Market.CommunityConfirm.Open)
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

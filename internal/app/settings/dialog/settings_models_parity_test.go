package dialog_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/llm/transfer"
)

func TestFetchSyncRowsDefaultCheckedAndChange(t *testing.T) {
	configured := []llm.ProviderModel{{ModelID: "a"}, {ModelID: "c", Name: "Claude Opus"}}
	rows := setcatalog.BuildFetchSyncRows([]string{"b", "a", " a ", "new1", ""}, configured, []string{"x", "b"})

	var available []string
	for _, row := range rows.Available {
		available = append(available, row.ModelID)
	}
	if strings.Join(available, ",") != "x,b,new1" || !rows.Available[0].Custom {
		t.Fatalf("available rows = %v", available)
	}
	if !rows.Configured[0].Listed || rows.Configured[1].Listed {
		t.Fatalf("configured listed flags = %+v", rows.Configured)
	}

	// 一开始全部勾着：可加的全部加入，已配置的不动。
	add, remove := setcatalog.FetchChangeOf(rows, map[string]bool{})
	if strings.Join(add, ",") != "x,b,new1" || len(remove) != 0 {
		t.Fatalf("default change add=%v remove=%v", add, remove)
	}
	add, remove = setcatalog.FetchChangeOf(rows, map[string]bool{"c": true, "new1": true})
	if strings.Join(add, ",") != "x,b" || strings.Join(remove, ",") != "c" {
		t.Fatalf("unchecked change add=%v remove=%v", add, remove)
	}

	if setcatalog.IsNewFetchModelName("A", rows) || setcatalog.IsNewFetchModelName("  ", rows) || !setcatalog.IsNewFetchModelName("zz", rows) {
		t.Fatal("isNewFetchModelName should be case-insensitive and reject blanks")
	}
	if !setcatalog.FetchRowMatches(rows.Configured[1], "claude") || setcatalog.FetchRowMatches(rows.Configured[0], "claude") {
		t.Fatal("fetchRowMatches should match by name and brand")
	}
}

func TestSettingsModelsFetchApplySwitchesLostDefaultToAdded(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.ProviderHTTPClient = &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		return testHTTPResponse(http.StatusOK, `{"data":[{"id":"gpt-4.1-mini"}]}`), nil
	})}
	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "OpenAI", "https://api.openai.com/v1", llm.APIOpenAIChat, "sk", false); err != nil {
		t.Fatal(err)
	}
	setproviders.SaveProviderModel(&h.app.App, &h.app.providersHost, "openai", catalog.DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex"), "")
	setproviders.SaveProviderModel(&h.app.App, &h.app.providersHost, "openai", catalog.DefaultProviderModel("https://api.openai.com/v1", "o3-pro"), "")
	setproviders.SetDefaultModelID(&h.app.App, &h.app.providersHost, "openai/gpt-5.2-codex")
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.tester.Frame()
	h.settle()

	setproviders.RunProviderFetchModels(&h.app.App, "openai")
	h.applyUntil("拉取模型列表完成", func() bool { return h.app.Settings.SettingsModels.FetchModal != nil })
	// 取消勾选当前默认模型（= 移除），新列出的 gpt-4.1-mini 默认勾着（= 添加）。
	h.app.Settings.SettingsModels.FetchModal.Unchecked["gpt-5.2-codex"] = true
	h.app.Settings.SettingsModels.BumpPageRev()
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("将移除") {
		t.Fatal("取消勾选的已配置模型应标「将移除」")
	}
	if err := h.tester.Click("应用 2 项更改"); err != nil {
		t.Fatalf("应用拉取改动失败: %v", err)
	}
	h.tester.Frame()
	h.settle()

	if h.app.ModelIndexByID("openai/gpt-5.2-codex") >= 0 {
		t.Fatal("取消勾选的模型应被移除")
	}
	if h.app.Prefs.Model() != "openai/gpt-4.1-mini" {
		t.Fatalf("默认模型被删后应换成新加的第一个，得到 %q", h.app.Prefs.Model())
	}
	entry, ok := catalog.CatalogModelFor("https://api.openai.com/v1", "gpt-4.1-mini")
	added := h.app.Providers[0].Models[len(h.app.Providers[0].Models)-1]
	if !ok || added.ContextWindow != entry.Model.ContextWindow || added.Pricing == nil {
		t.Fatalf("新加的模型应从目录填值: %+v", added)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsModelsEditorCatalogSuggestionAndManualPricing(t *testing.T) {
	h := newSettingsHarness(t)
	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "OpenAI", "https://api.openai.com/v1", llm.APIOpenAIChat, "sk", false); err != nil {
		t.Fatal(err)
	}
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.app.Settings.SettingsModels.OpenModelModal(h.app.Providers[0], nil)
	d := h.app.Settings.SettingsModels.ModelModal
	d.ModelID = "gpt-4.1-mini"
	h.app.Settings.SettingsModels.BumpPageRev()
	h.tester.Frame()
	h.settle()
	if d.Name != "gpt-4.1-mini" {
		t.Fatalf("显示名称应跟随模型 ID，得到 %q", d.Name)
	}

	if err := h.tester.Click("按模型 ID 找到：gpt-4.1-mini"); err != nil {
		t.Fatalf("点击目录建议失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	if d.StoredPricing == nil || d.StoredPricing.Source != llm.PricingSourceCatalog || d.Prices[0] == "" {
		t.Fatalf("目录建议应填入价格: %+v", d.StoredPricing)
	}

	// 改动价格后目录价格作废，按手填价格保存。
	d.Prices[0] = "0.5"
	h.app.Settings.SettingsModels.BumpPageRev()
	h.tester.Frame()
	h.settle()
	if err := h.tester.Click("保存"); err != nil {
		t.Fatalf("保存模型失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	saved := h.app.Providers[0].Models[0]
	if saved.Pricing == nil || saved.Pricing.Source != llm.PricingSourceManual || saved.Pricing.Input != 0.5 {
		t.Fatalf("保存的价格应为手填: %+v", saved.Pricing)
	}
	loaded, err := llm.LoadProviders(h.app.DataDir)
	if err != nil || loaded[0].Models[0].Pricing == nil || loaded[0].Models[0].Pricing.Input != 0.5 {
		t.Fatalf("价格应落盘: %+v, err=%v", loaded, err)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsModelsImportKeepsLocalKeyAndReportsProblems(t *testing.T) {
	h := newSettingsHarness(t)
	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "Relay", "https://relay.example.com/v1", llm.APIOpenAIChat, "local-key", false); err != nil {
		t.Fatal(err)
	}
	bundle := `{"kind":"plume.providers","version":1,"providers":[{"id":"relay","name":"Renamed","baseUrl":"https://relay2.example.com/v1","models":[{"modelId":"m1"}]},{"id":"fresh","name":"Relay","baseUrl":"https://fresh.example.com"}]}`
	preview := transfer.PreviewProviderImport(bundle, h.app.Providers)
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.app.Settings.SettingsModels.OpenImportModal(preview)
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("新增 1 个，覆盖 1 个") {
		t.Fatal("导入弹窗应汇总新增与覆盖数量")
	}
	if err := h.tester.Click("导入已选 (2)"); err != nil {
		t.Fatalf("确认导入失败: %v", err)
	}
	h.tester.Frame()
	h.settle()
	relay := h.app.Providers[0]
	if relay.APIKey != "local-key" || relay.Name != "Relay" || relay.BaseURL != "https://relay2.example.com/v1" || !relay.Models[0].SupportsTools {
		t.Fatalf("覆盖时应沿用本机 key 与名称: %+v", relay)
	}
	if h.app.Providers[1].Name != "Relay 2" {
		t.Fatalf("新增供应商应避开重名，得到 %q", h.app.Providers[1].Name)
	}

	if got := setproviders.ProviderImportProblemText(transfer.PreviewProviderImport(`{"kind":"plume.providers","version":9,"providers":[]}`, nil).Problem); got != "这个文件来自更新的版本，先升级 Plume 再导入" {
		t.Fatalf("too-new 提示 = %q", got)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsModelsHeader(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.setTestProvider(testProvider)
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	for _, size := range [][2]int{{1240, 760}, {760, 500}} {
		h.tester.Resize(float32(size[0]), float32(size[1]))
		h.tester.Frame()
		h.settle()
		update, hasUpdate := h.tester.Find("立即更新")
		add, hasAdd := h.tester.Find("添加供应商")
		if !hasUpdate || !hasAdd || update.X+update.W > add.X {
			t.Fatalf("%v 顶栏应左侧更新、右侧添加供应商：update=%v add=%v", size, update, add)
		}
		assertNear(t, "顶栏按钮中心高度", update.Y+update.H/2, add.Y+add.H/2)
		if _, found := h.tester.Find("当前模型：" + testProvider.Models[0].Name); found || h.tester.HasText("当前模型") {
			t.Fatal("设置页不应显示当前模型选择框")
		}
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestProviderTitleInlineRename(t *testing.T) {
	h := newSettingsHarness(t)
	if err := setproviders.AddProvider(&h.app.App, &h.app.providersHost, "Relay", "https://relay.example.com/v1", llm.APIOpenAIResponses, "", false); err != nil {
		t.Fatal(err)
	}
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.settle()
	for _, key := range []ui.Key{ui.KeyEscape, ui.KeyEnter} {
		title, ok := h.tester.Find("重命名供应商")
		if !ok {
			t.Fatal("找不到可编辑的供应商名称")
		}
		if err := h.tester.Click("重命名供应商"); err != nil {
			t.Fatal(err)
		}
		h.settle()
		input, ok := h.tester.Find("重命名供应商")
		if !ok || !h.tester.Focused("重命名供应商") {
			t.Fatal("原位编辑标题应获得输入焦点")
		}
		assertNear(t, "原位编辑的文字起点", input.X, title.X)
		h.tester.Key(ui.Cmd, ui.KeyA)
		h.tester.Type("新名称")
		h.tester.Key(0, key)
		h.settle()
		want := "Relay"
		if key == ui.KeyEnter {
			want = "新名称"
		}
		if h.app.Settings.SettingsModels.Renaming || !h.app.Settings.SettingsOpen || h.app.Providers[0].Name != want {
			t.Fatalf("结束编辑后应留在设置页并显示 %q，实际 %q", want, h.app.Providers[0].Name)
		}
	}
	assertCleanDialogTestSignals(t, h.tester)
}

func TestSettingsModelsCatalogUpdateButtonShowsResult(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.ProviderHTTPClient = &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != catalog.ModelCatalogURL {
			t.Errorf("unexpected request %s", r.URL)
		}
		return testHTTPResponse(http.StatusServiceUnavailable, ""), nil
	})}
	h.app.Settings.SetSection(state.SecModels)
	h.app.Settings.SetOpen(true)
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("立即更新") {
		t.Fatal("模型页应显示目录状态与更新入口")
	}
	if err := h.tester.Click("立即更新"); err != nil {
		t.Fatalf("点击立即更新失败: %v", err)
	}
	h.applyUntil("目录更新完成", func() bool { return h.app.Settings.SettingsModels.CatalogResult != nil })
	h.tester.Frame()
	h.settle()
	if !h.tester.HasText("更新失败：HTTP 503") {
		t.Fatal("同步失败应把原因写在状态行上")
	}
	if _, err := os.Stat(filepath.Join(h.app.DataDir, "model-catalog.json")); !os.IsNotExist(err) {
		t.Fatalf("失败的同步不应写缓存: %v", err)
	}
	assertCleanDialogTestSignals(t, h.tester)
}

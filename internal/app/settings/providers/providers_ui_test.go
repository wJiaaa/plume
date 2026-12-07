// providers_ui_test.go 无头验证供应商测速/拉取按钮、只读托管卡片与旧版 ~/.plume 导入弹窗的 MyGo 1.0 渲染与信号干净度。
package providers_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	coreproviders "plume/internal/core/providers"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertCleanProviderSignals(t *testing.T, tester *ui.Tester) {
	t.Helper()
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在反应体内写信号 OwnedWrites=%v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在无依赖静态 Effect StaticEffects=%v", se)
	}
}

func TestProviderUIWidgetsAndLegacyDialogSignalsClean(t *testing.T) {
	a := &state.App{
		RT:                  &state.Runtime{},
		Prefs:               state.DefaultPreferences(),
		ChatgptAccountLabel: "dev@example.com",
	}
	a.Settings.SettingsModels.LegacyImportModal = &state.LegacyImportModalState{
		Scan: coreproviders.LegacyScanResult{
			Dir:                  "/tmp/.plume",
			Exists:               true,
			ProviderCount:        2,
			EncryptedKeyCount:    1,
			IgnoredPlainKeyCount: 1,
		},
	}
	host := &setproviders.Host{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	prov := llm.ProviderConfig{
		ID:      coreproviders.ChatGPTProviderID,
		Name:    "ChatGPT",
		API:     llm.APIOpenAIResponses,
		BaseURL: coreproviders.ChatGPTBaseURL,
		Route:   llm.ProviderRouteChatGPTPlan,
		Enabled: true,
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			setproviders.BuildReadOnlyProviderConnectionCard(a, host, prov, false, true, llm.ProviderTestResult{OK: true, LatencyMs: 42, Message: "ok"}, p, m)
			setproviders.BuildProviderTestButton(a, host, "prov-testing", true, false, llm.ProviderTestResult{}, p, m, nil)
			setproviders.BuildProviderTestFeedback(a, "prov-err", false, true, llm.ProviderTestResult{OK: false, Message: "401 unauthorized"}, p, m)
			setproviders.BuildFetchModelsButton(a, "fetch-idle", false, false, p, m, func() {})
			setproviders.BuildFetchModelsButton(a, "fetch-busy", true, false, p, m, func() {})
			setproviders.BuildModelTestButton(a, host, "mtest-idle", "openai", "gpt-5", false, false, p, m)
			setproviders.BuildModelTestButton(a, host, "mtest-busy", "openai", "gpt-5", false, true, p, m)
		})
		setproviders.BuildLegacyPlumeImportDialog(a, host, p, m)
	}, 960, 1000)
	tester.Frame()

	if _, ok := tester.Find("42ms"); !ok {
		t.Fatalf("应渲染供应商连通延迟 42ms，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("401 unauthorized"); !ok {
		t.Fatalf("应渲染失败横幅文案，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find(m.ProviderLegacyImportTitle()); !ok {
		t.Fatalf("应渲染旧版 ~/.plume 导入弹窗，texts=%v", tester.Texts())
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击导入弹窗取消按钮失败：%v", err)
	}
	a.Signals.Notify(kit.DomainOverlays)
	tester.Frame()
	if a.Settings.SettingsModels.LegacyImportModal != nil {
		t.Fatal("取消后应关闭 LegacyImportModal")
	}
	assertCleanProviderSignals(t, tester)
}

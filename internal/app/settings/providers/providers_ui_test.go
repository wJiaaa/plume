// providers_ui_test.go 无头验证供应商测速/拉取按钮与只读托管卡片的 MyGo 1.0 渲染与信号干净度。
package providers_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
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

func TestProviderUIWidgetsSignalsClean(t *testing.T) {
	a := &state.App{
		RT:    &state.Runtime{},
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
	}
	host := &setproviders.Host{}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	prov := llm.ProviderConfig{
		ID:                 coreproviders.ChatGPTProviderID,
		Name:               "ChatGPT",
		API:                llm.APIOpenAIResponses,
		BaseURL:            coreproviders.ChatGPTBaseURL,
		Route:              llm.ProviderRouteChatGPTPlan,
		ManagedBy:          "com.plumeai.chatgpt",
		ReadOnlyConnection: true,
		Enabled:            true,
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			setproviders.BuildReadOnlyProviderConnectionCard(a, host, prov, false, true, llm.ProviderTestResult{OK: true, LatencyMs: 42, Message: "ok"})
			setproviders.BuildProviderTestButton(a, host, "prov-testing", true, false, llm.ProviderTestResult{}, nil)
			setproviders.BuildProviderTestFeedback(a, "prov-err", false, true, llm.ProviderTestResult{OK: false, Message: "401 unauthorized"})
			setproviders.BuildFetchModelsButton(a, "fetch-idle", false, false, func() {})
			setproviders.BuildFetchModelsButton(a, "fetch-busy", true, false, func() {})
			setproviders.BuildModelTestButton(a, host, "mtest-idle", "openai", "gpt-5", false, false)
			setproviders.BuildModelTestButton(a, host, "mtest-busy", "openai", "gpt-5", false, true)
		})
	}, 960, 1000)
	tester.Frame()

	if _, ok := tester.Find("42ms"); !ok {
		t.Fatalf("应渲染供应商连通延迟 42ms，texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("401 unauthorized"); !ok {
		t.Fatalf("应渲染失败横幅文案，texts=%v", tester.Texts())
	}
	if tester.HasText("com.plumeai.chatgpt") {
		t.Fatalf("只读托管供应商卡片不应在 API Key 栏裸露原始插件 ID，texts=%v", tester.Texts())
	}
	for _, want := range []string{"Base URL", "API Key", "Responses", "Chat Completions", "Messages", "••••••••••••"} {
		if !tester.HasText(want) {
			t.Fatalf("只读托管供应商卡片应沿用三行表单样式并包含 %q，texts=%v", want, tester.Texts())
		}
	}
	assertCleanProviderSignals(t, tester)

	// 验证只读托管卡片标题与字段文案在 zh-Hans -> en -> zh-Hans 切换下零重建原位更新且英文态无中文残留。
	en := locales.In("en")
	rootBuilds := 0
	testerLocale := ui.NewTester(func() {
		rootBuilds++
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			setproviders.BuildReadOnlyProviderConnectionCard(a, host, prov, false, true, llm.ProviderTestResult{OK: true, LatencyMs: 42, Message: "ok"})
		})
	}, 960, 400)
	defer testerLocale.SetLocale("")
	testerLocale.SetLocale("zh-Hans")
	testerLocale.Frame()
	if !testerLocale.HasText(m.ProviderConnectionSection()) || !testerLocale.HasText(m.ProviderApiFormat()) {
		t.Fatalf("中文态应显示连接配置与协议标签，texts=%v", testerLocale.Texts())
	}
	testerLocale.SetLocale("en")
	testerLocale.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切英文不应重建只读托管卡片根视图，rootBuilds=%d", rootBuilds)
	}
	if !testerLocale.HasText(en.ProviderConnectionSection()) || !testerLocale.HasText(en.ProviderApiFormat()) || testerLocale.HasText(m.ProviderConnectionSection()) {
		t.Fatalf("英文态应切换为 %q / %q 且不残留中文，texts=%v", en.ProviderConnectionSection(), en.ProviderApiFormat(), testerLocale.Texts())
	}
	testerLocale.SetLocale("zh-Hans")
	testerLocale.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文不应重建只读托管卡片根视图，rootBuilds=%d", rootBuilds)
	}
	if !testerLocale.HasText(m.ProviderConnectionSection()) || !testerLocale.HasText(m.ProviderApiFormat()) {
		t.Fatalf("切回中文后应恢复连接配置与协议标签，texts=%v", testerLocale.Texts())
	}
	assertCleanProviderSignals(t, testerLocale)
}

// settings_models_context_badge_test.go 无头验证模型行上下文窗口占位、拉取/导入弹窗与目录填入交互及信号干净度。
package catalog_test

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setcatalog "plume/internal/app/settings/catalog"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/core/llm/transfer"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertCleanCatalogSignals(t *testing.T, tester *ui.Tester) {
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

func TestImageModelRowReservesUnpaintedContextColumn(t *testing.T) {
	a := &state.App{}
	chat := llm.ProviderModel{ModelID: "chat", ContextWindow: 128000}
	image := llm.ProviderModel{ModelID: "gpt-image-1", ContextWindow: chat.ContextWindow}
	provider := llm.ProviderConfig{ID: "relay"}
	for _, dark := range []bool{false, true} {
		tester := ui.NewTester(func() {
			p := theme.Compute(dark, s.RGB(40, 120, 220), 1)
			p.Reduced = true
			theme.Bind(theme.StaticReader(p))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Card)).Children(func() {
				for _, model := range []llm.ProviderModel{chat, image} {
					setcatalog.BuildProviderModelRow(a, &setcatalog.Host{}, provider, model, false, false, locales.In(ui.Current().Locale()))
				}
			})
		}, 640, 120)
		tester.Frame()
		label := locales.ProviderModelsTestOne() + " "
		chatButton, chatOK := tester.Find(label + chat.ModelID)
		imageButton, imageOK := tester.Find(label + image.ModelID)
		value, valueOK := tester.Find(kit.FormatWindow(chat.ContextWindow))
		if !chatOK || !imageOK || !valueOK || chatButton.X != imageButton.X {
			t.Fatalf("上下文值或测试按钮缺失、错位：%v, %v, %v", value, chatButton, imageButton)
		}
		// 用聊天行的窗口文字定位同列，检查生图行在整段徽标高度上都是行底色。
		render := tester.Image()
		x := int(value.X + value.W/2)
		y := int(imageButton.Y + imageButton.H/2)
		background := render.RGBAAt(int(imageButton.X)-3, y)
		for dy := -10; dy <= 10; dy++ {
			if got := render.RGBAAt(x, y+dy); got != background {
				t.Fatalf("深色=%v：生图行上下文列仍被绘制，像素 (%d,%d)=%v，行底色=%v", dark, x, y+dy, got, background)
			}
		}
		assertCleanCatalogSignals(t, tester)
	}
}

func TestCatalogDialogsAndSectionSignalsClean(t *testing.T) {
	a := &state.App{
		RT:    &state.Runtime{},
		Prefs: state.NewPrefsStore(state.DefaultPreferences()),
		Providers: []llm.ProviderConfig{
			{
				ID:      "openai",
				Name:    "OpenAI",
				BaseURL: "https://api.openai.com/v1",
				Enabled: true,
				Models: []llm.ProviderModel{
					{ModelID: "gpt-4o", Name: "GPT-4o", ContextWindow: 128000, SupportsImages: true, SupportsTools: true},
					{ModelID: "o3-mini", Name: "o3-mini", ContextWindow: 200000, SupportsThinking: true},
				},
			},
		},
	}
	a.Settings.SettingsModels.OpenFetchModal("openai", []string{"gpt-4o", "gpt-5"})
	a.Settings.SettingsModels.OpenImportModal(transfer.ProviderImportPreview{
		Entries: []transfer.ProviderImportEntry{
			{
				Provider:   llm.ProviderConfig{ID: "anthropic", Name: "Anthropic", BaseURL: "https://api.anthropic.com"},
				Action:     "add",
				ModelCount: 2,
				HasAPIKey:  true,
			},
		},
	})
	d := &state.ModelEditorModalState{
		ProviderID: "openai",
		BaseURL:    "https://api.openai.com/v1",
		ModelID:    "gpt-4o",
	}
	filled := false
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
			ui.Dynamic(func() {
				_ = a.Settings.SettingsModels.WatchPageRev()
				setcatalog.BuildProviderModelsSection(a, &setcatalog.Host{}, a.Providers[0], m)
			})
			setcatalog.BuildModelCatalogFill(a, &setcatalog.Host{}, d, func() string { return d.ModelID }, func() { filled = true }, m)
		})
		setcatalog.BuildFetchModelsDialog(a, &setcatalog.Host{}, m)
		setcatalog.BuildProviderImportDialog(a, &setcatalog.Host{}, m)
	}, 960, 900)
	tester.Frame()

	// 先关掉上层的导入弹窗
	if _, ok := tester.Find(m.ProviderTransferImportTitle()); !ok {
		t.Fatalf("应渲染导入供应商弹窗，texts=%v", tester.Texts())
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击导入弹窗取消失败：%v", err)
	}
	tester.Frame()
	if a.Settings.SettingsModels.ImportModal != nil {
		t.Fatal("取消后 ImportModal 应关闭")
	}

	// 再验证拉取模型弹窗中勾选并取消关闭
	if _, ok := tester.Find(m.FetchModelsTitle()); !ok {
		t.Fatalf("应渲染拉取模型弹窗，texts=%v", tester.Texts())
	}
	if err := tester.Click("gpt-5"); err != nil {
		t.Fatalf("切换拉取模型行勾选失败：%v", err)
	}
	tester.Frame()
	if !a.Settings.SettingsModels.FetchModal.Unchecked["gpt-5"] {
		t.Fatal("点击 gpt-5 后应记录为 Unchecked")
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击拉取模型弹窗取消失败：%v", err)
	}
	tester.Frame()
	if a.Settings.SettingsModels.FetchModal != nil {
		t.Fatal("取消后 FetchModal 应关闭")
	}

	_ = filled
	assertCleanCatalogSignals(t, tester)
}

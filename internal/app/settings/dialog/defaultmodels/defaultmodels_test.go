// defaultmodels_test.go 无头测试「设置 › 默认模型」页的 5 项模型渲染、互斥弹层、空态引导、禁用提示、错误暴露与双语切换。
package defaultmodels

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func sampleChatOptions() []modelpicker.Option {
	return []modelpicker.Option{
		{ID: "anthropic/claude-haiku-4-5", ModelID: "claude-haiku-4-5", Name: "Claude Haiku 4.5", Provider: "Anthropic", Window: "200K"},
		{ID: "openai/gpt-5-mini", ModelID: "gpt-5-mini", Name: "GPT-5 Mini", Provider: "OpenAI", Window: "400K"},
	}
}

func sampleImageOptions() []modelpicker.Option {
	return []modelpicker.Option{
		{ID: "openai/gpt-image-1", ModelID: "gpt-image-1", Name: "GPT Image 1", Provider: "OpenAI"},
		{ID: "google/imagen-4", ModelID: "imagen-4", Name: "Imagen 4", Provider: "Google"},
	}
}

func TestDefaultModelsPageMutuallyExclusivePickersAndErrorBanner(t *testing.T) {
	st := StateFor(nil)
	var pickedTitle, pickedImage, pickedSide string
	host := Host{
		ChatModels:         sampleChatOptions(),
		ImageModels:        sampleImageOptions(),
		DefaultChatModel:   "anthropic/claude-haiku-4-5",
		EffectiveImageHint: "GPT Image 1",
		AutoTitleEnabled:   false,
		MemoryAvailable:    true,
		MemoryAutoEnabled:  false,
		SideChatEnabled:    false,
		Reduced:            true,
		OnSelectImageModel: func(id string) { pickedImage = id },
		OnSelectTitleModel: func(id string) { pickedTitle = id },
		OnSelectMemoryModel: func(string) error {
			return errors.New("memory disk full")
		},
		OnSelectSideChatModel: func(id string) error {
			pickedSide = id
			return nil
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(20).Children(func() {
			BuildPage(c, p, m, st, host)
		})
		BuildOverlays(c, p, m, st, host)
	}, 760, 760)
	tester.Frame()

	// 验证关闭态轻提示文案均已显示，且 5 项标题齐全。
	for _, want := range []string{
		m.SettingsDefaultChatModelTitle(),
		m.SettingsImageModelTitle(),
		m.SettingsTitleModel(),
		m.SettingsMemoryModelTitle(),
		m.SettingsSideChatModelTitle(),
		m.SettingsTitleModelDisabledHint(),
		m.SettingsMemoryModelDisabledHint(),
		m.SettingsSideChatModelDisabledHint(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("默认模型页缺少预期文案 %q，texts=%v", want, tester.Texts())
		}
	}

	// 互斥展开：打开生图模型再切换为自动标题模型，前者必须自动关闭。
	st.ToggleSlot(SlotImage)
	tester.Frame()
	if st.ActiveSlot() != SlotImage || !st.HasChildOverlay() {
		t.Fatalf("预期当前展开生图模型槽位，got=%q", st.ActiveSlot())
	}
	if err := tester.Click(m.SettingsImageModelTitle() + " · Imagen 4"); err != nil {
		t.Fatalf("选择生图模型失败：%v", err)
	}
	tester.Frame()
	if pickedImage != "google/imagen-4" || st.HasChildOverlay() {
		t.Fatalf("生图模型回调与收起异常：picked=%q open=%v", pickedImage, st.HasChildOverlay())
	}

	st.ToggleSlot(SlotTitle)
	st.ToggleSlot(SlotMemory)
	tester.Frame()
	if st.Title.Open || !st.Memory.Open || st.ActiveSlot() != SlotMemory {
		t.Fatalf("切换槽位时旧弹层应关闭：titleOpen=%v memOpen=%v active=%q", st.Title.Open, st.Memory.Open, st.ActiveSlot())
	}

	// 记忆模型保存失败时必须在页面展示内联错误横幅。
	if err := tester.Click(m.SettingsMemoryModelTitle() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("点击记忆整理模型选项失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("memory disk full") {
		t.Fatalf("保存失败后应展示内联错误横幅，texts=%v", tester.Texts())
	}

	// 成功选择其他项应清除旧错误横幅。
	st.ToggleSlot(SlotTitle)
	tester.Frame()
	if err := tester.Click(m.SettingsTitleModel() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("选择自动标题模型失败：%v", err)
	}
	tester.Frame()
	if pickedTitle != "openai/gpt-5-mini" || st.ActionError != "" {
		t.Fatalf("选择自动标题模型后应写回并清空错误：picked=%q err=%q", pickedTitle, st.ActionError)
	}

	st.ToggleSlot(SlotSideChat)
	tester.Frame()
	if err := tester.Click(m.SettingsSideChatModelTitle() + " · Claude Haiku 4.5"); err != nil {
		t.Fatalf("选择侧边聊天默认模型失败：%v", err)
	}
	tester.Frame()
	if pickedSide != "anthropic/claude-haiku-4-5" {
		t.Fatalf("侧边聊天模型回调异常：got=%q", pickedSide)
	}
}

func TestDefaultModelsEmptyStatesAndEnglishLocale(t *testing.T) {
	st := StateFor(nil)
	openedModels := 0
	host := Host{
		Reduced:              true,
		MemoryAvailable:      false,
		OnOpenModelsSettings: func() { openedModels++ },
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("en")

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		ui.Column(c).FillWidth().Padding(20).Children(func() {
			BuildPage(c, p, m, st, host)
		})
	}, 760, 720)
	tester.SetLocale("en")
	tester.Frame()

	for _, want := range []string{
		m.SettingsNavDefaultModels(),
		m.SettingsDefaultChatModelNone(),
		m.SettingsImageModelNone(),
		m.SettingsMemoryModelUnavailable(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("English empty state missing %q, texts=%v", want, tester.Texts())
		}
	}

	if err := tester.Click(m.SettingsDefaultModelsOpenProviders()); err != nil {
		t.Fatalf("点击空态前往模型设置按钮失败：%v", err)
	}
	tester.Frame()
	if openedModels != 1 {
		t.Fatalf("点击前往模型设置应触发回调，got=%d", openedModels)
	}
}

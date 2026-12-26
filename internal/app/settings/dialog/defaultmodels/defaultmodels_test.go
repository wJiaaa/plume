// defaultmodels_test.go 无头测试「设置 › 默认模型」页的 5 项模型渲染、互斥弹层、响应式回显、
// 空态引导、禁用提示、错误暴露、卸载重挂载同步与双语切换。
package defaultmodels

import (
	"errors"
	"testing"

	s "github.com/egoist/mygo/style"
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

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现视图/绑定内写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestDefaultModelsPageMutuallyExclusivePickersAndErrorBanner(t *testing.T) {
	st := NewState()
	chatModelSig := ui.NewSignal("anthropic/claude-haiku-4-5")
	imageModelSig := ui.NewSignal("")
	titleModelSig := ui.NewSignal("")
	memoryModelSig := ui.NewSignal("")
	sideModelSig := ui.NewSignal("")
	var pickedChat, pickedTitle, pickedImage, pickedSide string
	host := Host{
		ChatModels:         sampleChatOptions,
		ImageModels:        sampleImageOptions,
		DefaultChatModel:   chatModelSig.Get,
		DefaultImageModel:  imageModelSig.Get,
		TitleModel:         titleModelSig.Get,
		MemoryModel:        memoryModelSig.Get,
		SideChatModel:      sideModelSig.Get,
		EffectiveImageHint: func() string { return "GPT Image 1" },
		AutoTitleEnabled:   func() bool { return false },
		MemoryAvailable:    func() bool { return true },
		MemoryAutoEnabled:  func() bool { return false },
		SideChatEnabled:    func() bool { return false },
		Reduced:            func() bool { return true },
		OnSelectChatModel: func(id string) {
			pickedChat = id
			chatModelSig.Set(id)
		},
		OnSelectImageModel: func(id string) {
			pickedImage = id
			imageModelSig.Set(id)
		},
		OnSelectTitleModel: func(id string) {
			pickedTitle = id
			titleModelSig.Set(id)
		},
		OnSelectMemoryModel: func(string) error {
			return errors.New("memory disk full")
		},
		OnSelectSideChatModel: func(id string) error {
			pickedSide = id
			sideModelSig.Set(id)
			return nil
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
			BuildPage(st, host)
		})
		BuildOverlays(st, host)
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

	// 点击触发器展开默认对话模型弹层并切换到 GPT-5 Mini，验证触发按钮实时回显。
	if err := tester.Click(m.SettingsDefaultChatModelTitle()); err != nil {
		t.Fatalf("点击默认对话模型触发器失败：%v", err)
	}
	tester.Frame()
	if st.ActiveSlot() != SlotChat || !st.HasChildOverlay() {
		t.Fatalf("预期展开默认对话模型槽位，got=%q", st.ActiveSlot())
	}
	if err := tester.Click(m.SettingsDefaultChatModelTitle() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("选择默认对话模型失败：%v", err)
	}
	tester.Frame()
	if pickedChat != "openai/gpt-5-mini" || st.HasChildOverlay() {
		t.Fatalf("默认对话模型回调与收起异常：picked=%q open=%v", pickedChat, st.HasChildOverlay())
	}
	if !tester.HasText("GPT-5 Mini") {
		t.Fatalf("选中默认对话模型后触发按钮应实时回显 GPT-5 Mini，texts=%v", tester.Texts())
	}

	// 互斥展开：打开生图模型再选 Imagen 4，验证回调与触发按钮实时更新。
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
	if !tester.HasText("Imagen 4") {
		t.Fatalf("选中生图模型后触发按钮应实时回显 Imagen 4，texts=%v", tester.Texts())
	}

	// 互斥展开：打开自动标题模型再切换为记忆整理模型，前者必须自动关闭。
	st.ToggleSlot(SlotTitle)
	st.ToggleSlot(SlotMemory)
	tester.Frame()
	if st.Title.IsOpen() || !st.Memory.IsOpen() || st.ActiveSlot() != SlotMemory {
		t.Fatalf("切换槽位时旧弹层应关闭：titleOpen=%v memOpen=%v active=%q", st.Title.IsOpen(), st.Memory.IsOpen(), st.ActiveSlot())
	}

	// 记忆模型保存失败时必须在页面展示内联错误横幅，且不篡改已保存记忆模型。
	if err := tester.Click(m.SettingsMemoryModelTitle() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("点击记忆整理模型选项失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("memory disk full") {
		t.Fatalf("保存失败后应展示内联错误横幅，texts=%v", tester.Texts())
	}
	if memoryModelSig.Peek() != "" || st.MemoryModel != "" {
		t.Fatalf("保存失败后不应覆写 MemoryModel，sig=%q cached=%q", memoryModelSig.Peek(), st.MemoryModel)
	}

	// 成功选择自动标题模型应写回配置、更新触发器回显并清除旧错误横幅。
	st.ToggleSlot(SlotTitle)
	tester.Frame()
	if !tester.HasText(m.SettingsTitleModelFollow()) {
		t.Fatalf("自动标题模型弹层缺少跟随默认项 %q，texts=%v", m.SettingsTitleModelFollow(), tester.Texts())
	}
	if err := tester.Click(m.SettingsTitleModel() + " · GPT-5 Mini"); err != nil {
		t.Fatalf("选择自动标题模型失败：%v", err)
	}
	tester.Frame()
	if pickedTitle != "openai/gpt-5-mini" || st.ActionError() != "" {
		t.Fatalf("选择自动标题模型后应写回并清空错误：picked=%q err=%q", pickedTitle, st.ActionError())
	}
	if tester.HasText("memory disk full") {
		t.Fatalf("清空错误后横幅应消失，texts=%v", tester.Texts())
	}

	// 选择侧边聊天默认模型。
	st.ToggleSlot(SlotSideChat)
	tester.Frame()
	if err := tester.Click(m.SettingsSideChatModelTitle() + " · Claude Haiku 4.5"); err != nil {
		t.Fatalf("选择侧边聊天默认模型失败：%v", err)
	}
	tester.Frame()
	if pickedSide != "anthropic/claude-haiku-4-5" {
		t.Fatalf("侧边聊天模型回调异常：got=%q", pickedSide)
	}

	// 验证 ResetOverlays 同步收起子浮层并清理错误横幅。
	st.SetActionError("temporary error")
	st.ToggleSlot(SlotChat)
	tester.Frame()
	if !tester.HasText("temporary error") || !st.HasChildOverlay() {
		t.Fatalf("预期展示临时错误与展开弹层，open=%v texts=%v", st.HasChildOverlay(), tester.Texts())
	}
	st.ResetOverlays()
	tester.Frame()
	if st.HasChildOverlay() || st.ActionError() != "" || tester.HasText("temporary error") {
		t.Fatalf("ResetOverlays 后应关闭弹层并清空错误：open=%v err=%q", st.HasChildOverlay(), st.ActionError())
	}

	assertCleanReactive(t, tester)
}

func TestDefaultModelsEmptyStatesAndEnglishLocale(t *testing.T) {
	st := NewState()
	openedModels := 0
	host := Host{
		Reduced:              func() bool { return true },
		MemoryAvailable:      func() bool { return false },
		OnOpenModelsSettings: func() { openedModels++ },
	}
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("en")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
			BuildPage(st, host)
		})
	}, 760, 720)
	defer tester.SetLocale("")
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

	assertCleanReactive(t, tester)
}

func TestDefaultModelsUnmountRemountAndReactiveHost(t *testing.T) {
	st := NewState()
	mounted := ui.NewSignal(true)
	chatModelSig := ui.NewSignal("anthropic/claude-haiku-4-5")
	imageModelSig := ui.NewSignal("")
	curHost := Host{
		ChatModels:        sampleChatOptions,
		ImageModels:       sampleImageOptions,
		DefaultChatModel:  chatModelSig.Get,
		DefaultImageModel: imageModelSig.Get,
		MemoryAvailable:   func() bool { return true },
		Reduced:           func() bool { return true },
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Show(mounted.Get, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
				BuildPage(st, curHost)
			})
			BuildOverlays(st, curHost)
		})
	}, 760, 760)
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText("Claude Haiku 4.5") {
		t.Fatalf("首次挂载应展示默认对话模型 Claude Haiku 4.5，texts=%v", tester.Texts())
	}

	// 挂载期间直接更新宿主信号与错误提示信号，视图应零重建实时刷新。
	chatModelSig.Set("openai/gpt-5-mini")
	st.SetActionError("sync warning")
	tester.Frame()
	if !tester.HasText("GPT-5 Mini") || !tester.HasText("sync warning") {
		t.Fatalf("更新宿主信号与错误提示后应实时更新视图，texts=%v", tester.Texts())
	}

	// 模拟切换离开再重新进入设置页：重挂载后拾取最新宿主信号与清空后的错误。
	st.ResetOverlays()
	mounted.Set(false)
	tester.Frame()
	chatModelSig.Set("anthropic/claude-haiku-4-5")
	imageModelSig.Set("google/imagen-4")
	mounted.Set(true)
	tester.Frame()
	if !tester.HasText("Claude Haiku 4.5") || !tester.HasText("Imagen 4") {
		t.Fatalf("重挂载后应拾取最新 Host 配置，texts=%v", tester.Texts())
	}
	if tester.HasText("sync warning") {
		t.Fatalf("ResetOverlays 后重挂载不应残留旧错误横幅，texts=%v", tester.Texts())
	}

	assertCleanReactive(t, tester)
}

func TestDefaultModelsDynamicOptionsAndLocaleRefresh(t *testing.T) {
	st := NewState()
	rev := ui.NewSignal(uint64(0))
	chatOpts := sampleChatOptions()
	imgOpts := sampleImageOptions()
	selectedChatSig := ui.NewSignal("anthropic/claude-haiku-4-5")

	host := Host{
		ChatModels: func() []modelpicker.Option {
			_ = rev.Get()
			return chatOpts
		},
		ImageModels: func() []modelpicker.Option {
			_ = rev.Get()
			return imgOpts
		},
		DefaultChatModel:      selectedChatSig.Get,
		EffectiveImageHint:    func() string { return "GPT Image 1" },
		AutoTitleEnabled:      func() bool { return true },
		MemoryAvailable:       func() bool { return true },
		MemoryAutoEnabled:     func() bool { return true },
		SideChatEnabled:       func() bool { return true },
		Reduced:               func() bool { return true },
		OnSelectChatModel:     func(id string) { selectedChatSig.Set(id) },
		OnSelectImageModel:    func(string) {},
		OnSelectTitleModel:    func(string) {},
		OnSelectMemoryModel:   func(string) error { return nil },
		OnSelectSideChatModel: func(string) error { return nil },
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
			BuildPage(st, host)
		})
		BuildOverlays(st, host)
	}, 760, 760)
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 打开默认聊天模型下拉，初始仅包含 2 个模型，不包含新增模型。
	if err := tester.Click("Claude Haiku 4.5"); err != nil {
		t.Fatalf("打开默认对话模型选择器失败：%v", err)
	}
	tester.Frame()
	if !tester.HasText("GPT-5 Mini") {
		t.Fatalf("下拉弹层应展示初始模型 GPT-5 Mini，texts=%q", tester.Texts())
	}
	if tester.HasText("DeepSeek V4") {
		t.Fatalf("新增前不应展示 DeepSeek V4，texts=%q", tester.Texts())
	}

	// 2. 运行期新增模型并触发信号刷新（不重挂载页面），下拉列表应即时出现新模型。
	chatOpts = append(chatOpts, modelpicker.Option{
		ID: "deepseek/deepseek-v4", ModelID: "deepseek-v4", Name: "DeepSeek V4", Provider: "DeepSeek", Window: "128K",
	})
	rev.Set(rev.Peek() + 1)
	tester.Frame()
	if !tester.HasText("DeepSeek V4") {
		t.Fatalf("新增模型后默认模型弹层未即时刷新，texts=%q", tester.Texts())
	}

	// 关闭聊天模型下拉。
	st.ResetOverlays()
	tester.Frame()

	// 3. 切换窗口语言至英文（不重挂载页面），页面与下拉跟随默认文案均应即时切换为英文。
	tester.SetLocale("en")
	tester.Frame()
	en := locales.In("en")
	if !tester.HasText(en.SettingsNavDefaultModels()) {
		t.Fatalf("切英文后标题应刷新为 %q，texts=%q", en.SettingsNavDefaultModels(), tester.Texts())
	}
	if !tester.HasText(en.SettingsTitleModelFollow()) {
		t.Fatalf("切英文后跟随默认标签应刷新为 %q，texts=%q", en.SettingsTitleModelFollow(), tester.Texts())
	}

	assertCleanReactive(t, tester)
}

func TestDefaultChatModelIntegratedEffortFooter(t *testing.T) {
	st := NewState()
	effortSig := ui.NewSignal("medium")
	var savedEffort string
	host := Host{
		ChatModels:       sampleChatOptions,
		ImageModels:      sampleImageOptions,
		DefaultChatModel: func() string { return "openai/gpt-5-mini" },
		Reduced:          func() bool { return true },
		ChatThinkingOptions: func() []modelpicker.EffortOption {
			return []modelpicker.EffortOption{
				{ID: "low", Label: func() string { return "低" }},
				{ID: "medium", Label: func() string { return "中" }},
				{ID: "high", Label: func() string { return "高" }},
			}
		},
		ChatThinkingEffort: effortSig.Get,
		OnSelectChatEffort: func(id string) {
			savedEffort = id
			effortSig.Set(id)
		},
	}

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(20)).Children(func() {
			BuildPage(st, host)
		})
		BuildOverlays(st, host)
	}, 760, 640)
	defer tt.Close()

	tt.Frame()
	if err := tt.Click(m.SettingsDefaultChatModelTitle()); err != nil {
		t.Fatalf("打开默认对话模型弹层失败：%v", err)
	}
	tt.Frame()
	if err := tt.Click("高"); err != nil {
		t.Fatalf("在默认对话模型弹层底部点击「高」失败：%v", err)
	}
	tt.Frame()
	if savedEffort != "high" || !st.HasChildOverlay() {
		t.Fatalf("切换默认推理强度后应保存 high 且保持弹层展开：saved=%q open=%v", savedEffort, st.HasChildOverlay())
	}
	assertCleanReactive(t, tt)
}

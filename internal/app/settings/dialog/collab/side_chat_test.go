// side_chat_test.go 验证侧边聊天设置页的跟随主会话模型、选择器弹出、错误回滚重试及主题/语言热切。
package collab

import (
	"errors"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newSideChatTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func clickSideChatSwitchByLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click switch %q: %v", label, err)
	}
	tt.Frame()
}

func TestSideChatSettingsFollowMainModelAndPicker(t *testing.T) {
	savedModel := ""
	savedConfirm := true
	models := []kit.ModelPickerOption{
		{ID: "claude-sonnet-4", Name: "Claude Sonnet 4", Provider: "Anthropic"},
		{ID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	}

	palSig := ui.NewSignal(newSideChatTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildSideChatPage(SideChatHost{
				KeyPrefix:       "sc-set",
				Models:          func() []kit.ModelPickerOption { return models },
				DefaultModel:    func() string { return savedModel },
				SetDefaultModel: func(id string) error { savedModel = id; return nil },
				ConfirmCloseTab: func() bool { return savedConfirm },
				SetConfirmCloseTab: func(confirm bool) error {
					savedConfirm = confirm
					return nil
				},
			})
		})
	}, 640, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	// 触发器文案必须显式展示「跟随主会话」，不得退化为通用「跟随默认模型」。
	if !slices.Contains(tt.Texts(), zh.SettingsSideChatModelFollow()) {
		t.Fatalf("expected %q in rendered texts, got %q", zh.SettingsSideChatModelFollow(), tt.Texts())
	}
	if slices.Contains(tt.Texts(), zh.SettingsMemoryModelFollow()) {
		t.Fatalf("must not degrade to generic default model label %q", zh.SettingsMemoryModelFollow())
	}

	// 通过无障碍标签展开模型选择器并选中具体模型。
	if err := tt.Click(zh.SettingsSideChatModelTitle()); err != nil {
		t.Fatalf("open model picker: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Texts(), "Claude Sonnet 4") {
		t.Fatalf("expected model picker popover opened, texts=%q", tt.Texts())
	}
	if err := tt.Click("Claude Sonnet 4"); err != nil {
		t.Fatalf("select model option: %v", err)
	}
	tt.Frame()
	if savedModel != "claude-sonnet-4" {
		t.Fatalf("expected savedModel=claude-sonnet-4, got %q", savedModel)
	}
	if !slices.Contains(tt.Texts(), zh.SideChatSettingsSavedNotice()) {
		t.Fatalf("expected saved feedback banner visible, texts=%q", tt.Texts())
	}

	// 打开跟随主会话会清空持久化值并记住上次自定义模型；再关闭则恢复记住的模型。
	clickSideChatSwitchByLabel(t, tt, zh.SettingsSideChatModelFollow())
	if savedModel != "" {
		t.Fatalf("expected savedModel reset to empty when toggling follow ON, got %q", savedModel)
	}
	clickSideChatSwitchByLabel(t, tt, zh.SettingsSideChatModelFollow())
	if savedModel != "claude-sonnet-4" {
		t.Fatalf("expected remembered custom model restored, got %q", savedModel)
	}

	// 语言与主题热切应原位更新且无响应式异常。
	tt.SetLocale("en")
	palSig.Set(newSideChatTestPalette(true))
	tt.Frame()
	if !slices.Contains(tt.Texts(), locales.In("en").SettingsSideChatModelFollow()) {
		t.Fatalf("expected English follow-main label after locale switch, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestSideChatSettingsFollowOffWithoutCustomOpensPicker(t *testing.T) {
	savedModel := ""
	models := []kit.ModelPickerOption{
		{ID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	}
	palSig := ui.NewSignal(newSideChatTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildSideChatPage(SideChatHost{
				KeyPrefix:       "sc-open",
				Models:          func() []kit.ModelPickerOption { return models },
				DefaultModel:    func() string { return savedModel },
				SetDefaultModel: func(id string) error { savedModel = id; return nil },
			})
		})
	}, 640, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 尚无自定义模型时关闭「跟随主会话」，开关应回弹并展开模型选择器。
	clickSideChatSwitchByLabel(t, tt, locales.In("zh-Hans").SettingsSideChatModelFollow())
	if savedModel != "" {
		t.Fatalf("expected savedModel unchanged before picking model, got %q", savedModel)
	}
	if !slices.Contains(tt.Texts(), "GPT-5") {
		t.Fatalf("expected model picker popover opened programmatically, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestSideChatSettingsConfirmCloseRollbackAndRetry(t *testing.T) {
	confirmVal := true
	failNext := true

	palSig := ui.NewSignal(newSideChatTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildSideChatPage(SideChatHost{
				KeyPrefix:       "sc-err",
				ConfirmCloseTab: func() bool { return confirmVal },
				SetConfirmCloseTab: func(confirm bool) error {
					if failNext {
						return errors.New("disk write denied")
					}
					confirmVal = confirm
					return nil
				},
			})
		})
	}, 640, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("en")
	tt.Frame()

	en := locales.In("en")
	clickSideChatSwitchByLabel(t, tt, en.SideChatSettingsConfirmCloseLabel())
	if !confirmVal {
		t.Fatalf("expected confirmVal unchanged on error")
	}
	joined := strings.Join(tt.Texts(), " | ")
	if !strings.Contains(joined, "disk write denied") {
		t.Fatalf("expected error banner with failure reason, texts=%q", joined)
	}

	failNext = false
	if err := tt.Click(en.CommonRetry()); err != nil {
		t.Fatalf("click retry button: %v", err)
	}
	tt.Frame()
	if confirmVal {
		t.Fatalf("expected confirmVal updated to false after retry")
	}
	if !slices.Contains(tt.Texts(), en.SideChatSettingsSavedNotice()) {
		t.Fatalf("expected saved banner after retry, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}

func TestSideChatSettingsStateOverlayGuardAndReset(t *testing.T) {
	st := &SideChatState{}
	models := []kit.ModelPickerOption{
		{ID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	}
	palSig := ui.NewSignal(newSideChatTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildSideChatPage(SideChatHost{
				KeyPrefix: "sc-guard",
				State:     st,
				Models:    func() []kit.ModelPickerOption { return models },
			})
		})
	}, 640, 560)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	if st.HasChildOverlay() {
		t.Fatal("initial SideChatState.HasChildOverlay must be false")
	}
	zh := locales.In("zh-Hans")
	if err := tt.Click(zh.SettingsSideChatModelTitle()); err != nil {
		t.Fatalf("open model picker: %v", err)
	}
	tt.Frame()
	if !st.HasChildOverlay() {
		t.Fatal("opening model picker must mark SideChatState.HasChildOverlay true")
	}
	st.ResetOverlays()
	tt.Frame()
	if st.HasChildOverlay() {
		t.Fatal("ResetOverlays must close model picker and clear HasChildOverlay")
	}
	assertCleanReactive(t, tt)
}

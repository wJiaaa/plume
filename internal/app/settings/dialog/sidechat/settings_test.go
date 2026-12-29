package sidechat

import (
	"errors"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newTestPalette(dark bool) theme.Palette {
	p := theme.Compute(dark, theme.AccentBlue, 0.5)
	p.Reduced = true
	return p
}

func assertTreeClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("unexpected untracked reads: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("unexpected owned writes: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("unexpected static effects: %v", got)
	}
}

func clickSwitchByLabel(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click switch %q: %v", label, err)
	}
	tt.Frame()
}

func TestSideChatSettingsFollowMainModelAndPicker(t *testing.T) {
	savedModel := ""
	savedConfirm := true
	models := []modelpicker.Option{
		{ID: "claude-sonnet-4", Name: "Claude Sonnet 4", Provider: "Anthropic"},
		{ID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	}

	palSig := ui.NewSignal(newTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildPage(Host{
				KeyPrefix:       "sc-set",
				Models:          func() []modelpicker.Option { return models },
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
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	zh := locales.In("zh-Hans")
	// Trigger must explicitly show "跟随主会话" rather than generic "跟随默认模型".
	if !slices.Contains(tt.Texts(), zh.SettingsSideChatModelFollow()) {
		t.Fatalf("expected %q in rendered texts, got %q", zh.SettingsSideChatModelFollow(), tt.Texts())
	}
	if slices.Contains(tt.Texts(), zh.SettingsMemoryModelFollow()) {
		t.Fatalf("must not degrade to generic default model label %q", zh.SettingsMemoryModelFollow())
	}

	// Open model picker via its accessible label and pick a concrete model.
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

	// Toggle Follow Main ON -> resets to "" while remembering last custom model; toggle OFF -> restores remembered model.
	clickSwitchByLabel(t, tt, zh.SettingsSideChatModelFollow())
	if savedModel != "" {
		t.Fatalf("expected savedModel reset to empty when toggling follow ON, got %q", savedModel)
	}
	clickSwitchByLabel(t, tt, zh.SettingsSideChatModelFollow())
	if savedModel != "claude-sonnet-4" {
		t.Fatalf("expected remembered custom model restored, got %q", savedModel)
	}

	// Locale hot-switch and theme hot-switch update labels cleanly without rebuild faults.
	tt.SetLocale("en")
	palSig.Set(newTestPalette(true))
	tt.Frame()
	if !slices.Contains(tt.Texts(), locales.In("en").SettingsSideChatModelFollow()) {
		t.Fatalf("expected English follow-main label after locale switch, texts=%q", tt.Texts())
	}
	assertTreeClean(t, tt)
}

func TestSideChatSettingsFollowOffWithoutCustomOpensPicker(t *testing.T) {
	savedModel := ""
	models := []modelpicker.Option{
		{ID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	}
	palSig := ui.NewSignal(newTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildPage(Host{
				KeyPrefix:       "sc-open",
				Models:          func() []modelpicker.Option { return models },
				DefaultModel:    func() string { return savedModel },
				SetDefaultModel: func(id string) error { savedModel = id; return nil },
			})
		})
	}, 640, 560)
	defer tt.Close()
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// Toggling Follow Main OFF without any custom model rebounds switch ON and opens the picker popover.
	clickSwitchByLabel(t, tt, locales.In("zh-Hans").SettingsSideChatModelFollow())
	if savedModel != "" {
		t.Fatalf("expected savedModel unchanged before picking model, got %q", savedModel)
	}
	if !slices.Contains(tt.Texts(), "GPT-5") {
		t.Fatalf("expected model picker popover opened programmatically, texts=%q", tt.Texts())
	}
	assertTreeClean(t, tt)
}

func TestSideChatSettingsConfirmCloseRollbackAndDisabled(t *testing.T) {
	confirmVal := true
	failNext := true
	enabled := true
	var refreshFn func()

	palSig := ui.NewSignal(newTestPalette(false))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			BuildPage(Host{
				KeyPrefix:       "sc-err",
				ConfirmCloseTab: func() bool { return confirmVal },
				SetConfirmCloseTab: func(confirm bool) error {
					if failNext {
						return errors.New("disk write denied")
					}
					confirmVal = confirm
					return nil
				},
				ModuleEnabled: func() bool { return enabled },
				WatchPrefs: func(_ *ui.Context, fn func()) func() {
					refreshFn = fn
					return func() { refreshFn = nil }
				},
			})
		})
	}, 640, 560)
	defer tt.Close()
	tt.SetLocale("en")
	tt.Frame()

	en := locales.In("en")
	clickSwitchByLabel(t, tt, en.SideChatSettingsConfirmCloseLabel())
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

	enabled = false
	if refreshFn != nil {
		refreshFn()
		tt.Frame()
	}
	if !slices.Contains(tt.Texts(), en.SettingsSideChatModelDisabledHint()) {
		t.Fatalf("expected disabled hint banner when module disabled, texts=%q", tt.Texts())
	}
	assertTreeClean(t, tt)
}

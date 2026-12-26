// locale_roundtrip_test.go 验证个性化设置页与预设编辑弹窗在中文→英文→中文热切换时零重建原位更新并保留未保存草稿。
package personalization

import (
	"errors"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestPersonalizationLocaleRoundTrip(t *testing.T) {
	store := prompt.NewPresetStore(t.TempDir(), nil)
	st := NewState()
	savedInstSig := ui.NewSignal("")
	selectedToneSig := ui.NewSignal(prompt.ToneFriendly)

	host := Host{
		ReadGlobalInstructions: savedInstSig.Get,
		ReadTone:               selectedToneSig.Get,
		Reduced:                true,
		LoadPresets:            func() prompt.PresetsView { return store.View() },
		SaveInstructions: func(text string) error {
			savedInstSig.Set(text)
			return nil
		},
		SelectTone:   func(tn prompt.Tone) { selectedToneSig.Set(tn) },
		SelectPreset: func(id string) error { return store.Select(id) },
		SavePreset:   func(in prompt.SavePresetInput) (prompt.PresetItem, error) { return store.Save(in) },
		ResetPreset:  func(id string) error { return store.Reset(id) },
		RemovePreset: func(id string) error { return store.Remove(id) },
	}
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, s.Hex("#3B82F6"), 0)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 860, 820)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	instHandleBefore := st.InstructionsHandle
	if !instHandleBefore.Valid() {
		t.Fatal("全局指令输入框句柄应有效")
	}
	st.InstructionsDraft = "Keep answers crisp."
	st.OpenNewEditor()
	st.Editor.Name = "Draft Preset"
	st.Editor.Identity = "You are a concise reviewer."
	st.Notify()
	tt.Frame()

	zhWanted := []string{
		zh.SettingsNavPersonalization(),
		zh.PersonalizationToneTitle(),
		zh.PromptPresetNewTitle(),
		zh.PromptPresetNameLabel(),
		zh.CommonSave(),
	}
	enWanted := []string{
		en.SettingsNavPersonalization(),
		en.PersonalizationToneTitle(),
		en.PromptPresetNewTitle(),
		en.PromptPresetNameLabel(),
		en.CommonSave(),
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("初始中文态个性化页缺少词条 %q，texts=%v", want, tt.Texts())
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发个性化页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if st.InstructionsHandle != instHandleBefore || st.InstructionsDraft != "Keep answers crisp." {
		t.Fatalf("切换英文后全局指令输入框实例或草稿丢失：sameHandle=%v draft=%q",
			st.InstructionsHandle == instHandleBefore, st.InstructionsDraft)
	}
	if st.Editor == nil || st.Editor.Name != "Draft Preset" || st.Editor.Identity != "You are a concise reviewer." {
		t.Fatalf("切换英文后预设编辑弹窗被关闭或草稿丢失：editor=%+v", st.Editor)
	}
	for _, want := range enWanted {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新词条 %q，texts=%v", want, tt.Texts())
		}
	}
	for _, stale := range zhWanted {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q", stale)
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发个性化页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if st.InstructionsHandle != instHandleBefore || st.Editor == nil || st.Editor.Name != "Draft Preset" {
		t.Fatalf("切回中文后输入框或预设编辑草稿丢失")
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复词条 %q", want)
		}
	}

	assertNoReactiveIssues(t, tt)
}

func TestPersonalizationPresetsErrorBannerUpdatesOnLocaleSwitch(t *testing.T) {
	store := prompt.NewPresetStore(t.TempDir(), nil)
	st := NewState()
	const rawErr = "disk full"

	host := Host{
		ReadTone:    func() prompt.Tone { return prompt.ToneFriendly },
		Reduced:     true,
		LoadPresets: func() prompt.PresetsView { return store.View() },
		SelectPreset: func(string) error {
			return errors.New(rawErr)
		},
	}
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, s.Hex("#3B82F6"), 0)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 860, 820)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 点击未选中的另一套预设触发 SelectPreset 失败：状态仅存原始原因，渲染期按当前语言格式化前缀。
	var other prompt.PresetItem
	for _, item := range st.PresetsView.Presets {
		if item.ID != st.PresetsView.Selected {
			other = item
			break
		}
	}
	if other.ID == "" {
		t.Fatal("预期至少存在一套未选中的内置预设")
	}
	if err := tt.Click(presetDisplayName(other)); err != nil {
		t.Fatalf("点击未选中预设失败：%v", err)
	}
	tt.Frame()

	if st.PresetsError != rawErr {
		t.Fatalf("PresetsError 应仅存储原始错误原因 %q，实际=%q", rawErr, st.PresetsError)
	}
	wantZH := zh.PromptPresetActionFailed(rawErr)
	wantEN := en.PromptPresetActionFailed(rawErr)
	if !tt.HasText(wantZH) {
		t.Fatalf("中文态应渲染本地化错误横幅 %q，实际 texts=%v", wantZH, tt.Texts())
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切语言不应重建页面：rootBuilds=%d", rootBuilds)
	}
	if !tt.HasText(wantEN) || tt.HasText(wantZH) {
		t.Fatalf("切英文后错误横幅前缀应原位更新为 %q，实际 texts=%v", wantEN, tt.Texts())
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if !tt.HasText(wantZH) {
		t.Fatalf("切回中文后错误横幅前缀应恢复为 %q，实际 texts=%v", wantZH, tt.Texts())
	}

	assertNoReactiveIssues(t, tt)
}

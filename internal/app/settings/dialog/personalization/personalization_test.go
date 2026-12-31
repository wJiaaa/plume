// personalization_test.go 无头验证个性化设置页的三段渲染、全局指令保存、预设草稿保留与取消原地确认。
package personalization

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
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

func TestPersonalizationPageAndEditorDraftLifecycle(t *testing.T) {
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

	m := locales.In("zh")
	p := theme.Compute(false, s.Hex("#3B82F6"), 0)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 800, 720)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")

	tester.Frame()
	if !st.PresetsLoaded || len(st.PresetsView.Presets) != 2 {
		t.Fatalf("应加载 2 套内置预设，got=%+v", st.PresetsView)
	}

	// 1. 点击「新建一套」，填写草稿后模拟 Esc/遮罩关闭 -> 草稿保留 -> 重开自动恢复。
	if err := tester.Click(m.PromptPresetCreate()); err != nil {
		t.Fatalf("点击新建一套失败: %v", err)
	}
	tester.Frame()
	if st.Editor == nil {
		t.Fatalf("点击新建一套后应打开编辑器弹窗")
	}
	st.Editor.Name = "My Custom"
	st.Editor.Identity = "You are My Custom Agent."
	st.StashEditorDraft()
	st.closeEditor()
	tester.Frame()

	st.OpenNewEditor()
	if st.Editor.Name != "My Custom" || st.Editor.Identity != "You are My Custom Agent." {
		t.Fatalf("重开同一新建弹窗应恢复未保存草稿，got=%+v", st.Editor)
	}

	// 2. 点击取消应进入原地放弃确认态，点放弃清空草稿。
	tester.Frame()
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	tester.Frame()
	if st.Editor == nil || !st.Editor.ConfirmCancel {
		t.Fatalf("有未保存改动点取消应切为底栏原地放弃确认")
	}
	if err := tester.Click(m.PromptPresetDiscard()); err != nil {
		t.Fatalf("点击放弃失败: %v", err)
	}
	tester.Frame()
	if st.Editor != nil || len(st.Drafts) != 0 {
		t.Fatalf("确认放弃后应关闭弹窗并清空草稿")
	}

	// 3. 保存全局自定义指令：进入 2 秒「已保存」反馈并在超时后自动回落。
	st.InstructionsDraft = "Always reply concisely."
	st.Notify()
	tester.Frame()
	if err := tester.Click(m.CommonSave()); err != nil {
		t.Fatalf("点击保存指令失败: %v", err)
	}
	tester.Frame()
	if savedInstSig.Peek() != "Always reply concisely." {
		t.Fatalf("SaveInstructions 未写入期望值，got=%q", savedInstSig.Peek())
	}
	if !tester.HasText(m.CommonSaved()) {
		t.Fatalf("保存后应展示已保存反馈 %q，实际=%q", m.CommonSaved(), tester.Texts())
	}
	tester.Advance(savedFeedbackDuration + 50*time.Millisecond)
	tester.Frame()
	if tester.HasText(m.CommonSaved()) {
		t.Fatalf("2 秒后已保存反馈应自动回落，实际=%q", tester.Texts())
	}

	// 4. 语气下拉选择切换。
	if err := tester.Click(m.PersonalizationToneTitle()); err != nil {
		t.Fatalf("点击语气下拉失败: %v", err)
	}
	tester.Frame()
	if !st.ToneMenuOpen {
		t.Fatal("点击语气选择框后应打开下拉菜单")
	}
	if err := tester.Click(m.ToneTerse()); err != nil {
		t.Fatalf("选择精炼语气失败: %v", err)
	}
	tester.Frame()
	if st.ToneMenuOpen || selectedToneSig.Peek() != prompt.ToneConcise {
		t.Fatalf("选择语气后状态异常：open=%v tone=%q", st.ToneMenuOpen, selectedToneSig.Peek())
	}

	assertNoReactiveIssues(t, tester)
}

func TestPersonalizationEditorScrollsAndKeepsFooterVisibleInShortViewport(t *testing.T) {
	store := prompt.NewPresetStore(t.TempDir(), nil)
	st := NewState()
	host := Host{
		ReadTone:     func() prompt.Tone { return prompt.ToneFriendly },
		Reduced:      true,
		LoadPresets:  func() prompt.PresetsView { return store.View() },
		SavePreset:   func(in prompt.SavePresetInput) (prompt.PresetItem, error) { return store.Save(in) },
		ResetPreset:  func(id string) error { return store.Reset(id) },
		RemovePreset: func(id string) error { return store.Remove(id) },
	}
	m := locales.In("zh")
	p := theme.Compute(false, s.Hex("#3B82F6"), 0)

	// 440px 矮视口下打开 640px 预设编辑弹窗：中间表单必须包在滚动容器内，底栏保存/取消按钮保持在视口内可见可点击。
	const vpH = 440
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 720, vpH)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")

	tester.Frame()
	st.OpenNewEditor()
	tester.Frame()

	_, hasCancel := tester.Find(m.CommonCancel())
	saveRect, hasSave := tester.Find(m.CommonSave())
	if !hasCancel || !hasSave {
		t.Fatalf("矮视口下预设编辑弹窗底栏取消/保存按钮应存在：cancel=%v save=%v", hasCancel, hasSave)
	}
	if saveRect.Y+saveRect.H > vpH {
		t.Fatalf("底栏保存按钮被矮视口裁切出屏幕：bounds=%+v vpH=%d", saveRect, vpH)
	}
	if err := tester.Click(m.CommonCancel()); err != nil {
		t.Fatalf("矮视口下应可直接点击取消关闭无改动弹窗：%v", err)
	}
	tester.Frame()
	if st.Editor != nil {
		t.Fatal("点击取消后弹窗应关闭")
	}
	assertNoReactiveIssues(t, tester)
}

func TestPersonalizationToneSelectMenuOverlayLifecycle(t *testing.T) {
	store := prompt.NewPresetStore(t.TempDir(), nil)
	st := NewState()
	host := Host{
		ReadTone:    func() prompt.Tone { return prompt.ToneFriendly },
		Reduced:     true,
		LoadPresets: func() prompt.PresetsView { return store.View() },
	}
	m := locales.In("zh")
	p := theme.Compute(false, s.Hex("#3B82F6"), 0)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 800, 720)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")

	tester.Frame()
	if err := tester.Click(m.PersonalizationToneTitle()); err != nil {
		t.Fatalf("点击语气下拉失败: %v", err)
	}
	tester.Frame()
	if !st.ToneMenuOpen || !st.HasChildOverlay() {
		t.Fatalf("展开语气菜单后状态异常：open=%v overlay=%v", st.ToneMenuOpen, st.HasChildOverlay())
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.ToneMenuOpen || st.HasChildOverlay() {
		t.Fatalf("按 Esc 后语气菜单应关闭并同步状态：open=%v overlay=%v", st.ToneMenuOpen, st.HasChildOverlay())
	}

	if err := tester.Click(m.PersonalizationToneTitle()); err != nil {
		t.Fatalf("再次点击语气下拉失败: %v", err)
	}
	tester.Frame()
	st.ResetOverlays()
	tester.Frame()
	if st.ToneMenuOpen || st.HasChildOverlay() {
		t.Fatalf("ResetOverlays 后语气菜单应关闭：open=%v overlay=%v", st.ToneMenuOpen, st.HasChildOverlay())
	}
	assertNoReactiveIssues(t, tester)
}

func TestSyncExternalInstructionsUpdatesDraftAndPreservesOwnSavedFeedback(t *testing.T) {
	store := prompt.NewPresetStore(t.TempDir(), nil)
	st := NewState()
	savedInstSig := ui.NewSignal("")
	host := Host{
		ReadGlobalInstructions: savedInstSig.Get,
		ReadTone:               func() prompt.Tone { return prompt.ToneFriendly },
		Reduced:                true,
		LoadPresets:            func() prompt.PresetsView { return store.View() },
		SaveInstructions: func(text string) error {
			savedInstSig.Set(text)
			return nil
		},
	}
	m := locales.In("zh")
	p := theme.Compute(false, s.Hex("#3B82F6"), 0)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		BuildPage(st, host)
		BuildOverlays(st, host)
	}, 800, 720)
	defer tester.Close()
	defer tester.SetLocale("")
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 设置页自身保存后展示 2s「已保存」提示。
	st.InstructionsDraft = "local-rule-v1"
	st.Notify()
	tester.Frame()
	if err := tester.Click(m.CommonSave()); err != nil {
		t.Fatalf("点击保存失败: %v", err)
	}
	tester.Frame()
	if !tester.HasText(m.CommonSaved()) {
		t.Fatalf("保存后应展示「已保存」提示，texts=%q", tester.Texts())
	}

	// 2. 相同文本再次触发 SyncExternalInstructions 不得冲掉设置页自身的「已保存」提示。
	st.SyncExternalInstructions("local-rule-v1")
	tester.Frame()
	if !tester.HasText(m.CommonSaved()) {
		t.Fatalf("相同文案的外部同步不得冲掉「已保存」提示，texts=%q", tester.Texts())
	}

	// 3. 外部弹窗保存新文本后，同步刷新草稿、清掉旧「已保存」提示并保持非脏态。
	savedInstSig.Set("external-rule-v2")
	st.SyncExternalInstructions("external-rule-v2")
	tester.Frame()
	if st.InstructionsDraft != "external-rule-v2" || st.instDraftSig.Peek() != "external-rule-v2" {
		t.Fatalf("外部保存未同步到个性化页草稿：draft=%q sig=%q", st.InstructionsDraft, st.instDraftSig.Peek())
	}
	if tester.HasText(m.CommonSaved()) {
		t.Fatalf("外部保存覆盖草稿后应清除旧「已保存」提示，texts=%q", tester.Texts())
	}
	assertNoReactiveIssues(t, tester)
}

// locale_roundtrip_test.go 验证交互动效设置页在中文→英文→中文热切换时零重建原位更新并保留草稿与预览工作台状态。
package motion

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	"plume/internal/core/appearance"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func TestMotionLocaleRoundTrip(t *testing.T) {
	st := NewState()
	stored := prefs.DefaultInteractionMotion()
	reduceMode := "system"
	var lastDraft prefs.MotionDraftSnap

	host := Host{
		ReadPref:         func() prefs.InteractionMotionPref { return stored },
		SavePref:         func(next prefs.InteractionMotionPref) { stored = next },
		ResetPref:        func() { stored = prefs.DefaultInteractionMotion() },
		ReadReduceMotion: func() string { return reduceMode },
		SaveReduceMotion: func(mode string) { reduceMode = mode },
		EffectiveReduced: func() bool { return false },
		ReadSkinView:     func() appearance.View { return appearance.View{} },
		SetDraft:         func(d prefs.MotionDraftSnap) { lastDraft = d },
	}
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.ScrollView().Key("motion-locale-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
				BuildPage(st, host)
			})
		})
	}, 900, 1800)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click(zh.SettingsMotionMoreParams()); err != nil {
		t.Fatalf("展开更多参数失败: %v", err)
	}
	st.PreviewParam(func(p *motion.Parameters) { p.ContentMS = 220 })
	st.previewItemSig.Set(previewNotes)
	st.previewConfirmOpenSig.Set(true)
	tt.Frame()

	zhWanted := []string{
		zh.SettingsMotionTitle(),
		zh.SettingsMotionPresetClear(),
		zh.SettingsMotionPresetBreathe(),
		zh.SettingsMotionParamDuration(),
		zh.SettingsMotionParamRhythm(),
		zh.SettingsMotionPreviewWorkspace(),
		zh.SettingsMotionPreviewConfirmTitle(),
		zh.SettingsMotionAccessibilityGroup(),
	}
	enWanted := []string{
		en.SettingsMotionTitle(),
		en.SettingsMotionPresetClear(),
		en.SettingsMotionPresetBreathe(),
		en.SettingsMotionParamDuration(),
		en.SettingsMotionParamRhythm(),
		en.SettingsMotionPreviewWorkspace(),
		en.SettingsMotionPreviewConfirmTitle(),
		en.SettingsMotionAccessibilityGroup(),
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("初始中文态动效页缺少词条 %q", want)
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发动效页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.moreOpenSig.Peek() || !lastDraft.Active || lastDraft.Params.ContentMS != 220 ||
		st.previewItemSig.Peek() != previewNotes || !st.previewConfirmOpenSig.Peek() {
		t.Fatalf("切换英文后动效草稿或预览态丢失：more=%v draft=%+v sel=%v confirm=%v",
			st.moreOpenSig.Peek(), lastDraft, st.previewItemSig.Peek(), st.previewConfirmOpenSig.Peek())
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
		t.Fatalf("切回中文触发动效页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.moreOpenSig.Peek() || !lastDraft.Active || lastDraft.Params.ContentMS != 220 ||
		st.previewItemSig.Peek() != previewNotes || !st.previewConfirmOpenSig.Peek() {
		t.Fatalf("切回中文后动效草稿或预览态丢失")
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复词条 %q", want)
		}
	}

	assertCleanMotionReactive(t, tt)
}

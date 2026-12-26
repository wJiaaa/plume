// locale_roundtrip_test.go 验证阅读排版设置页在中文→英文→中文热切换时零重建原位更新并保留展开态与未提交草稿。
package reading

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

func TestReadingLocaleRoundTrip(t *testing.T) {
	saved := prefs.DefaultMarkdownStyle()
	var lastDraft prefs.MarkdownStyleDraftSnap
	host := Host{
		ReadPref:  func() prefs.MarkdownStylePref { return saved },
		SavePref:  func(p prefs.MarkdownStylePref) { saved = p },
		ResetPref: func() { saved = prefs.DefaultMarkdownStyle() },
		ReadInlineSpec: func() codetheme.InlineSpec {
			return codetheme.InlineSpec{
				Mode:    codetheme.InlineModeApp,
				LightBg: codetheme.DefaultInlineLightBg,
				LightFg: codetheme.DefaultInlineLightFg,
				DarkBg:  codetheme.DefaultInlineDarkBg,
				DarkFg:  codetheme.DefaultInlineDarkFg,
			}
		},
		SetDraft: func(d prefs.MarkdownStyleDraftSnap) { lastDraft = d },
	}
	st := NewState()
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	tt := ui.NewTester(func() {
		rootBuilds++
		pal := theme.Compute(false, theme.AccentBlue, 0.55)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.ScrollView().Key("reading-locale-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
				BuildPage(st, host)
			})
		})
	}, 960, 2100)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click(zh.SettingsReadingMoreParams()); err != nil {
		t.Fatalf("展开更多参数失败: %v", err)
	}
	st.PreviewParam(func(p *markdownstyle.Parameters) { p.LineHeightPct = 178 })
	tt.Frame()

	zhWanted := []string{
		zh.SettingsReadingTitle(),
		zh.SettingsReadingPresetAiry(),
		zh.SettingsReadingPresetCompact(),
		zh.SettingsReadingPreviewSceneCode(),
		zh.SettingsReadingParamLineHeight(),
		zh.SettingsReadingGroupElements(),
		zh.SettingsReadingSurfaceBlend(),
	}
	enWanted := []string{
		en.SettingsReadingTitle(),
		en.SettingsReadingPresetAiry(),
		en.SettingsReadingPresetCompact(),
		en.SettingsReadingPreviewSceneCode(),
		en.SettingsReadingParamLineHeight(),
		en.SettingsReadingGroupElements(),
		en.SettingsReadingSurfaceBlend(),
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("初始中文态阅读排版页缺少词条 %q", want)
		}
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发阅读排版页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.moreOpenSig.Peek() || !lastDraft.Active || lastDraft.Params.LineHeightPct != 178 {
		t.Fatalf("切换英文后展开态或未提交草稿丢失：moreOpen=%v draft=%+v", st.moreOpenSig.Peek(), lastDraft)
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
		t.Fatalf("切回中文触发阅读排版页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.moreOpenSig.Peek() || !lastDraft.Active || lastDraft.Params.LineHeightPct != 178 {
		t.Fatalf("切回中文后展开态或未提交草稿丢失：moreOpen=%v draft=%+v", st.moreOpenSig.Peek(), lastDraft)
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复词条 %q", want)
		}
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects: %v", se)
	}
}

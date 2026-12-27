// locale_roundtrip_test.go 验证流式对话设置页在中文→英文→中文热切换时零重建原位更新并保留用户调参与预览语种选择。
package streaming

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

func TestStreamingLocaleRoundTrip(t *testing.T) {
	st := NewState()
	stored := markdown.DefaultStreamTextConfig()
	host := Host{
		ReadConfig:   func() markdown.StreamTextConfig { return stored },
		SaveConfig:   func(cfg markdown.StreamTextConfig) { stored = cfg },
		ResetAll:     func() { stored = markdown.DefaultStreamTextConfig() },
		ReduceMotion: func() bool { return false },
	}
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	rootBuilds := 0
	var winCtx *ui.Context
	tt := ui.NewTester(func() {
		rootBuilds++
		winCtx = ui.Current()
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.ScrollView().Key("streaming-locale-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
				BuildPage(st, host)
			})
		})
	}, 900, 1600)
	defer tt.Close()
	defer tt.SetLocale("")

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click("EN"); err != nil {
		t.Fatalf("点击 EN 切换预览语种失败: %v", err)
	}
	nextCfg := stored
	nextCfg.BlurIn.Speed = 95
	st.PreviewConfig(winCtx, nextCfg)
	tt.Frame()

	zhWanted := []string{
		zh.SettingsStreamingTitle(),
		zh.SettingsStreamingEffectBlurIn(),
		zh.SettingsStreamingEffectSoftEdge(),
		zh.SettingsStreamingParamSpeed(),
		zh.SettingsStreamingWaitIndicatorTitle(),
		zh.SettingsStreamingWaitBrand(),
	}
	enWanted := []string{
		en.SettingsStreamingTitle(),
		en.SettingsStreamingEffectBlurIn(),
		en.SettingsStreamingEffectSoftEdge(),
		en.SettingsStreamingParamSpeed(),
		en.SettingsStreamingWaitIndicatorTitle(),
		en.SettingsStreamingWaitBrand(),
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("初始中文态流式页缺少词条 %q", want)
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), zh.SettingsStreamingUnitChPerSec()) {
		t.Fatalf("初始中文态速度单位缺失 %q", zh.SettingsStreamingUnitChPerSec())
	}

	tt.SetLocale("en")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换英文触发流式页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.previewEnSig.Peek() || st.cfgSig.Peek().BlurIn.Speed != 95 {
		t.Fatalf("切换英文后用户预览语种或调参草稿丢失：previewEn=%v speed=%v",
			st.previewEnSig.Peek(), st.cfgSig.Peek().BlurIn.Speed)
	}
	for _, want := range enWanted {
		if !tt.HasText(want) {
			t.Fatalf("切换英文后未原位更新词条 %q，texts=%v", want, tt.Texts())
		}
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), en.SettingsStreamingUnitChPerSec()) {
		t.Fatalf("切换英文后速度单位未原位更新为 %q，texts=%v", en.SettingsStreamingUnitChPerSec(), tt.Texts())
	}
	for _, stale := range zhWanted {
		if tt.HasText(stale) {
			t.Fatalf("切换英文后残留中文词条 %q", stale)
		}
	}

	tt.SetLocale("zh-Hans")
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切回中文触发流式页根视图重建：rootBuilds=%d", rootBuilds)
	}
	if !st.previewEnSig.Peek() || st.cfgSig.Peek().BlurIn.Speed != 95 {
		t.Fatalf("切回中文后用户预览语种或调参草稿丢失")
	}
	for _, want := range zhWanted {
		if !tt.HasText(want) {
			t.Fatalf("切回中文后未恢复词条 %q", want)
		}
	}

	assertCleanReactive(t, tt)
}

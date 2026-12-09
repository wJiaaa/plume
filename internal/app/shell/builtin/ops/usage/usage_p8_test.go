package usage

import (
	"context"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestUsageZeroRebuildOnThemeAndLocaleSwitch(t *testing.T) {
	app := &state.App{DataDir: t.TempDir()}
	plug := New(app)
	if err := plug.Activate(nil); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer func() { _ = plug.Deactivate(context.Background()) }()

	now := time.Date(2026, 12, 5, 14, 0, 0, 0, time.Local)
	recs := []session.SpendRecord{
		{
			ID: 1, SessionID: "s1", Timestamp: now.UnixMilli(), Provider: "anthropic", Model: "claude-4",
			Input: 1500, Output: 500, CacheRead: 3200, CacheWrite: 400, Cost: 0.30, Priced: true,
			DurationMS: i64Ptr(2400), FirstTokenMS: i64Ptr(300), StreamMS: i64Ptr(1700), ThinkingMS: i64Ptr(400),
			Turns: iPtr(2), Tools: iPtr(1), ToolMS: i64Ptr(200),
			Parts: session.SpendParts{
				System: f64Ptr(600), User: f64Ptr(900), Assistant: f64Ptr(1200), OutputReply: f64Ptr(500),
			},
			MissTokens: iPtr(1200), MissCost: f64Ptr(0.03), MissCause: cPtr(session.MissCausePrompt),
		},
	}
	sums := []session.Summary{{ID: "s1", UpdatedAt: now.UnixMilli()}}
	plug.SetTestData(recs, sums, now)

	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	mounts := 0
	mZH := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		mounts++
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			plug.BuildSettingsBody(mZH)
			plug.BuildSettingsOverlays(mZH)
		})
	}, 960, 1400)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if mounts != 1 {
		t.Fatalf("expected 1 initial mount, got %d", mounts)
	}
	if !tester.HasText(mZH.UsageStackedTitle()) || !tester.HasText(mZH.UsageHeatmapTitle()) {
		t.Fatalf("expected Chinese chart titles initially, texts=%v", tester.Texts())
	}

	// 明暗 Oklab 渐变（含全部 Draw 图表原地重绘）与 ReduceMotion 热切均零重建。
	darkSig.Set(true)
	tester.Advance(60 * time.Millisecond)
	tester.Advance(240 * time.Millisecond)
	reducedSig.Set(true)
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("theme/reduced switch must not rebuild usage settings body: mounts=%d", mounts)
	}

	// 语言热切 zh-Hans → en 原地更新卡片、图表标题与工具条文案。
	tester.SetLocale("en")
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("locale switch must not rebuild usage settings body: mounts=%d", mounts)
	}
	mEN := locales.In("en")
	for _, want := range []string{mEN.UsageStackedTitle(), mEN.UsageTokenPartsTitle(), mEN.UsageTimingTitle(), mEN.UsageHeatmapTitle(), mEN.UsageMissTitle()} {
		if !tester.HasText(want) {
			t.Fatalf("missing English label %q after locale switch, texts=%v", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

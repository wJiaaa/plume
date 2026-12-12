// scheduled_p8_test.go 验证 P8 MyGo 1.0 化：ui.For 列表更新保焦、零重建明暗主题与语言响应、以及零信号异常。
package scheduled

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/tokens/theme"
)

func TestScheduledKeepsBatchedDomainVersions(t *testing.T) {
	for _, target := range []string{"已挂载卡片", "已移除任务"} {
		t.Run(target, func(t *testing.T) {
			h := newUIHarness(t)
			p := h.plugin
			task, err := p.Store().Create(domain.Task{
				Name: "巡检", Prompt: "检查构建", Kind: domain.ScheduleDaily,
				DailyTime: "09:00", IntervalMinutes: 60,
			})
			if err != nil {
				t.Fatal(err)
			}
			p.ensureUISignals()
			p.uiRev.Set(2)
			h.app.Signals.Signal(kit.DomainPlugins).Set(4)
			var c *ui.Context
			tester := ui.NewTester(func() {
				c = ui.Current()
				theme.With(theme.Compute(false, theme.AccentBlue, 0.5), func() {
					p.BuildRailPage(locales.In("zh-Hans"), domain.RailPageID, 900, 720)
				})
			}, 900, 720)
			t.Cleanup(tester.Close)
			tester.Frame()
			focus, wantLit := task.ID, task.ID
			if target == "已移除任务" {
				focus, wantLit = "removed", ""
			}
			c.Post(func() {
				p.focusTaskID = focus
				p.notifyUI()
				p.notifyUI()
				h.app.Signals.Notify(kit.DomainPlugins)
			})
			tester.Frame()
			if p.focusTaskID != "" || p.litTaskID != wantLit {
				t.Fatalf("合批通知后应消费跳转请求并只高亮存在的任务，focus=%q lit=%q want=%q", p.focusTaskID, p.litTaskID, wantLit)
			}
			assertCleanScheduledSignals(t, tester)
		})
	}
}

func TestScheduledP8ListForPreservesFocusAndReactiveThemeLocale(t *testing.T) {
	h := newUIHarness(t)
	st := h.plugin.Store()
	first, err := st.Create(domain.Task{
		Name:            "巡检一",
		Prompt:          "检查构建",
		Enabled:         false,
		Kind:            domain.ScheduleDaily,
		DailyTime:       "09:00",
		IntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}

	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(true)
	pageBuilds := 0

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.6,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		pageBuilds++
		h.plugin.BuildRailPage(locales.In("zh-Hans"), domain.RailPageID, 900, 720)
	}, 900, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if pageBuilds != 1 {
		t.Fatalf("expected 1 page build, got %d", pageBuilds)
	}

	// 1. 聚焦第一张卡片名称输入框并输入内容。
	if err := tester.Click(zhText.NameAriaLabel); err != nil {
		t.Fatalf("focus first task name failed: %v", err)
	}
	tester.Frame()
	tester.Type("·编辑中")
	tester.Frame()

	draft := h.plugin.drafts[first.ID]
	if draft == nil || !draft.nameEl.Focused() {
		t.Fatalf("expected first task name input to be focused before adding second task")
	}

	// 2. 在第一张卡片聚焦输入期间新增第二条任务：ui.For 必须保活第一张卡片且不丢失输入焦点。
	if _, err := st.Create(domain.Task{
		Name:            "巡检二",
		Prompt:          "检查日志",
		Enabled:         true,
		Kind:            domain.ScheduleInterval,
		IntervalMinutes: 30,
	}); err != nil {
		t.Fatal(err)
	}
	h.plugin.notifyUI()
	tester.Frame()

	if !draft.nameEl.Focused() {
		t.Fatal("adding another task must not blur or rebuild focused task card")
	}
	tester.Type("续写")
	tester.Frame()
	if got := draft.nameSig.Peek(); got != "巡检一·编辑中续写" {
		t.Fatalf("expected focused input to keep receiving typed text, got %q", got)
	}

	// 3. 零重建切换明暗主题与英文语言：页面不重挂、底色变化、文案即时切英文、且第一张卡片仍保持聚焦。
	lightPx := tester.Image().RGBAAt(4, 4)
	darkSig.Set(true)
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()

	if pageBuilds != 1 {
		t.Fatalf("theme/locale switch must not rebuild BuildRailPage, got pageBuilds=%d", pageBuilds)
	}
	if tester.Image().RGBAAt(4, 4) == lightPx {
		t.Fatal("reactive dark theme switch must update page background pixels without rebuild")
	}
	if !tester.HasText("Scheduled") || !tester.HasText("Prompt") {
		t.Fatalf("reactive locale switch should update visible texts to English, got %q", tester.Texts())
	}
	if !draft.nameEl.Focused() {
		t.Fatal("theme/locale switch must preserve focused input inside task card")
	}
	assertCleanScheduledSignals(t, tester)
}

func TestScheduledP8AlertAndSettingsReactiveThemeZeroRemount(t *testing.T) {
	h := newUIHarness(t)
	task, err := h.plugin.Store().Create(domain.Task{
		Name:            "告警测试",
		Prompt:          "跑回归",
		Enabled:         true,
		Kind:            domain.ScheduleDaily,
		DailyTime:       "08:00",
		IntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	ran, err := h.plugin.RunNow(h.app.RT.LifeCtx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: ran.LastSessionID,
		Outcome:   "failed",
		Metadata:  map[string]string{"error": "timeout"},
	})

	darkSig := ui.NewSignal(false)
	builds := 0
	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   s.Hex("#339cff"),
				Contrast: 0.6,
				Reduced:  true,
			}
		})
		theme.Bind(res)
		builds++
		ui.Column().Key("p8-sched-wrap").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(12),
			s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			h.plugin.BuildComposerAbove(locales.In("zh-Hans"), stateplugins.ComposerAboveReq{SessionID: "s-main"})
			h.plugin.BuildSettingsBody(locales.In("zh-Hans"))
		})
	}, 720, 320)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText("查看") || !tester.HasText("打开定时任务页") {
		t.Fatalf("missing zh texts before switch: %q", tester.Texts())
	}
	lightPx := tester.Image().RGBAAt(4, 4)

	darkSig.Set(true)
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()

	if builds != 1 {
		t.Fatalf("expected zero remount on theme/locale switch, got builds=%d", builds)
	}
	if tester.Image().RGBAAt(4, 4) == lightPx {
		t.Fatal("expected dark background change without remount")
	}
	if !tester.HasText("Look") || !tester.HasText("Open Scheduled Tasks") {
		t.Fatalf("expected reactive English labels after locale switch, got %q", tester.Texts())
	}
	assertCleanScheduledSignals(t, tester)
}

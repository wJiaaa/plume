// rail_meters_test.go 验证左侧活动栏环形配额指示器（rail_meter）的空隐藏、双环渲染配色、悬停详情浮层、刷新回调、点击跳转设置与 4 项上限。
package rail

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
)

type stubRailMeterContributor struct {
	items []stateplugins.RailMeterItem
}

func (s *stubRailMeterContributor) RailMeters() []stateplugins.RailMeterItem {
	return s.items
}

func TestRailMetersHiddenWhenEmpty(t *testing.T) {
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	countButtons := func(reg *stateplugins.Registry) int {
		a := &state.App{RT: &state.Runtime{Plugins: reg}}
		h := &Host{
			ToggleCmdK:              func() {},
			UnreadNotificationCount: func() int { return 0 },
			HasUpdateIndicator:      func() bool { return false },
			OpenSkinStudio:          func() {},
		}
		tester := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			BuildRail(a, h, p, 0)
			BuildRailMeterPopover(a, h, p)
		}, 360, 560)
		tester.SetLocale("zh-Hans")
		t.Cleanup(func() { tester.SetLocale("") })
		tester.Frame()
		assertCleanRailSignals(t, tester)

		n := 0
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleButton {
				n++
			}
		}
		return n
	}

	emptyReg := stateplugins.NewRegistry()
	emptyReg.RegisterExternalContributor(stateplugins.ExternalContributor{
		ID:          "empty-meters",
		Contributor: &stubRailMeterContributor{items: nil},
	})
	if got, want := countButtons(emptyReg), countButtons(nil); got != want {
		t.Fatalf("无可见 rail_meter 时左侧栏按钮数应保持零变化：got=%d want=%d", got, want)
	}
}

func TestRailMetersDualRingHoverRefreshAndClickSettings(t *testing.T) {
	reg := stateplugins.NewRegistry()
	refreshed := 0
	openedSettingsID := ""

	reg.RegisterExternalContributor(stateplugins.ExternalContributor{
		ID: "ext-meters",
		Contributor: &stubRailMeterContributor{
			items: []stateplugins.RailMeterItem{
				{
					ID:       "ext:com.plumeai.codex:codex-quota",
					PluginID: "com.plumeai.codex",
					SlotID:   "codex-quota",
					Title:    "Codex CLI",
					Subtitle: "Pro",
					IconName: "openai",
					Rings: []stateplugins.RailMeterRing{
						{Label: "每周配额", RemainingPercent: 78, ResetText: "3 天后重置"},
						{Label: "5 小时配额", RemainingPercent: 8, ResetText: "45 分钟后重置"},
					},
					Details: []stateplugins.RailMeterKV{
						{Key: "积分余额", Value: "$18.40", Mono: true},
					},
					Order: 10,
					OnRefresh: func() {
						refreshed++
					},
				},
			},
		},
	})

	a := &state.App{RT: &state.Runtime{Plugins: reg}}
	h := &Host{
		ToggleCmdK:              func() {},
		UnreadNotificationCount: func() int { return 0 },
		HasUpdateIndicator:      func() bool { return false },
		OpenSkinStudio:          func() {},
		OpenPluginSettings: func(pluginID string) {
			openedSettingsID = pluginID
		},
	}

	p := kit.PlumePalette(true, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.WindowBg))
		ui.Row().Key("root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildRail(a, h, p, 0)
			ui.Box().Key("stage").Style(s.Grow(1), s.Height(s.Fill), s.Background(p.Shell))
		})
		BuildRailMeterPopover(a, h, p)
	}, 480, 560)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Frame()

	// 1. 应渲染在搜索按钮上方，且双环同时呈现外环健康绿（p.Ok）与内环危急红（p.Danger）。
	meterRect, ok := tester.Find("Codex CLI")
	if !ok {
		t.Fatal("未找到左侧活动栏 Codex CLI 环形配额按钮")
	}
	searchRect, ok := tester.Find("搜索")
	if !ok {
		t.Fatal("未找到左侧活动栏搜索按钮")
	}
	if !(meterRect.Y < searchRect.Y) {
		t.Fatalf("配额环应位于搜索按钮上方：meter.Y=%v search.Y=%v", meterRect.Y, searchRect.Y)
	}
	if !rectHasColor(t, tester, meterRect, p.Ok, 36) {
		t.Fatalf("外环 78%% 余量应渲染绿色 p.Ok=%+v", p.Ok)
	}
	if !rectHasColor(t, tester, meterRect, p.Danger, 36) {
		t.Fatalf("内环 8%% 余量应渲染红色 p.Danger=%+v", p.Danger)
	}

	// 2. 悬停满 120ms 后弹出右侧详情卡，包含标题、余量与刷新按钮；点击刷新触发回调。
	bx, by := meterRect.X+meterRect.W/2, meterRect.Y+meterRect.H/2
	tester.MoveTo(ui.Point{X: bx, Y: by})
	tester.Frame()
	if a.SessionList.RailMeter.ShownID != "" {
		t.Fatal("悬停 0ms 时不应立即弹出详情卡")
	}
	tester.Advance(140 * time.Millisecond)
	tester.Frame()
	if a.SessionList.RailMeter.ShownID == "" {
		t.Fatal("悬停超过 120ms 后应弹出详情卡")
	}
	if _, ok := tester.Find("刷新配额"); !ok {
		t.Fatal("详情卡应渲染「刷新配额」按钮")
	}
	if err := tester.Click("刷新配额"); err != nil {
		t.Fatalf("点击详情卡「刷新配额」失败: %v", err)
	}
	tester.Frame()
	if refreshed != 1 {
		t.Fatalf("点击「刷新配额」应触发 OnRefresh，got=%d", refreshed)
	}

	// 3. 点击左侧环形按钮应关闭悬停卡并回调 OpenPluginSettings("com.plumeai.codex")。
	if err := tester.Click("Codex CLI"); err != nil {
		t.Fatalf("点击左侧栏 Codex CLI 配额按钮失败: %v", err)
	}
	tester.Frame()
	if openedSettingsID != "com.plumeai.codex" {
		t.Fatalf("点击配额环应打开对应插件设置页，got=%q", openedSettingsID)
	}
	if a.SessionList.RailMeter.ShownID != "" {
		t.Fatalf("点击打开设置后应关闭悬停详情卡，got=%q", a.SessionList.RailMeter.ShownID)
	}
	assertCleanRailSignals(t, tester)
}

func TestRailMetersCapAtFour(t *testing.T) {
	reg := stateplugins.NewRegistry()
	var items []stateplugins.RailMeterItem
	titles := []string{"Meter 1", "Meter 2", "Meter 3", "Meter 4", "Meter 5"}
	for i, title := range titles {
		items = append(items, stateplugins.RailMeterItem{
			ID:       title,
			PluginID: "com.acme." + title,
			Title:    title,
			Rings:    []stateplugins.RailMeterRing{{Label: "Quota", RemainingPercent: 60}},
			Order:    i,
		})
	}
	reg.RegisterExternalContributor(stateplugins.ExternalContributor{
		ID:          "cap-test",
		Contributor: &stubRailMeterContributor{items: items},
	})

	a := &state.App{RT: &state.Runtime{Plugins: reg}}
	h := &Host{
		ToggleCmdK:              func() {},
		UnreadNotificationCount: func() int { return 0 },
		HasUpdateIndicator:      func() bool { return false },
		OpenSkinStudio:          func() {},
	}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildRail(a, h, p, 0)
	}, 120, 640)
	tester.SetLocale("zh-Hans")
	t.Cleanup(func() { tester.SetLocale("") })
	tester.Frame()

	for _, want := range titles[:4] {
		if _, ok := tester.Find(want); !ok {
			t.Fatalf("前 4 项配额环应可见，缺失 %q", want)
		}
	}
	if _, ok := tester.Find("Meter 5"); ok {
		t.Fatal("第 5 项配额环应被 4 项上限截断")
	}
	assertCleanRailSignals(t, tester)
}

func rectHasColor(t *testing.T, tester *ui.Tester, rect ui.Rect, want s.Color, tol int) bool {
	t.Helper()
	img := tester.Image()
	b := img.Bounds()
	x0 := max(b.Min.X, int(rect.X))
	y0 := max(b.Min.Y, int(rect.Y))
	x1 := min(b.Max.X, int(rect.X+rect.W))
	y1 := min(b.Max.Y, int(rect.Y+rect.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if colorDiffClose(c, want, tol) {
				return true
			}
		}
	}
	return false
}

func colorDiffClose(got color.RGBA, want s.Color, tol int) bool {
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	return abs(int(got.R)-int(want.R)) <= tol &&
		abs(int(got.G)-int(want.G)) <= tol &&
		abs(int(got.B)-int(want.B)) <= tol
}

package onboarding

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/engines/backdrop/liquidglass"
	"plume/internal/ui/tokens/theme"
)

func TestShouldAutoShowRules(t *testing.T) {
	t.Setenv("PLUME_SHOW_ONBOARDING", "")
	t.Setenv("PLUME_SKIP_ONBOARDING", "")

	if !ShouldAutoShow(state.Preferences{OnboardingCompleted: false}) {
		t.Fatal("首次未完成开始页时应自动显示")
	}
	if ShouldAutoShow(state.Preferences{OnboardingCompleted: true}) {
		t.Fatal("已完成开始页后默认不应再次显示")
	}

	t.Setenv("PLUME_SHOW_ONBOARDING", "1")
	if !ShouldAutoShow(state.Preferences{OnboardingCompleted: true}) {
		t.Fatal("设置 PLUME_SHOW_ONBOARDING=1 时应强制显示")
	}

	t.Setenv("PLUME_SHOW_ONBOARDING", "")
	t.Setenv("PLUME_SKIP_ONBOARDING", "true")
	if ShouldAutoShow(state.Preferences{OnboardingCompleted: false}) {
		t.Fatal("设置 PLUME_SKIP_ONBOARDING=true 时应跳过显示")
	}
}

func TestPureLiquidGlassLaunchFlowAndScreenshotRestore(t *testing.T) {
	now := time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC)
	app := &state.App{Prefs: state.DefaultPreferences()}
	var st State
	Open(app, &st, now)
	if !app.Overlays.OnboardingOpen || st.Phase != PhaseLaunch {
		t.Fatalf("Open 应直接进入 PhaseLaunch: open=%v phase=%v", app.Overlays.OnboardingOpen, st.Phase)
	}

	screenshotSuspended := true
	host := &Host{
		SetScreenshotSuspended: func(s bool) { screenshotSuspended = s },
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, theme.AccentBlue, 0.6)
		BuildOnboardingLayer(app, host, &st, c, p)
	}, 1160, 740)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 确认画面极致纯粹：存在寓意标题与滑动开启控件，绝无多余引导按钮或介绍文字
	if _, ok := tester.Find("思绪，就此起风。"); !ok {
		t.Fatal("开始页应渲染寓意标题「思绪，就此起风。」")
	}
	if _, ok := tester.Find("滑动开启"); !ok {
		t.Fatal("开始页应渲染液态玻璃滑动开启控件")
	}
	for _, forbidden := range []string{"跳过设置", "继续", "返回设置", "直接进入", "外观", "连接模型"} {
		if _, ok := tester.Find(forbidden); ok {
			t.Fatalf("纯开始页不应再出现多余引导文案 %q", forbidden)
		}
	}

	// 触发自动滑入 -> Opening -> 亮蓝 ✓ -> 全屏液态玻璃波面横扫 -> 完成并恢复截图插件
	st.Slide.TriggerAutoSlide(tester.Now())
	for range 260 {
		tester.Advance(25 * time.Millisecond)
		tester.Frame()
		if !IsActive(app, &st) {
			break
		}
	}
	if IsActive(app, &st) {
		t.Fatalf("滑块确认与波面转场完成后开始页应退出: open=%v wave=%v slide=%v", app.Overlays.OnboardingOpen, st.Wave.Active, st.Slide.Phase)
	}
	if !app.Prefs.OnboardingCompleted {
		t.Fatal("完成开始页后应持久化 Prefs.OnboardingCompleted=true")
	}
	if screenshotSuspended {
		t.Fatal("开始页关闭后应恢复截图插件热键挂起状态为 false")
	}
	if st.Slide.Phase != liquidglass.SlideSweepTriggered {
		t.Fatalf("期望滑块达到 SlideSweepTriggered，实际 %v", st.Slide.Phase)
	}
}

func TestReducedMotionAndNarrowViewportLaunch(t *testing.T) {
	app := &state.App{Prefs: state.DefaultPreferences()}
	app.Prefs.ReduceMotion = "on"
	var st State
	Open(app, &st, time.Date(2026, 12, 6, 13, 0, 0, 0, time.UTC))

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(true, theme.AccentBlue, 0.6)
		BuildOnboardingLayer(app, &Host{}, &st, c, p)
	}, 760, 500)
	tester.SetLocale("en")
	tester.Frame()

	if _, ok := tester.Find("Let thoughts take flight."); !ok {
		t.Fatal("英文环境开始页应渲染「Let thoughts take flight.」")
	}
	if _, ok := tester.Find("Slide to begin"); !ok {
		t.Fatal("英文环境开始页应渲染「Slide to begin」")
	}

	st.Slide.TriggerAutoSlide(tester.Now())
	for range 40 {
		tester.Advance(25 * time.Millisecond)
		tester.Frame()
		if !IsActive(app, &st) {
			break
		}
	}
	if IsActive(app, &st) || !app.Prefs.OnboardingCompleted {
		t.Fatalf("减弱动效模式下自动滑入应快速完成进入主界面: active=%v completed=%v", IsActive(app, &st), app.Prefs.OnboardingCompleted)
	}
}

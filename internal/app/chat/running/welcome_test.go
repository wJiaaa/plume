package running

import (
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestFormatWelcomeUserName(t *testing.T) {
	cases := []struct {
		displayName string
		username    string
		want        string
	}{
		{"Kittors", "kittors", "Kittors"},
		{"Kittors Wang", "kittors", "Kittors"},
		{"Alice Smith,,,", "alice", "Alice"},
		{"", "kittors", "Kittors"},
		{"", `CORP\jane`, "Jane"},
		{"", "myDev", "myDev"},
		{"张小明", "xiaoming", "张小明"},
		{"  ", "  ", ""},
	}
	for _, tc := range cases {
		if got := formatWelcomeUserName(tc.displayName, tc.username); got != tc.want {
			t.Errorf("formatWelcomeUserName(%q, %q) = %q, want %q", tc.displayName, tc.username, got, tc.want)
		}
	}
}

func TestSetWelcomeUserNameForTestOverrideAndRestore(t *testing.T) {
	base := resolveWelcomeUserName()
	restoreOuter := SetWelcomeUserNameForTest("Kittors")
	if got := resolveWelcomeUserName(); got != "Kittors" {
		t.Fatalf("outer override got %q, want %q", got, "Kittors")
	}
	restoreEmpty := SetWelcomeUserNameForTest("")
	if got := resolveWelcomeUserName(); got != "" {
		t.Fatalf("empty override got %q, want empty", got)
	}
	restoreEmpty()
	if got := resolveWelcomeUserName(); got != "Kittors" {
		t.Fatalf("after inner restore got %q, want %q", got, "Kittors")
	}
	restoreOuter()
	if got := resolveWelcomeUserName(); got != base {
		t.Fatalf("after outer restore got %q, want %q", got, base)
	}
}

func TestGreetingForLocalizedTimeOfDay(t *testing.T) {
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	at := func(hour int) time.Time { return time.Date(2026, 12, 7, hour, 30, 0, 0, time.Local) }

	cases := []struct {
		hour    int
		zhNamed string
		zhAnon  string
		enNamed string
		enAnon  string
	}{
		{2, "夜深了 Kittors，今天想做点什么？", "夜深了，今天想做点什么？", "Up late Kittors, what should we build today?", "Up late, what should we build today?"},
		{7, "早上好 Kittors，今天想做点什么？", "早上好，今天想做点什么？", "Good morning Kittors, what should we build today?", "Good morning, what should we build today?"},
		{10, "上午好 Kittors，今天想做点什么？", "上午好，今天想做点什么？", "Good morning Kittors, what should we build today?", "Good morning, what should we build today?"},
		{12, "中午好 Kittors，今天想做点什么？", "中午好，今天想做点什么？", "Good afternoon Kittors, what should we build today?", "Good afternoon, what should we build today?"},
		{15, "下午好 Kittors，今天想做点什么？", "下午好，今天想做点什么？", "Good afternoon Kittors, what should we build today?", "Good afternoon, what should we build today?"},
		{21, "晚上好 Kittors，今天想做点什么？", "晚上好，今天想做点什么？", "Good evening Kittors, what should we build today?", "Good evening, what should we build today?"},
	}

	for _, tc := range cases {
		now := at(tc.hour)
		if got := GreetingFor(zh, "Kittors", now); got != tc.zhNamed {
			t.Fatalf("hour=%d 中文带用户名不符：got=%q want=%q", tc.hour, got, tc.zhNamed)
		}
		if got := GreetingFor(zh, "", now); got != tc.zhAnon {
			t.Fatalf("hour=%d 中文空用户名不符：got=%q want=%q", tc.hour, got, tc.zhAnon)
		}
		if got := GreetingFor(en, "Kittors", now); got != tc.enNamed {
			t.Fatalf("hour=%d 英文带用户名不符：got=%q want=%q", tc.hour, got, tc.enNamed)
		}
		if got := GreetingFor(en, "  ", now); got != tc.enAnon {
			t.Fatalf("hour=%d 英文空用户名不符：got=%q want=%q", tc.hour, got, tc.enAnon)
		}
	}
}

func TestWelcomeAlwaysCenteredHorizontallyAndVerticallyAcrossWindowSizes(t *testing.T) {
	assertNear := func(label string, got, want, tol float32) {
		t.Helper()
		if float32(math.Abs(float64(got-want))) > tol {
			t.Fatalf("%s: got=%.2f want=%.2f (diff=%.2f > tol=%.2f)", label, got, want, got-want, tol)
		}
	}

	app := &state.App{
		Prefs:       prefs.NewStore(prefs.DefaultPreferences()),
		SidebarOpen: true,
	}
	app.EnsurePanes()

	sidebarWSig := ui.NewSignal(float32(260))
	compHSig := ui.NewSignal(float32(105))
	centeredSig := ui.NewSignal(true)
	var paneBox, compEl ui.Element
	host := &Host{}

	p := theme.Compute(false, s.Hex("#339cff"), 0)
	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		centeredMemo := ui.NewMemo(centeredSig.Get)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(44, 8, 8, 0)).Children(func() {
			ui.Box().Style(
				s.Width(func() s.Length { return s.Px(sidebarWSig.Get()) }),
				s.Height(s.Fill),
				s.NoShrink(true),
			)
			paneBox = ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
			paneBox.Children(func() {
				BuildPersistentComposerStage(app, host, app.PrimaryPane(), PersistentStageOptions{
					Centered:  centeredMemo,
					StageSize: paneBox.Size(),
				}, func() {
					compEl = ui.Box().Key("mock-composer").Style(
						s.Width(s.Fill),
						s.Height(func() s.Length { return s.Px(compHSig.Get()) }),
					)
				})
			})
		})
	}, 1100, 760)
	defer tester.Close()

	settleAndAssertCentered := func(stage string) {
		t.Helper()
		for range 4 {
			tester.Frame()
		}
		paneR := paneBox.Bounds()
		logoR, ok := tester.Find("Plume Logo")
		if !ok {
			t.Fatalf("[%s] 找不到 Plume Logo", stage)
		}
		compR := compEl.Bounds()
		assertNear(stage+" logo center X", logoR.X+logoR.W/2, paneR.X+paneR.W/2, 1.5)
		assertNear(stage+" composer center X", compR.X+compR.W/2, paneR.X+paneR.W/2, 1.5)
		// 原版上 9 / 下 11 光学居中 + 底部 24px 留白：精确验证顶部留白比例，绝不出现强偏移或错位。
		contentH := (compR.Y + compR.H) - logoR.Y
		free := max(float32(0), paneR.H-contentH-48-24)
		wantTop := paneR.Y + 24 + free*(9.0/20.0)
		assertNear(stage+" optical 9:11 top Y", logoR.Y, wantTop, 2.5)
	}

	// 1. 默认常规窗口（带侧边栏）。
	settleAndAssertCentered("normal-1100x760-sidebar")

	// 2. 双击放大至高宽大屏（带侧边栏）：水平与垂直均严格 50:50 居中。
	tester.Resize(1512, 960)
	settleAndAssertCentered("zoomed-1512x960-sidebar")

	// 3. 超大屏收起侧边栏：依然严格水平垂直居中。
	sidebarWSig.Set(0)
	app.SetSidebarOpen(false)
	tester.Resize(1728, 1080)
	settleAndAssertCentered("zoomed-1728x1080-no-sidebar")

	// 4. 缩回窄矮窗口再切回放大窗口并撑高多行输入：全程保持严格水平垂直居中。
	tester.Resize(640, 560)
	settleAndAssertCentered("narrow-640x560")

	sidebarWSig.Set(260)
	app.SetSidebarOpen(true)
	tester.Resize(1440, 900)
	compHSig.Set(185)
	settleAndAssertCentered("zoomed-1440x900-multiline")
}

func TestWelcomeHeroUpdatesGreetingOnReentryAcrossTimeOfDay(t *testing.T) {
	app := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
	}
	app.Prefs.SetReduceMotion("on")
	app.EnsurePanes()

	centeredSig := ui.NewSignal(true)
	composerMounts := 0
	host := &Host{}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0)

	morning := time.Date(2026, 12, 7, 8, 0, 0, 0, time.Local)
	tester := ui.NewTesterWith(func() {
		theme.Bind(theme.StaticReader(p))
		centeredMemo := ui.NewMemo(centeredSig.Get)
		BuildPersistentComposerStage(app, host, app.PrimaryPane(), PersistentStageOptions{
			Centered: centeredMemo,
		}, func() {
			composerMounts++
			ui.Box().Key("mock-welcome-composer").Style(s.Width(s.Fill), s.Height(80))
		})
	}, 1100, 760, ui.TesterOptions{Now: morning, ReduceMotion: true})
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	hasPrefix := func(sub string) bool {
		for _, txt := range tester.Texts() {
			if strings.Contains(txt, sub) {
				return true
			}
		}
		return false
	}

	m := locales.In("zh-Hans")
	if !hasPrefix(m.WelcomeGreetingEarlyMorning()) {
		t.Fatalf("早间首次进入欢迎页应显示早间问候 %q，实际 texts=%q", m.WelcomeGreetingEarlyMorning(), tester.Texts())
	}

	// 进入对话态（关闭欢迎页），推进测试时钟 13 小时至晚间 21:00，再新建对话重入欢迎页。
	centeredSig.Set(false)
	tester.Frame()
	tester.Advance(13 * time.Hour)
	centeredSig.Set(true)
	tester.Frame()
	tester.Frame()

	if !hasPrefix(m.WelcomeGreetingEvening()) {
		t.Fatalf("晚间重入欢迎页应刷新为晚间问候 %q，实际 texts=%q", m.WelcomeGreetingEvening(), tester.Texts())
	}
	if hasPrefix(m.WelcomeGreetingEarlyMorning()) {
		t.Fatalf("晚间重入欢迎页不应残留启动时的早间问候，实际 texts=%q", tester.Texts())
	}
	if composerMounts != 1 {
		t.Fatalf("欢迎页重入不应重建常驻输入框，mounts=%d", composerMounts)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestWelcomeLayoutReactsToSplitPaneStageW(t *testing.T) {
	app := &state.App{
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
	}
	app.Prefs.SetReduceMotion("on")
	left := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	left.StageW = 1100
	right := pane.NewChatPane(pane.SecondaryID, pane.ModeFull)
	right.StageW = 700
	app.Composer.Panes.Primary = left
	app.Composer.Panes.Secondary = right
	app.Composer.Panes.ActiveID = left.ID

	centeredSig := ui.NewSignal(true)
	host := &Host{}
	p := theme.Compute(false, s.RGB(59, 130, 246), 0)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		centeredMemo := ui.NewMemo(centeredSig.Get)
		BuildPersistentComposerStage(app, host, left, PersistentStageOptions{
			Centered: centeredMemo,
		}, func() {
			ui.Box().Key("split-welcome-composer").Style(s.Width(s.Fill), s.Height(80))
		})
	}, 1800, 760)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	logoWide, ok := tester.Find("Plume Logo")
	if !ok || math.Abs(float64(logoWide.W-70)) > 1.5 {
		t.Fatalf("1100px 分屏欢迎页 Logo 应为标准 70px，ok=%v rect=%+v", ok, logoWide)
	}

	left.SetStageW(600)
	tester.Frame()
	tester.Frame()
	logoCompact, ok := tester.Find("Plume Logo")
	if !ok || math.Abs(float64(logoCompact.W-56)) > 1.5 {
		t.Fatalf("600px 分屏欢迎页 Logo 应响应式切换为紧凑 56px，ok=%v rect=%+v", ok, logoCompact)
	}

	left.SetStageW(1100)
	tester.Frame()
	tester.Frame()
	logoRestored, ok := tester.Find("Plume Logo")
	if !ok || math.Abs(float64(logoRestored.W-70)) > 1.5 {
		t.Fatalf("恢复 1100px 分屏后 Logo 应回到标准 70px，ok=%v rect=%+v", ok, logoRestored)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

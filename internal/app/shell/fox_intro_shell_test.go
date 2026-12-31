package shell

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"

	deskbridge "plume/internal/app/desktop/bridge"
	introhost "plume/internal/app/desktop/onboarding/foxintro"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/engines/backdrop/foxintro"
)

func TestShellFoxIntroSyncCompletionAndZeroCacheWhenSkipped(t *testing.T) {
	foxintro.ReleaseCachedResources()
	h := newHarness(t)
	h.tester.Frame()

	// 4.1 未播开场时不应分配任何 foxintro 着色器或噪声缓存。
	if foxintro.HasCachedResources() {
		t.Fatal("未播开场时不应加载任何 foxintro 缓存资源")
	}

	// 1.1 / 1.3 开播前同步落盘：立即重读磁盘即可看到两个完成标记，容忍 SIGKILL。
	if h.app.Prefs.FoxIntroCompleted() || h.app.Prefs.OnboardingCompleted() {
		t.Fatalf("初始新目录不应已标记完成: fox=%v old=%v", h.app.Prefs.FoxIntroCompleted(), h.app.Prefs.OnboardingCompleted())
	}
	introhost.MarkCompletedSync(&h.app.App)
	reloaded, err := prefs.LoadPreferences(h.app.DataDir)
	if err != nil {
		t.Fatalf("重读偏好失败: %v", err)
	}
	if !reloaded.FoxIntroCompleted || !reloaded.OnboardingCompleted {
		t.Fatalf("同步落盘后磁盘偏好应同时标记完成: got fox=%v old=%v", reloaded.FoxIntroCompleted, reloaded.OnboardingCompleted)
	}

	// 二次启动决策不再播也不弹旧开始页。
	dec := introhost.DecideFoxIntroLaunch(introhost.FoxIntroLaunchInput{
		FoxIntroCompleted:   reloaded.FoxIntroCompleted,
		OnboardingCompleted: reloaded.OnboardingCompleted,
	})
	if dec.ShouldPlay || dec.ShouldMarkCompleted || dec.Reason != "already_completed" {
		t.Fatalf("完成后二次启动决策异常: %+v", dec)
	}
}

// 开播前只记一次尝试：连续几次都没能露面才放弃，环境一时不满足不会让首次开场永远消失。
func TestShellFoxIntroRetriesUntilItActuallyShows(t *testing.T) {
	t.Setenv("PLUME_E2E_HIDDEN", "")
	t.Setenv("PLUME_SKIP_ONBOARDING", "")
	t.Setenv("PLUME_SHOW_ONBOARDING", "")
	origRead, origLogin := introhost.ReadSystemReduceMotion, introhost.ReadOpenedAtLogin
	introhost.ReadSystemReduceMotion = func() bool { return false }
	introhost.ReadOpenedAtLogin = func() bool { return false }
	defer func() { introhost.ReadSystemReduceMotion, introhost.ReadOpenedAtLogin = origRead, origLogin }()
	h := newHarness(t)
	h.tester.Frame()

	for attempt := 1; attempt <= introhost.MaxFoxIntroAttempts; attempt++ {
		if !introhost.DecideAndPrepare(&h.app.App, false) {
			t.Fatalf("第 %d 次启动还没露过面，应继续尝试播放", attempt)
		}
		saved, err := prefs.LoadPreferences(h.app.DataDir)
		if err != nil {
			t.Fatalf("重读偏好失败: %v", err)
		}
		if saved.FoxIntroCompleted || saved.FoxIntroAttempts != attempt {
			t.Fatalf("第 %d 次开播前磁盘偏好不符: completed=%v attempts=%d", attempt, saved.FoxIntroCompleted, saved.FoxIntroAttempts)
		}
		// 这次没播成：下次还会播就先别让小狐狸露面，不会再播了才放它出来；首页其他部分都照常放开。
		introhost.SuppressHomeFox(&h.app.App, false)
		intro := &h.app.MainWindow().Intro
		if willRetry := attempt < introhost.MaxFoxIntroAttempts; intro.FoxHidden() != willRetry || intro.FoxSuppressed() {
			t.Fatalf("第 %d 次没播成后小狐狸显隐不符: hidden=%v suppressed=%v", attempt, intro.FoxHidden(), intro.FoxSuppressed())
		}
	}
	if introhost.DecideAndPrepare(&h.app.App, false) {
		t.Fatal("多次都没能露面后不应再让用户等待")
	}
	saved, err := prefs.LoadPreferences(h.app.DataDir)
	if err != nil {
		t.Fatalf("重读偏好失败: %v", err)
	}
	if !saved.FoxIntroCompleted {
		t.Fatal("放弃后应记成已完成，后续启动不再判断")
	}
}

func TestShellFoxIntroHandoffSeatAlignmentAndComposerFocus(t *testing.T) {
	h := newHarness(t)
	h.tester.Frame()

	// 隐藏主窗口阶段先抑制首页像素狐狸（避免拍进 uUI 重影），同时应已计算出精确座位坐标。
	h.app.MainWindow().Intro.SetFoxSuppressed(true)
	h.tester.Frame()

	ps := h.app.PaneScopeFor(h.app.ActivePane())
	if ps == nil || !ps.WelcomeFoxSeatValid {
		t.Fatalf("隐藏主窗首帧布局后应记录真实首页狐狸座位坐标: ps=%+v", ps)
	}
	if ps.WelcomeFoxSeatX <= 0 || ps.WelcomeFoxSeatY <= 0 || ps.WelcomeFoxCellSize <= 0 {
		t.Fatalf("座位坐标或格宽非法: x=%.2f y=%.2f cell=%.2f", ps.WelcomeFoxSeatX, ps.WelcomeFoxSeatY, ps.WelcomeFoxCellSize)
	}

	// 把首页真实座位与格宽传给 foxintro.Scene，验证 14s 落地时刻 3D 狐狸目标落点与首页座位差 <= 0.1pt。
	winW, winH := 1180.0, 760.0
	sc := foxintro.NewScene(foxintro.SceneConfig{
		CanvasW:       2940,
		CanvasH:       1846,
		Scale:         2,
		Ground:        0,
		TargetWindow:  [4]float64{290, 163, winW * 2, winH * 2},
		SeatWindow:    [2]float64{ps.WelcomeFoxSeatX * 2, ps.WelcomeFoxSeatY * 2},
		LandingCellPx: ps.WelcomeFoxCellSize * 2,
	})
	for sc.Time() < foxintro.LandTimeSec+0.05 {
		sc.Step(1.0 / 60.0)
	}
	seatPos := sc.SeatPos()
	// SeatPos 返回画布左下角原点像素坐标，翻回左上角坐标系后再换算至主窗口局部 pt。
	gotSeatWinX := (seatPos[0] - 290) / 2
	gotSeatWinY := ((1846.0 - seatPos[1]) - 163) / 2
	if math.Abs(gotSeatWinX-ps.WelcomeFoxSeatX) > 0.1 || math.Abs(gotSeatWinY-ps.WelcomeFoxSeatY) > 0.1 {
		t.Fatalf("3D 狐狸落点与首页座位偏差过大: intro=(%.2f,%.2f) home=(%.2f,%.2f)",
			gotSeatWinX, gotSeatWinY, ps.WelcomeFoxSeatX, ps.WelcomeFoxSeatY)
	}

	// 模拟落地交接回调：解除抑制、通知落地并聚焦输入框。
	mw := h.app.MainWindow()
	mw.Intro.SetFoxSuppressed(false)
	mw.Intro.BumpLanding()
	cp := h.app.ActivePane()
	cp.EnsureComposer().PendingFocus = true
	if cp.Composer.InputHandle.Valid() {
		cp.Composer.InputHandle.Focus()
	}
	h.tester.Frame()

	if mw.Intro.FoxSuppressed() {
		t.Fatal("交接后首页狐狸抑制标志必须解除")
	}
	if !cp.Composer.PendingFocus && !(cp.Composer.InputHandle.Valid() && cp.Composer.InputHandle.Focused()) {
		t.Fatal("交接后焦点必须落在首页输入框")
	}
}

// 开场照着量到的主区域左沿避开侧栏：侧栏拖宽或收起后，量到的位置要跟着变，问候语和输入框都在它右边。
func TestShellFoxIntroMeasuresMainAreaBesideSidebar(t *testing.T) {
	h := newHarness(t)
	for _, tc := range []struct {
		name     string
		width    float32
		open     bool
		min, max float64
	}{
		{name: "默认宽度", width: 248, open: true, min: 248, max: 249},
		{name: "拖宽", width: 297, open: true, min: 297, max: 298},
		{name: "收起", width: 297, open: false, min: 1, max: 20},
	} {
		h.app.Prefs.SetSidebarWidth(tc.width)
		h.app.SetSidebarOpen(tc.open)
		h.notifyAll()
		h.settle()

		left := h.app.mainAreaLeft()
		if left < tc.min || left > tc.max {
			t.Fatalf("%s：量到主区域左沿 %.2f，应在 %.0f..%.0f", tc.name, left, tc.min, tc.max)
		}
		pane := h.app.ActivePane()
		greet := h.app.PaneScopeFor(pane).WelcomeGreetingEl.Bounds()
		card := pane.EnsureComposer().ComposerHandle.Bounds()
		if float64(greet.X) <= left || float64(card.X) <= left {
			t.Fatalf("%s：问候语 x=%.1f、输入框 x=%.1f 应在主区域左沿 %.2f 右边", tc.name, greet.X, card.X, left)
		}
	}
}

func TestShellFoxIntroDeepLinkAndOTAMarkerPreserveUnplayedState(t *testing.T) {
	dir := t.TempDir()
	workDir := filepath.Join(dir, "ota-cache")
	now := time.Now()
	if err := ota.WriteRelaunchMarker(workDir, now); err != nil {
		t.Fatalf("写入 OTA 重启标记失败: %v", err)
	}
	if !ota.ConsumeRelaunchMarker(workDir, now.Add(time.Second)) {
		t.Fatal("首次消费应命中 OTA 重启标记")
	}
	if ota.ConsumeRelaunchMarker(workDir, now.Add(2*time.Second)) {
		t.Fatal("OTA 重启标记必须为一次性，二次消费应返回 false")
	}

	buf := &deskbridge.DeepLinkBuffer{}
	buf.Receive("plume://open-session?id=sess_123")
	if !buf.HasPending() {
		t.Fatal("合法深链入队后 HasPending 应为 true")
	}
	dec := introhost.DecideFoxIntroLaunch(introhost.FoxIntroLaunchInput{
		FoxIntroCompleted: false,
		HasDeepLink:       buf.HasPending(),
	})
	if dec.ShouldPlay || dec.ShouldMarkCompleted {
		t.Fatalf("深链启动应跳过开场且保持未播标记: %+v", dec)
	}
}

func TestShellFoxIntroReduceMotionBlocksReplayAndStartup(t *testing.T) {
	origRead := introhost.ReadSystemReduceMotion
	defer func() { introhost.ReadSystemReduceMotion = origRead }()

	t.Run("pref_on_blocks_replay_without_overlay", func(t *testing.T) {
		introhost.ReadSystemReduceMotion = func() bool { return false }
		h := newHarness(t)
		h.app.Prefs.SetReduceMotion("on")
		h.app.OpenSettings("")
		h.tester.Frame()

		// 传入非 nil 哨兵窗口：若未在入口拦截，startFoxIntro 会尝试读取窗口属性或启动控制器。
		sentinelWin := &mygo.Window{}
		h.app.mainWin.Store(sentinelWin)
		h.app.replayFoxIntro()

		if h.app.Settings.IsOpen() {
			t.Fatal("减弱动效开启时点重看引导仍应关闭设置回到首页")
		}
		if h.app.foxIntro != nil && h.app.foxIntro.IsActive() {
			t.Fatal("减弱动效为开时点重看引导不得启动透明层")
		}
		if h.app.startFoxIntro(sentinelWin, true, true) {
			t.Fatal("减弱动效为开时 startFoxIntro 必须返回 false")
		}
	})

	t.Run("system_reduce_motion_blocks_replay_and_startup", func(t *testing.T) {
		introhost.ReadSystemReduceMotion = func() bool { return true }
		h := newHarness(t)
		h.app.Prefs.SetReduceMotion("system")
		h.app.OpenSettings("")
		h.tester.Frame()

		if !introhost.IsReduceMotionActive(&h.app.App) {
			t.Fatal("跟随系统且系统已减弱时 IsReduceMotionActive 必须返回 true")
		}
		dec := introhost.DecideFoxIntroLaunch(introhost.FoxIntroLaunchInput{
			FoxIntroCompleted: false,
			ReduceMotion:      introhost.IsReduceMotionActive(&h.app.App),
		})
		if dec.ShouldPlay || dec.Reason != "reduce_motion" {
			t.Fatalf("跟随系统且系统已减弱时首次启动应直接跳过，避免隐藏主窗闪烁: %+v", dec)
		}

		sentinelWin := &mygo.Window{}
		h.app.mainWin.Store(sentinelWin)
		h.app.replayFoxIntro()
		if h.app.Settings.IsOpen() {
			t.Fatal("系统减弱动效时点重看引导应关闭设置回到首页")
		}
		if h.app.foxIntro != nil && h.app.foxIntro.IsActive() {
			t.Fatal("跟随系统且系统已减弱时点重看引导不得启动透明层")
		}
	})

	t.Run("pref_off_overrides_system_reduce_motion", func(t *testing.T) {
		introhost.ReadSystemReduceMotion = func() bool { return true }
		h := newHarness(t)
		h.app.Prefs.SetReduceMotion("off")
		if introhost.IsReduceMotionActive(&h.app.App) {
			t.Fatal("应用内明确设为关时不应受系统减弱动效阻断")
		}
	})
}

func BenchmarkFoxIntroSkipPathOverhead(b *testing.B) {
	dir := b.TempDir()
	workDir := filepath.Join(dir, "ota-cache")
	args := []string{"plume"}
	now := time.Now()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		forceShow, skipEnv, e2eHidden := introhost.FoxIntroEnvFlags()
		otaRelaunch := ota.ConsumeRelaunchMarker(workDir, now)
		hasDeepLink := introhost.HasDeepLinkArg(args)
		_ = introhost.DecideFoxIntroLaunch(introhost.FoxIntroLaunchInput{
			FoxIntroCompleted:   true,
			OnboardingCompleted: true,
			ForceShowEnv:        forceShow,
			SkipEnv:             skipEnv,
			E2EHiddenEnv:        e2eHidden,
			HasDeepLink:         hasDeepLink,
			IsOTARelaunch:       otaRelaunch,
		})
	}
}

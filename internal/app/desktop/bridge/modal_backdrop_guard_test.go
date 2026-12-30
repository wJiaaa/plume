// modal_backdrop_guard_test.go 验证设置页关闭时遗留模型设置子弹窗不会锁死主窗模态遮罩判断。
package bridge_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	deskbridge "plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	statenav "plume/internal/app/state/interaction/navigation"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/prefs"
)

func TestClosedSettingsDoesNotLockMainModalBackdrop(t *testing.T) {
	a := &state.App{}
	childOverlayOpen := false
	h := &deskbridge.Host{
		HasSettingsChildOverlay: func() bool {
			return childOverlayOpen
		},
	}
	a.Settings.SetOpen(false)
	childOverlayOpen = true
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页已关闭时，遗留的模型设置子弹窗不应锁死主窗口 hasModalBackdropOpen")
	}
	a.Settings.SetOpen(true)
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页打开且有子模态时 hasModalBackdropOpen 应为 true")
	}
	a.Settings.SetOpen(false)
	a.MainWindow().Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{TabID: 7})
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("运行中终端关闭确认框打开时 hasModalBackdropOpen 应为 true")
	}
	a.MainWindow().Confirms.SetTerminalClose(nil)
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("关闭终端确认框后 hasModalBackdropOpen 应回落为 false")
	}
}

func TestRetryBackdropAndNavigationFollowWindowOwner(t *testing.T) {
	a := &state.App{}
	a.RequestRetryConfirmation("popout:session", "session")
	if deskbridge.HasModalBackdropOpen(a, nil) || deskbridge.HasBlockingNavModal(a, nil, false, false) {
		t.Fatal("独立窗的重试确认应仅阻塞所属窗，主窗应保持导航和标题按钮可用")
	}
	if !a.HasPopoutModalOpen("popout:session") || a.HasPopoutModalOpen("popout:other") {
		t.Fatal("独立窗的模态遮挡应与重试归属匹配")
	}
	a.RequestRetryConfirmation("primary", "main-session")
	if !deskbridge.HasModalBackdropOpen(a, nil) || !deskbridge.HasBlockingNavModal(a, nil, false, false) {
		t.Fatal("主窗的重试确认应压暗标题按钮并阻塞主窗导航")
	}
}

func TestMainModalStatePolicyMatrix(t *testing.T) {
	type expectation struct {
		backdrop      bool
		blockStrict   bool // allowSettings=false, allowCmdK=false
		blockAllowSet bool // allowSettings=true, allowCmdK=false
		blockAllowAll bool // allowSettings=true, allowCmdK=true
		canLeaveSet   bool
		occludeSetWV  bool
	}
	cases := []struct {
		name  string
		setup func(a *state.App, h *deskbridge.Host)
		want  expectation
	}{
		{
			name:  "clean",
			setup: func(*state.App, *deskbridge.Host) {},
			want:  expectation{},
		},
		{
			name: "settings-only",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.Settings.SetOpen(true)
			},
			want: expectation{
				backdrop:    true,
				blockStrict: true,
				canLeaveSet: true,
			},
		},
		{
			name: "settings-with-child-overlay",
			setup: func(a *state.App, h *deskbridge.Host) {
				a.Settings.SetOpen(true)
				h.HasSettingsChildOverlay = func() bool { return true }
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "closed-settings-ignores-stale-child-overlay",
			setup: func(a *state.App, h *deskbridge.Host) {
				a.Settings.SetOpen(false)
				h.HasSettingsChildOverlay = func() bool { return true }
			},
			want: expectation{},
		},
		{
			name: "cmdk-only",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.MainWindow().CmdK.SetOpen(true)
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "update-dialog-above-settings",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.Settings.SetOpen(true)
				a.HostRuntime.Upd.DialogOpen = true
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "update-relaunch-confirm",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.HostRuntime.Upd.RelaunchConfirmOpen = true
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "onboarding",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.MainWindow().SetOnboardingOpen(true)
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "exclusive-plugin-modal-above-settings",
			setup: func(a *state.App, h *deskbridge.Host) {
				a.Settings.SetOpen(true)
				h.HasPluginModalOpen = func() bool { return true }
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
		{
			name: "exclusive-diagnostics-modal",
			setup: func(_ *state.App, h *deskbridge.Host) {
				h.HasDiagnosticsModalOpen = func() bool { return true }
			},
			want: expectation{
				backdrop:      true,
				blockStrict:   true,
				blockAllowSet: true,
				blockAllowAll: true,
				occludeSetWV:  true,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{}
			h := &deskbridge.Host{}
			tc.setup(a, h)
			m := deskbridge.ResolveMainModalState(a, h)
			got := expectation{
				backdrop:      m.HasBackdrop(),
				blockStrict:   m.BlocksNav(false, false),
				blockAllowSet: m.BlocksNav(true, false),
				blockAllowAll: m.BlocksNav(true, true),
				canLeaveSet:   m.CanLeaveSettings(),
				occludeSetWV:  m.OccludesSettingsWebView(),
			}
			if got != tc.want {
				t.Fatalf("%s: state=%+v got=%+v want=%+v", tc.name, m, got, tc.want)
			}
			if deskbridge.HasModalBackdropOpen(a, h) != tc.want.backdrop {
				t.Fatalf("%s: HasModalBackdropOpen 必须与 MainModalState.HasBackdrop 一致", tc.name)
			}
			if deskbridge.HasBlockingNavModal(a, h, true, true) != tc.want.blockAllowAll ||
				deskbridge.HasBlockingNavModal(a, h, true, false) != tc.want.blockAllowSet ||
				deskbridge.HasBlockingNavModal(a, h, false, false) != tc.want.blockStrict {
				t.Fatalf("%s: HasBlockingNavModal 必须与 MainModalState.BlocksNav 一致", tc.name)
			}
		})
	}

	// 验证 WatchMainModalState 直接订阅全部模态信号并保持响应式洁净。
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	var last deskbridge.MainModalState
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Watch(func() deskbridge.MainModalState {
			return deskbridge.WatchMainModalState(a, nil)
		}, func(next, _ deskbridge.MainModalState) {
			last = next
		})
	}, 200, 80)
	t.Cleanup(tt.Close)
	tt.Frame()
	if last.HasBackdrop() {
		t.Fatalf("初始态不应存在模态：%#v", last)
	}
	c.Post(func() { a.OpenSettings("") })
	tt.Frame()
	if !last.Settings || !last.CanLeaveSettings() || last.OccludesSettingsWebView() {
		t.Fatalf("打开设置页后 WatchMainModalState 应同步更新：%#v", last)
	}
	c.Post(func() {
		a.HostRuntime.Upd.RelaunchConfirmOpen = true
		a.BumpUpd()
	})
	tt.Frame()
	if !last.Update || !last.OccludesSettingsWebView() || last.CanLeaveSettings() {
		t.Fatalf("叠加更新重启确认框后 WatchMainModalState 应同步阻塞：%#v", last)
	}
	c.Post(func() {
		a.HostRuntime.Upd.RelaunchConfirmOpen = false
		a.BumpUpd()
		a.CloseSettings()
	})
	tt.Frame()
	if last.HasBackdrop() {
		t.Fatalf("关闭全部模态后应恢复空态：%#v", last)
	}
	if got := tt.Untracked(); len(got) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) != 0 {
		t.Fatalf("存在构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) != 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", got)
	}
}

func TestWatchMainModalStateTracksSettingsOverlaysAndModalSplit(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	a.Settings.SetSection(statenav.SecWorktree)
	a.Settings.SetOpen(true)

	childSig := ui.NewSignal(false)
	modalSig := ui.NewSignal(false)
	h := &deskbridge.Host{
		HasSettingsChildOverlay: childSig.Get,
		HasSettingsModalOverlay: modalSig.Get,
	}

	var got deskbridge.MainModalState
	var memoHits int
	tt := ui.NewTester(func() {
		memo := ui.NewMemo(func() deskbridge.MainModalState {
			memoHits++
			return deskbridge.WatchMainModalState(a, h)
		})
		ui.Watch(memo.Get, func(next, _ deskbridge.MainModalState) {
			got = next
		})
	}, 240, 100)
	t.Cleanup(tt.Close)
	tt.Frame()

	if !got.Settings || got.SettingsChild || got.SettingsBlockingModal || got.OccludesSettingsWebView() {
		t.Fatalf("初始打开设置页时不应存在子浮层或模态遮挡：got=%+v", got)
	}

	// 1. 混排设置页打开非模态 TSX Popover：SettingsChild=true 拦截 Esc/导航，但 SettingsBlockingModal=false 不误遮挡同页 HTML WebView。
	before := memoHits
	childSig.Set(true)
	tt.Frame()
	if memoHits <= before || !got.SettingsChild || got.SettingsBlockingModal || !got.BlocksNav(true, true) || got.OccludesSettingsWebView() {
		t.Fatalf("仅非模态子浮层打开时应阻塞导航但不遮挡设置 WebView：hits=%d->%d got=%+v", before, memoHits, got)
	}

	// 2. 打开阻塞型二级模态：SettingsBlockingModal=true 并触发 OccludesSettingsWebView。
	before = memoHits
	modalSig.Set(true)
	tt.Frame()
	if memoHits <= before || !got.SettingsBlockingModal || !got.OccludesSettingsWebView() {
		t.Fatalf("阻塞模态打开后应立即唤醒 Memo 并遮挡设置 WebView：hits=%d->%d got=%+v", before, memoHits, got)
	}

	// 3. 关闭全部设置子浮层与模态：仅靠子信号变化（不改 Section、不调用 notifyAll）自动回落。
	before = memoHits
	modalSig.Set(false)
	childSig.Set(false)
	tt.Frame()
	if memoHits <= before || got.SettingsChild || got.SettingsBlockingModal || got.OccludesSettingsWebView() || !got.CanLeaveSettings() {
		t.Fatalf("关闭全部设置子浮层后应恢复可离开态：hits=%d->%d got=%+v", before, memoHits, got)
	}

	// 4. 未注入 HasSettingsModalOverlay 时，回退沿用 HasSettingsChildOverlay 语义以兼容旧单测。
	fallbackHost := &deskbridge.Host{HasSettingsChildOverlay: func() bool { return true }}
	m := deskbridge.ResolveMainModalState(a, fallbackHost)
	if !m.SettingsChild || !m.SettingsBlockingModal || !m.OccludesSettingsWebView() {
		t.Fatalf("未注入 HasSettingsModalOverlay 时应回退至 HasSettingsChildOverlay：got=%+v", m)
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", u)
	}
	if w := tt.OwnedWrites(); len(w) != 0 {
		t.Fatalf("存在构建期信号写入：%v", w)
	}
	if se := tt.StaticEffects(); len(se) != 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", se)
	}
}

func TestWatchMainModalStateLightboxToAnnotateHandoffAndEnvCardConfirm(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	annotateOpen := ui.NewSignal(false)
	h := &deskbridge.Host{
		HasAnnotateModalOpen: annotateOpen.Get,
	}

	var got deskbridge.MainModalState
	tt := ui.NewTester(func() {
		memo := ui.NewMemo(func() deskbridge.MainModalState {
			return deskbridge.WatchMainModalState(a, h)
		})
		ui.Watch(memo.Get, func(next, _ deskbridge.MainModalState) {
			got = next
		})
	}, 240, 100)
	t.Cleanup(tt.Close)
	tt.Frame()
	if got.ExclusiveBlocking {
		t.Fatalf("初始态 ExclusiveBlocking 应为 false：got=%+v", got)
	}

	// 1. 打开灯箱 -> 切入标注弹窗 -> 关闭灯箱：交接期间 ExclusiveBlocking 必须持续保持 true。
	a.MainWindow().Lightbox.SetActive(&stateoverlay.ImageLightboxState{})
	tt.Frame()
	if !got.ExclusiveBlocking || !got.HasBackdrop() {
		t.Fatalf("打开图片灯箱后 ExclusiveBlocking 应为 true：got=%+v", got)
	}
	annotateOpen.Set(true)
	a.MainWindow().Lightbox.SetActive(nil)
	tt.Frame()
	if !got.ExclusiveBlocking || !got.HasBackdrop() || !got.OccludesSettingsWebView() {
		t.Fatalf("灯箱切标注交接期间关闭灯箱后 ExclusiveBlocking 不得跌落为 false：got=%+v", got)
	}

	// 2. 关闭标注弹窗后 ExclusiveBlocking 应干净回落为 false。
	annotateOpen.Set(false)
	tt.Frame()
	if got.ExclusiveBlocking || got.HasBackdrop() {
		t.Fatalf("关闭标注弹窗后 ExclusiveBlocking 应回落为 false：got=%+v", got)
	}

	// 3. 验证 WindowScope.WatchEnvCardGitConfirm 接入主窗 ExclusiveBlocking 响应式聚合。
	a.MainWindow().EnvCard.GitWork.ConfirmAction = &envview.PendingGitActionConfirm{
		Action:          envview.GitActionPush,
		Branch:          "main",
		IsDefaultBranch: true,
	}
	a.MainWindow().EnvCard.Touch()
	tt.Frame()
	if !got.ExclusiveBlocking || !got.BlocksNav(true, true) {
		t.Fatalf("打开环境卡片 Git 操作确认框后 ExclusiveBlocking 应为 true：got=%+v", got)
	}
	a.MainWindow().EnvCard.GitWork.ConfirmAction = nil
	a.MainWindow().EnvCard.Touch()
	tt.Frame()
	if got.ExclusiveBlocking {
		t.Fatalf("关闭环境卡片 Git 操作确认框后 ExclusiveBlocking 应回落为 false：got=%+v", got)
	}

	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", u)
	}
	if w := tt.OwnedWrites(); len(w) != 0 {
		t.Fatalf("存在构建期信号写入：%v", w)
	}
	if se := tt.StaticEffects(); len(se) != 0 {
		t.Fatalf("存在静态无依赖 Effect：%v", se)
	}
}

// modal_backdrop_guard_test.go 验证设置页关闭时遗留模型设置子弹窗不会锁死主窗模态遮罩判断。
package bridge_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	deskbridge "plume/internal/app/desktop/bridge"
	"plume/internal/app/state"
)

func TestClosedSettingsDoesNotLockMainModalBackdrop(t *testing.T) {
	a := &state.App{}
	h := &deskbridge.Host{
		HasSettingsChildOverlay: func() bool {
			return a.Settings.SettingsModels.FetchModal != nil
		},
	}
	a.Settings.SettingsOpen = false
	a.Settings.SettingsModels.OpenFetchModal("custom", []string{"m1"})
	if deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页已关闭时，遗留的模型设置子弹窗不应锁死主窗口 hasModalBackdropOpen")
	}
	a.Settings.SettingsOpen = true
	if !deskbridge.HasModalBackdropOpen(a, h) {
		t.Fatal("设置页打开且有子模态时 hasModalBackdropOpen 应为 true")
	}
	a.Settings.SettingsOpen = false
	a.MainWindow().Confirms.SetTerminalClose(&state.TerminalCloseConfirmState{TabID: 7})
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
				a.Settings.SettingsOpen = true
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
				a.Settings.SettingsOpen = true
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
				a.Settings.SettingsOpen = false
				h.HasSettingsChildOverlay = func() bool { return true }
			},
			want: expectation{},
		},
		{
			name: "cmdk-only",
			setup: func(a *state.App, _ *deskbridge.Host) {
				a.MainWindow().CmdK.Open = true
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
				a.Settings.SettingsOpen = true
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
				a.MainWindow().OnboardingOpen = true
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
				a.Settings.SettingsOpen = true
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

	// 验证 WatchMainModalState 通过 WatchModalOverlayVersion 无短路订阅全部模态信号并保持响应式洁净。
	a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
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

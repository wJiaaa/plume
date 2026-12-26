// vibrancy_test.go 覆盖跨平台主窗口材质映射、Win11 22H2+ 隐藏创建防首帧竞态编排及三态能力绑定顺序。
package bridge

import (
	"slices"
	"testing"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
)

type fakeVibrancyWindow struct {
	hwnd   uintptr
	events []string
}

func (f *fakeVibrancyWindow) NativeHandle() uintptr {
	f.events = append(f.events, "handle")
	return f.hwnd
}

func (f *fakeVibrancyWindow) SetVibrancy(v mygo.Vibrancy) {
	f.events = append(f.events, "set:"+string(v))
}

func (f *fakeVibrancyWindow) Show() {
	f.events = append(f.events, "show")
}

func TestWindowsSupportsSystemBackdrop(t *testing.T) {
	cases := []struct {
		name  string
		major uint32
		build uint32
		want  bool
	}{
		{name: "win7", major: 6, build: 7601, want: false},
		{name: "win10_22h2", major: 10, build: 19045, want: false},
		{name: "win11_21h2", major: 10, build: 22000, want: false},
		{name: "win11_pre_22h2", major: 10, build: 22620, want: false},
		{name: "win11_22h2", major: 10, build: 22621, want: true},
		{name: "win11_24h2", major: 10, build: 26100, want: true},
		{name: "future_major", major: 11, build: 0, want: true},
	}
	for _, tc := range cases {
		if got := windowsSupportsSystemBackdrop(tc.major, tc.build); got != tc.want {
			t.Fatalf("%s (%d.%d): got=%v want=%v", tc.name, tc.major, tc.build, got, tc.want)
		}
	}
}

func TestPlanMainWindowVibrancyAllPlatforms(t *testing.T) {
	t.Run("win11_22h2_pref_off_hidden_create_and_reveal", func(t *testing.T) {
		opts := mygo.WindowOptions{
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
		}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, false, false)
		if opts.Vibrancy != mygo.VibrancyTabbed {
			t.Fatalf("Win11 22H2+ 主窗必须映射 VibrancyTabbed，实际 %q", opts.Vibrancy)
		}
		if !opts.Hidden || !plan.clearInitial || !plan.showAfterSetup {
			t.Fatalf("偏好关闭时应隐藏建窗并在切 None 后显式 Show：hidden=%v plan=%+v", opts.Hidden, plan)
		}
		if opts.Frameless || opts.TitleBarStyle != mygo.TitleBarHidden || !opts.HideWindowButtons {
			t.Fatalf("不得改动边框策略：frameless=%v titlebar=%q hideBtns=%v", opts.Frameless, opts.TitleBarStyle, opts.HideWindowButtons)
		}
	})

	t.Run("win11_22h2_pref_off_preserves_e2e_hidden", func(t *testing.T) {
		opts := mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 26100, false, true)
		if opts.Vibrancy != mygo.VibrancyTabbed || !opts.Hidden || !plan.clearInitial || plan.showAfterSetup {
			t.Fatalf("PLUME_E2E_HIDDEN=1 时不得自动 Show：hidden=%v plan=%+v", opts.Hidden, plan)
		}
	})

	t.Run("win11_22h2_pref_on_hidden_create_for_dcomp_probe", func(t *testing.T) {
		opts := mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, true, false)
		if opts.Vibrancy != mygo.VibrancyTabbed || !opts.Hidden || plan.clearInitial || !plan.showAfterSetup {
			t.Fatalf("Win11 22H2+ 偏好开启也须先隐藏建窗待 DComp 探测后再 Show：opts.Vibrancy=%q hidden=%v plan=%+v", opts.Vibrancy, opts.Hidden, plan)
		}
	})

	t.Run("win11_22h2_pref_on_preserves_e2e_hidden", func(t *testing.T) {
		opts := mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, true, true)
		if opts.Vibrancy != mygo.VibrancyTabbed || !opts.Hidden || plan.clearInitial || plan.showAfterSetup {
			t.Fatalf("Win11 22H2+ 偏好开启且 PLUME_E2E_HIDDEN=1 时不得自动 Show：opts.Vibrancy=%q hidden=%v plan=%+v", opts.Vibrancy, opts.Hidden, plan)
		}
	})

	t.Run("win10_and_win11_21h2_disable_vibrancy", func(t *testing.T) {
		for _, build := range []uint32{19045, 22000} {
			opts := mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true}
			plan := planMainWindowVibrancy(&opts, "windows", 10, build, true, false)
			if opts.Vibrancy != mygo.VibrancyNone || plan.material != mygo.VibrancyNone || opts.Hidden || plan.clearInitial || plan.showAfterSetup {
				t.Fatalf("build=%d 不应启用系统材质：vibrancy=%q plan=%+v", build, opts.Vibrancy, plan)
			}
		}
	})

	t.Run("darwin_maps_hud_and_respects_pref", func(t *testing.T) {
		optsOn := mygo.WindowOptions{}
		planOn := planMainWindowVibrancy(&optsOn, "darwin", 0, 0, true, false)
		if optsOn.Vibrancy != mygo.VibrancyHUD || planOn.material != mygo.VibrancyHUD || optsOn.Hidden || planOn.clearInitial {
			t.Fatalf("macOS 开启态映射异常：vibrancy=%q plan=%+v", optsOn.Vibrancy, planOn)
		}
		optsOff := mygo.WindowOptions{}
		planOff := planMainWindowVibrancy(&optsOff, "darwin", 0, 0, false, false)
		if optsOff.Vibrancy != mygo.VibrancyNone || planOff.material != mygo.VibrancyHUD || optsOff.Hidden || planOff.clearInitial {
			t.Fatalf("macOS 关闭态映射异常：vibrancy=%q plan=%+v", optsOff.Vibrancy, planOff)
		}
	})

	t.Run("linux_disables_vibrancy", func(t *testing.T) {
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "linux", 0, 0, true, false)
		if opts.Vibrancy != mygo.VibrancyNone || plan.material != mygo.VibrancyNone {
			t.Fatalf("Linux 不应启用系统材质：vibrancy=%q plan=%+v", opts.Vibrancy, plan)
		}
	})
}

func TestBindMainWindowVibrancyOrderCapabilityAndThreeStates(t *testing.T) {
	t.Run("win11_pref_off_clears_before_show_and_supports_hot_toggle", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		a.Prefs.SetVibrancy(state.BoolPtr(false))
		opts := mygo.WindowOptions{TitleBarStyle: mygo.TitleBarHidden, HideWindowButtons: true}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, false, false)

		win := &fakeVibrancyWindow{hwnd: 0x1234}
		capable := bindMainWindowVibrancy(win, a, plan, func(hwnd uintptr) bool { return hwnd == 0x1234 })
		if !capable || !a.WindowVibrancySupported() {
			t.Fatalf("Win11 22H2+ 且存在 WS_EX_NOREDIRECTIONBITMAP 应判定支持材质：capable=%v", capable)
		}
		wantOrder := []string{"handle", "set:", "show"}
		if !slices.Equal(win.events, wantOrder) {
			t.Fatalf("隐藏创建收尾顺序异常（必须在 Show 前完成 SetVibrancy(None)）：got=%v want=%v", win.events, wantOrder)
		}
		if a.Host.SetVibrancy == nil {
			t.Fatal("支持材质的窗口必须绑定 Host.SetVibrancy")
		}
		a.Host.SetVibrancy(true)
		a.Host.SetVibrancy(false)
		wantAll := []string{"handle", "set:", "show", "set:tabbed", "set:"}
		if !slices.Equal(win.events, wantAll) {
			t.Fatalf("热切换材质应使用 VibrancyTabbed / VibrancyNone：got=%v want=%v", win.events, wantAll)
		}
	})

	t.Run("win11_pref_off_e2e_hidden_skips_show", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, false, true)
		win := &fakeVibrancyWindow{hwnd: 0x5678}
		bindMainWindowVibrancy(win, a, plan, func(uintptr) bool { return true })
		wantOrder := []string{"handle", "set:"}
		if !slices.Equal(win.events, wantOrder) {
			t.Fatalf("E2E 隐藏启动不得触发 Show：got=%v want=%v", win.events, wantOrder)
		}
	})

	t.Run("win11_pref_on_dcomp_ok_probes_before_show", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, true, false)
		win := &fakeVibrancyWindow{hwnd: 0x7777}
		capable := bindMainWindowVibrancy(win, a, plan, func(hwnd uintptr) bool { return hwnd == 0x7777 })
		if !capable || !a.WindowVibrancySupported() || a.Host.SetVibrancy == nil {
			t.Fatalf("Win11 偏好开启且 DComp 成功应判定支持材质并绑定 Host.SetVibrancy：capable=%v", capable)
		}
		wantEvents := []string{"handle", "show"}
		if !slices.Equal(win.events, wantEvents) {
			t.Fatalf("Win11 偏好开启且 DComp 成功应先探测句柄再统一 Show：got=%v want=%v", win.events, wantEvents)
		}
	})

	t.Run("win11_dcomp_failure_hides_capability_without_mutating_user_pref", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, true, false)
		win := &fakeVibrancyWindow{hwnd: 0x9abc}
		capable := bindMainWindowVibrancy(win, a, plan, func(uintptr) bool { return false })
		if capable || a.WindowVibrancySupported() {
			t.Fatalf("DComp 失败（无 WS_EX_NOREDIRECTIONBITMAP）应判定不支持材质：capable=%v", capable)
		}
		if a.Host.SetVibrancy != nil {
			t.Fatal("不支持材质的窗口不应绑定 Host.SetVibrancy")
		}
		wantEvents := []string{"handle", "set:", "show"}
		if !slices.Equal(win.events, wantEvents) {
			t.Fatalf("prefEnabled=true && DComp=false 必须先 SetVibrancy(None) 回退再统一 Show：got=%v want=%v", win.events, wantEvents)
		}
		if !a.Prefs.VibrancyEnabled() || a.Prefs.Vibrancy() != nil {
			t.Fatalf("能力降级不得篡改用户默认偏好意图：prefs=%v", a.Prefs.Vibrancy())
		}
	})

	t.Run("win11_pref_on_dcomp_failure_e2e_hidden_skips_show", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "windows", 10, 22621, true, true)
		win := &fakeVibrancyWindow{hwnd: 0x9abd}
		capable := bindMainWindowVibrancy(win, a, plan, func(uintptr) bool { return false })
		if capable || a.WindowVibrancySupported() {
			t.Fatalf("E2E 隐藏模式下 DComp 失败也应判定不支持材质：capable=%v", capable)
		}
		wantEvents := []string{"handle", "set:"}
		if !slices.Equal(win.events, wantEvents) {
			t.Fatalf("PLUME_E2E_HIDDEN=1 下 DComp 降级回退后不得 Show：got=%v want=%v", win.events, wantEvents)
		}
	})

	t.Run("win10_and_linux_never_probe_handle", func(t *testing.T) {
		for _, tc := range []struct {
			goos  string
			build uint32
		}{
			{goos: "windows", build: 19045},
			{goos: "windows", build: 22000},
			{goos: "linux", build: 0},
		} {
			a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
			opts := mygo.WindowOptions{}
			plan := planMainWindowVibrancy(&opts, tc.goos, 10, tc.build, true, false)
			win := &fakeVibrancyWindow{hwnd: 0x1111}
			capable := bindMainWindowVibrancy(win, a, plan, func(uintptr) bool { return true })
			if capable || a.WindowVibrancySupported() || a.Host.SetVibrancy != nil {
				t.Fatalf("%s/%d 不应具备材质能力：capable=%v", tc.goos, tc.build, capable)
			}
			if len(win.events) != 0 {
				t.Fatalf("%s/%d 不应触发窗口探测或 Show：events=%v", tc.goos, tc.build, win.events)
			}
		}
	})

	t.Run("darwin_binds_hud_without_win32_probe", func(t *testing.T) {
		a := &state.App{Prefs: state.NewPrefsStore(state.DefaultPreferences())}
		opts := mygo.WindowOptions{}
		plan := planMainWindowVibrancy(&opts, "darwin", 0, 0, true, false)
		win := &fakeVibrancyWindow{hwnd: 0x2222}
		capable := bindMainWindowVibrancy(win, a, plan, func(uintptr) bool {
			t.Fatal("macOS 不应调用 Win32 noRedirect 探测")
			return false
		})
		if !capable || !a.WindowVibrancySupported() || a.Host.SetVibrancy == nil {
			t.Fatalf("macOS 应支持材质并绑定 Host.SetVibrancy：capable=%v", capable)
		}
		a.Host.SetVibrancy(true)
		a.Host.SetVibrancy(false)
		want := []string{"set:hud", "set:"}
		if !slices.Equal(win.events, want) {
			t.Fatalf("macOS 切换材质异常：got=%v want=%v", win.events, want)
		}
	})
}

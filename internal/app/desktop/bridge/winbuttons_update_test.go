// winbuttons_update_test.go 验证 Windows 自绘标题栏三键避让顶栏更新胶囊，并在更新主弹窗或重试确认开关时正确响应压暗状态。
package bridge

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func dumpWinTitlebarShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PLUME_DUMP_HEADER_UPDATE_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir shot dir: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatalf("create shot file: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode shot png: %v", err)
	}
}

func TestWindowsCaptionButtonsUpdateDialogDimmingAndPillAvoidance(t *testing.T) {
	a := &state.App{}
	a.HostRuntime.Upd = stateupd.UpdateState{
		Status:  stateupd.UpdateAvailable,
		Version: "0.3.1",
	}
	v := newView(a, nil)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Row().Style(
			s.Width(s.Fill), s.Height(kit.MainToolbarHeight), s.Align(s.Center), s.Justify(s.End),
			s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineSoft),
		).Children(func() {
			// 模拟与 Windows 顶栏流式行内胶囊等宽等高带下载图标的更新提示胶囊（rightMargin=8），
			// 当全局模态弹窗打开时由模态暗幕同步压暗。
			ui.Row().Key("win-header-pill-sim").Style(
				s.Height(24), s.Padding(0, 9), s.Gap(5), s.Radius(999), s.Margin(0, 8, 0, 0),
				s.Align(s.Center), s.Background(p.Accent.Alpha(0.10)), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.30)),
				s.TextColor(p.Accent.MixOklab(p.Ink, 0.46)),
				s.Opacity(func() float32 {
					if v.watchModalBackdropOpen() {
						return 0.45
					}
					return 1
				}),
			).Children(func() {
				ui.Icon(icons.ArrowDownToLine).Style(s.Width(12), s.Height(12), s.NoShrink(true))
				ui.Text("更新 v0.3.1").Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
			})
			v.buildWindowsCaptionButtonsContentLive(kit.MainToolbarHeight, 44, "win", v.watchModalBackdropOpen, nil, func() {}, func() {}, func() {})
		})
	}, 720, 120)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	pillRect, okPill := tt.Find("更新 v0.3.1")
	if !okPill {
		t.Fatalf("未渲染模拟更新胶囊，texts=%q", tt.Texts())
	}
	minBtn, okMin := tt.AccessByRole(ui.RoleButton, locales.In("zh-Hans").WindowMinimizeLabel())
	if !okMin {
		t.Fatal("未渲染 Windows 最小化自绘按钮")
	}
	if pillRect.X+pillRect.W > minBtn.Bounds.X-4 {
		t.Fatalf("Windows 顶栏更新胶囊与最小化按钮间距不足或重叠：pill=%+v minBtn=%+v", pillRect, minBtn.Bounds)
	}
	if m := v.mainModalState(); m.HasBackdrop() || m.BlocksNav(true, true) {
		t.Fatal("未打开更新主弹窗时，Windows 标题栏三键不应处于压暗或阻塞态")
	}
	dumpWinTitlebarShot(t, tt, "h07_windows_titlebar_normal_light")

	// 打开软件更新主模态弹窗：三键同步压暗，阻塞后台导航。
	a.HostRuntime.Upd.DialogOpen = true
	a.BumpUpd()
	tt.Frame()
	if m := v.mainModalState(); !m.Update || !m.HasBackdrop() || !m.BlocksNav(true, true) || !m.OccludesSettingsWebView() {
		t.Fatalf("打开更新主模态弹窗时 MainModalState 策略必须一致：got=%+v", m)
	}
	dumpWinTitlebarShot(t, tt, "h08_windows_titlebar_dimmed_light")
}

func TestRetryCaptionRecoversAfterConfirmationCloses(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	v := newView(a, &Host{})
	var c *ui.Context
	dimmed := false
	tester := ui.NewTester(func() {
		c = ui.Current()
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		v.buildWindowsCaptionButtonsContentLive(32, 44, "retry-test", func() bool {
			dimmed = v.watchModalBackdropOpen()
			return dimmed
		}, nil, nil, nil, nil)
	}, 240, 60)
	t.Cleanup(tester.Close)
	c.Post(func() { a.RequestRetryConfirmation("primary", "session") })
	tester.Frame()
	if !dimmed {
		t.Fatal("重试确认打开时标题按钮应压暗")
	}
	c.Post(func() { a.CloseRetryConfirmation(a.MainWindow()) })
	tester.Frame()
	if dimmed {
		t.Fatal("重试关闭后标题按钮的生产响应式绑定应恢复正常亮度")
	}
	if got := tester.Untracked(); len(got) != 0 {
		t.Fatalf("存在未跟踪信号读取：%v", got)
	}
	if got := tester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("存在构建期信号写入：%v", got)
	}
	if got := tester.StaticEffects(); len(got) != 0 {
		t.Fatalf("存在无依赖响应式副作用：%v", got)
	}
}

type fakeMaximizeStateWindow struct {
	maximized    bool
	onMaximize   func()
	onUnmaximize func()
	offMaxCalls  int
	offUnmCalls  int
}

func (w *fakeMaximizeStateWindow) IsMaximized() bool { return w.maximized }

func (w *fakeMaximizeStateWindow) OnMaximize(fn func()) func() {
	w.onMaximize = fn
	return func() {
		w.offMaxCalls++
		w.onMaximize = nil
	}
}

func (w *fakeMaximizeStateWindow) OnUnmaximize(fn func()) func() {
	w.onUnmaximize = fn
	return func() {
		w.offUnmCalls++
		w.onUnmaximize = nil
	}
}

func TestMainWindowsCaptionMaximizeFollowsWindowState(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	fw := &fakeMaximizeStateWindow{}
	b := NewDesktopBridge(nil, a, nil)
	b.offMaximize, b.offUnmaximize = bindMainWindowMaximizeState(fw, a, func(fn func()) { fn() })

	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(kit.MainToolbarHeight), s.Justify(s.End), s.Background(p.Shell)).Children(func() {
			b.view.buildWindowsCaptionButtons(kit.MainToolbarHeight)
		})
	}, 240, 60)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 默认未最大化：按钮宽度 46（总宽 138），文案「最大化」，渲染 Square 图标。
	zh := locales.In("zh-Hans")
	maxBtn, ok := tt.AccessByRole(ui.RoleButton, zh.WindowMaximizeLabel())
	if !ok {
		t.Fatalf("未最大化时应显示「%s」，all=%+v", zh.WindowMaximizeLabel(), tt.AccessAll())
	}
	if maxBtn.Bounds.W != kit.WindowCaptionButtonWidth {
		t.Fatalf("主窗口最大化按钮宽应为 %.0f，实际 %.1f", kit.WindowCaptionButtonWidth, maxBtn.Bounds.W)
	}
	if got := tt.MaximizeButton(); got.W != kit.WindowCaptionButtonWidth || got.H != kit.MainToolbarHeight {
		t.Fatalf("MaximizeButton() 区域应为 %.0f×%.0f，实际 %+v", kit.WindowCaptionButtonWidth, kit.MainToolbarHeight, got)
	}
	imgBefore := tt.Image()
	maxCrop := make([]byte, 0, int(maxBtn.Bounds.W*maxBtn.Bounds.H)*4)
	for y := int(maxBtn.Bounds.Y); y < int(maxBtn.Bounds.Y+maxBtn.Bounds.H); y++ {
		for x := int(maxBtn.Bounds.X); x < int(maxBtn.Bounds.X+maxBtn.Bounds.W); x++ {
			c := imgBefore.RGBAAt(x, y)
			maxCrop = append(maxCrop, c.R, c.G, c.B, c.A)
		}
	}

	// 2. 触发窗口最大化事件（双击顶行/快捷键/贴靠都会走 OnMaximize）：文案变「还原」，图标像素切换到 Copy。
	fw.maximized = true
	if fw.onMaximize == nil {
		t.Fatal("未注册 OnMaximize 监听")
	}
	fw.onMaximize()
	tt.Frame()
	if !a.MainWindow().Maximized {
		t.Fatal("OnMaximize 后 WindowScope.Maximized 应为 true")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, zh.WindowRestoreLabel()); !ok {
		t.Fatalf("最大化后应显示「%s」，all=%+v", zh.WindowRestoreLabel(), tt.AccessAll())
	}
	imgAfter := tt.Image()
	diffPx := 0
	idx := 0
	for y := int(maxBtn.Bounds.Y); y < int(maxBtn.Bounds.Y+maxBtn.Bounds.H); y++ {
		for x := int(maxBtn.Bounds.X); x < int(maxBtn.Bounds.X+maxBtn.Bounds.W); x++ {
			c := imgAfter.RGBAAt(x, y)
			if c.R != maxCrop[idx] || c.G != maxCrop[idx+1] || c.B != maxCrop[idx+2] || c.A != maxCrop[idx+3] {
				diffPx++
			}
			idx += 4
		}
	}
	if diffPx == 0 {
		t.Fatal("最大化后图标应从 Square 切换到 Copy，像素无变化")
	}

	// 3. 切换英文语言后实时响应 Restore / Maximize 文案。
	tt.SetLocale("en")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").WindowRestoreLabel()); !ok {
		t.Fatalf("英文最大化后应显示 Restore，all=%+v", tt.AccessAll())
	}

	// 4. 触发 OnUnmaximize 后切回未最大化态与 Maximize 文案。
	fw.maximized = false
	fw.onUnmaximize()
	tt.Frame()
	if a.MainWindow().Maximized {
		t.Fatal("OnUnmaximize 后 WindowScope.Maximized 应为 false")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, locales.In("en").WindowMaximizeLabel()); !ok {
		t.Fatalf("英文还原后应显示 Maximize，all=%+v", tt.AccessAll())
	}

	// 5. 关闭窗口释放监听：两个 off 均被调用且置空，不再响应旧回调。
	b.detachListeners()
	if fw.offMaxCalls != 1 || fw.offUnmCalls != 1 || fw.onMaximize != nil || fw.onUnmaximize != nil {
		t.Fatalf("关窗应释放 OnMaximize/OnUnmaximize 监听：offMax=%d offUnm=%d", fw.offMaxCalls, fw.offUnmCalls)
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

func TestMainWindowsCaptionButtonsDispatchLateBoundHostCallbacks(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	b := NewDesktopBridge(nil, a, nil)
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	// 复现主窗口首帧挂载早于 SetupDesktopBridge 绑定 Host 回调的场景：构建阶段三个回调均为 nil。
	tt := ui.NewTester(func() {
		theme.Bind(ui.NewSignal(p))
		ui.Row().Style(s.Width(s.Fill), s.Height(kit.MainToolbarHeight), s.Justify(s.End), s.Background(p.Shell)).Children(func() {
			b.view.buildWindowsCaptionButtons(kit.MainToolbarHeight)
		})
	}, 240, 60)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	tt.Frame()

	minCalls, maxCalls, closeCalls := 0, 0, 0
	a.Host.MinimizeMainWindow = func() { minCalls++ }
	a.Host.ToggleMaximizeMainWindow = func() { maxCalls++ }
	a.Host.CloseMainWindow = func() { closeCalls++ }

	zh := locales.In("zh-Hans")
	if err := tt.Click(zh.WindowMinimizeLabel()); err != nil {
		t.Fatalf("点击最小化按钮失败：%v", err)
	}
	if err := tt.Click(zh.WindowMaximizeLabel()); err != nil {
		t.Fatalf("点击最大化按钮失败：%v", err)
	}
	if err := tt.Click(zh.WindowCloseLabel()); err != nil {
		t.Fatalf("点击关闭按钮失败：%v", err)
	}
	if minCalls != 1 || maxCalls != 1 || closeCalls != 1 {
		t.Fatalf("延后绑定的主窗控制钮回调未生效：min=%d max=%d close=%d", minCalls, maxCalls, closeCalls)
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

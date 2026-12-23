// windows_chrome_layout_test.go 验证独立会话窗与独立面板窗在三端（含 Mac 全屏、Linux 左右按钮、最小宽）下的 40px 顶栏几何、命中、Toast 偏移与 Windows 最大化状态联动。
package windows

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type popoutChromeProfile struct {
	name          string
	goos          string
	bar           ui.TitleBar
	leftZone      float32
	rightZone     float32
	customButtons bool
}

var popoutChromeProfiles = []popoutChromeProfile{
	{
		name:      "mac",
		goos:      "darwin",
		bar:       ui.TitleBar{Height: 40, Left: 72, Bottom: 27, ControlsLeft: 12},
		leftZone:  72,
		rightZone: 0,
	},
	{
		name:      "mac-fullscreen",
		goos:      "darwin",
		bar:       ui.TitleBar{},
		leftZone:  0,
		rightZone: 0,
	},
	{
		name:          "windows",
		goos:          "windows",
		bar:           ui.TitleBar{},
		leftZone:      0,
		rightZone:     kit.WindowCaptionButtonWidth * 3,
		customButtons: true,
	},
	{
		name:      "linux-right",
		goos:      "linux",
		bar:       ui.TitleBar{Height: 40, Right: 110, Bottom: 40},
		leftZone:  0,
		rightZone: 110,
	},
	{
		name:      "linux-left",
		goos:      "linux",
		bar:       ui.TitleBar{Height: 40, Left: 110, Bottom: 40},
		leftZone:  110,
		rightZone: 0,
	},
}

type maxStatePopoutWin struct {
	hookablePanelPopoutWin
	maximized       bool
	autoHideMenuBar bool
	onMaximize      func()
	onUnmaximize    func()
	offMaxCalls     int
	offUnmCalls     int
	maximizeCalls   int
	restoreCalls    int
}

func (w *maxStatePopoutWin) IsMaximized() bool         { return w.maximized }
func (w *maxStatePopoutWin) Maximize()                 { w.maximizeCalls++; w.maximized = true }
func (w *maxStatePopoutWin) Restore()                  { w.restoreCalls++; w.maximized = false }
func (w *maxStatePopoutWin) Minimize()                 {}
func (w *maxStatePopoutWin) SetAutoHideMenuBar(v bool) { w.autoHideMenuBar = v }

func (w *maxStatePopoutWin) OnMaximize(fn func()) func() {
	w.onMaximize = fn
	return func() {
		w.offMaxCalls++
		w.onMaximize = nil
	}
}

func (w *maxStatePopoutWin) OnUnmaximize(fn func()) func() {
	w.onUnmaximize = fn
	return func() {
		w.offUnmCalls++
		w.onUnmaximize = nil
	}
}

func isPopoutCaptionBtn(name string, m locales.Messages) bool {
	return name == m.WindowMinimizeLabel() ||
		name == m.WindowMaximizeLabel() ||
		name == m.WindowRestoreLabel() ||
		name == m.WindowCloseLabel()
}

func popoutRectsOverlap(a, b ui.Rect, tol float32) bool {
	ox := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	oy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	return ox > tol && oy > tol
}

func assertPopoutTopBarInvariants(t *testing.T, tt *ui.Tester, prof popoutChromeProfile, winW, topH float32, bodyEl ui.Element, ctx string) {
	t.Helper()
	const tol = float32(0.5)
	m := locales.In("zh-Hans")
	if !bodyEl.Valid() {
		t.Fatalf("%s: 主体容器句柄无效", ctx)
	}
	if by := bodyEl.Bounds().Y; math.Abs(float64(by-topH)) > float64(tol) {
		t.Fatalf("%s: 顶栏高度应为 %.1f（主体顶边 y=%.2f）", ctx, topH, by)
	}

	var btns []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if (info.Role == ui.RoleButton || info.Role == ui.RoleTab) && info.Bounds.Y < topH-tol && info.Bounds.W > tol && info.Bounds.H > tol {
			btns = append(btns, info)
		}
	}
	winBtnCount := 0
	for i := 0; i < len(btns); i++ {
		a := btns[i]
		isWinBtn := prof.customButtons && isPopoutCaptionBtn(a.Name, m)
		if isWinBtn {
			winBtnCount++
			if math.Abs(float64(a.Bounds.W-kit.WindowCaptionButtonWidth)) > float64(tol) || math.Abs(float64(a.Bounds.H-topH)) > float64(tol) {
				t.Errorf("%s: 自绘按钮 %q 尺寸异常: %+v", ctx, a.Name, a.Bounds)
			}
			if a.Bounds.Y < -tol || a.Bounds.X < winW-prof.rightZone-tol || a.Bounds.X+a.Bounds.W > winW+tol {
				t.Errorf("%s: 自绘按钮 %q 越出右上角按钮区: %+v (winW=%.1f)", ctx, a.Name, a.Bounds, winW)
			}
		} else {
			if prof.leftZone > 0 && a.Bounds.X < prof.leftZone-tol {
				t.Errorf("%s: 按钮 %q (%+v) 伸进左侧窗口按钮区 (leftZone=%.1f)", ctx, a.Name, a.Bounds, prof.leftZone)
			}
			if prof.rightZone > 0 && a.Bounds.X+a.Bounds.W > winW-prof.rightZone+tol {
				t.Errorf("%s: 按钮 %q (%+v) 伸进右侧窗口按钮区 (winW=%.1f rightZone=%.1f)", ctx, a.Name, a.Bounds, winW, prof.rightZone)
			}
			if a.Bounds.X < -tol || a.Bounds.X+a.Bounds.W > winW+tol {
				t.Errorf("%s: 按钮 %q (%+v) 溢出窗口边界 [0, %.1f]", ctx, a.Name, a.Bounds, winW)
			}
		}
		for j := i + 1; j < len(btns); j++ {
			b := btns[j]
			if popoutRectsOverlap(a.Bounds, b.Bounds, tol) {
				t.Errorf("%s: 顶栏按钮重叠: %q(%+v) vs %q(%+v)", ctx, a.Name, a.Bounds, b.Name, b.Bounds)
			}
		}
		if tt.DragRegionAt(a.Bounds.Center()) {
			t.Errorf("%s: 按钮 %q 中心 %+v 被拖动区盖住", ctx, a.Name, a.Bounds.Center())
		}
	}
	if prof.customButtons {
		if winBtnCount != 3 {
			t.Errorf("%s: Windows 副窗口应有 3 枚自绘按钮，实际 %d", ctx, winBtnCount)
		}
		if mr := tt.MaximizeButton(); math.Abs(float64(mr.W-kit.WindowCaptionButtonWidth)) > float64(tol) ||
			math.Abs(float64(mr.H-topH)) > float64(tol) || math.Abs(float64(mr.X-(winW-kit.WindowCaptionButtonWidth*2))) > float64(tol) {
			t.Errorf("%s: MaximizeButton() 异常: %+v (winW=%.1f)", ctx, mr, winW)
		}
	}
}

func TestPopoutWindowOptionsUnifiedHeight(t *testing.T) {
	for _, goos := range []string{"darwin", "windows", "linux"} {
		t.Run(goos, func(t *testing.T) {
			var gotOpts []mygo.WindowOptions
			var gotWins []*maxStatePopoutWin
			a := &state.App{
				CurrentID: "s-1",
				RT:        &state.Runtime{},
				Prefs:     state.DefaultPreferences(),
				Views:     map[string]*state.SessionView{"s-1": {Id: "s-1"}},
				Host: state.HostBridgeState{
					NewPopoutWindow: func(opts mygo.WindowOptions) state.PopoutWindow {
						gotOpts = append(gotOpts, opts)
						fw := &maxStatePopoutWin{}
						gotWins = append(gotWins, fw)
						return fw
					},
				},
			}
			h := &Host{
				WindowChromeHost: WindowChromeHost{PlatformOS: goos},
				SessionPopoutHost: SessionPopoutHost{
					SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立会话" }},
				},
				PanelPopoutMetaHost: PanelPopoutMetaHost{
					DetachPanelTab: func(tabID int, winID string) (statewf.PanelTabRef, bool) {
						return statewf.PanelTabRef{
							ID:    tabID,
							Kind:  string(state.PanelFiles),
							Owner: statewf.PanelOwnerKey{WindowID: winID, SessionID: "s-1"},
						}, true
					},
					PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
				},
			}
			OpenSessionWindow(a, h, "s-1")
			PopoutPanelTab(a, h, 9)
			if len(gotOpts) != 2 {
				t.Fatalf("应创建 2 个副窗口，实际 %d", len(gotOpts))
			}
			for i, opts := range gotOpts {
				if opts.TitleBarHeight != int(kit.MainToolbarHeight) {
					t.Errorf("%s win[%d]: TitleBarHeight=%d, want %d", goos, i, opts.TitleBarHeight, int(kit.MainToolbarHeight))
				}
				switch goos {
				case "darwin":
					if opts.TitleBarStyle != mygo.TitleBarHiddenInset || opts.HideWindowButtons {
						t.Errorf("%s win[%d]: darwin 选项异常 %+v", goos, i, opts)
					}
				case "windows":
					if !opts.HideWindowButtons || !gotWins[i].autoHideMenuBar {
						t.Errorf("%s win[%d]: windows 应隐藏原生按钮并自动隐藏菜单栏", goos, i)
					}
				case "linux":
					if opts.TitleBarStyle != mygo.TitleBarHidden || opts.HideWindowButtons {
						t.Errorf("%s win[%d]: linux 选项异常 %+v", goos, i, opts)
					}
				}
			}
		})
	}
}

func TestPopoutWindowChromeLayoutMatrix(t *testing.T) {
	m := locales.In("zh-Hans")
	longTitle := "这是一段非常非常长的标题用于验证最小宽度下先省略且不挤出右侧按钮"
	for _, prof := range popoutChromeProfiles {
		t.Run(prof.name, func(t *testing.T) {
			p := theme.Compute(false, theme.AccentBlue, 0.5)
			p.Reduced = true

			// 1. 独立会话窗口（默认 780 与最小 460）
			var swBody ui.Element
			aSess := &state.App{
				CurrentID: "s-pop",
				RT:        &state.Runtime{},
				Prefs:     state.DefaultPreferences(),
				Views:     map[string]*state.SessionView{"s-pop": {Id: "s-pop", Messages: []*state.ChatMessage{{Id: 1, Mine: true, Text: "hi", Done: true}}}},
			}
			hSess := &Host{
				WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
				SessionPopoutHost: SessionPopoutHost{
					SessionActions: &stubSessionActions{titleByID: func(string) string { return longTitle }},
					BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {
						swBody = ui.Box().Key("sw-body-marker").Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
					},
				},
			}
			sw := &state.SessionPopoutWindow{SessionID: "s-pop", Win: &maxStatePopoutWin{}}
			vSess := newView(aSess, hSess)
			ttSess := ui.NewTester(func() {
				theme.Bind(ui.NewSignal(p))
				vSess.buildSessionWindowView(sw)
			}, 780, 640)
			ttSess.SetLocale("zh-Hans")
			ttSess.SetTitleBar(prof.bar)
			for _, winW := range []float32{780, 460} {
				ttSess.Resize(winW, 640)
				ttSess.Frame()
				assertReactiveClean(t, ttSess)
				ctx := fmt.Sprintf("session/%s/w=%.0f", prof.name, winW)
				assertPopoutTopBarInvariants(t, ttSess, prof, winW, kit.MainToolbarHeight, swBody, ctx)
				if _, ok := ttSess.AccessByRole(ui.RoleButton, m.WindowPin()); !ok {
					t.Fatalf("%s: 找不到置顶按钮", ctx)
				}
				if _, ok := ttSess.AccessByRole(ui.RoleButton, m.WindowOpenInMain()); !ok {
					t.Fatalf("%s: 找不到回到主窗口按钮", ctx)
				}
				if titleRect, ok := ttSess.Find(longTitle); ok {
					if prof.name == "mac-fullscreen" && titleRect.X > 36 {
						t.Errorf("%s: Mac 全屏会话窗标题左侧未收回: x=%.1f", ctx, titleRect.X)
					}
					if prof.name == "linux-left" && titleRect.X < prof.leftZone+8 {
						t.Errorf("%s: Linux 左侧按钮下标题未让开: x=%.1f leftZone=%.1f", ctx, titleRect.X, prof.leftZone)
					}
				}
			}
			// 验证 Toast 随 bar.Height 动态调整（40→48, 48→56）。
			ttSess.Resize(780, 640)
			aSess.EnqueuePopoutToast(sw, &sw.PendingToasts, sw.Win, ui.Toast{ID: "t1", Type: "info", Title: "顶栏偏移测试"})
			ttSess.Frame()
			ttSess.Frame()
			if r, ok := ttSess.Find("顶栏偏移测试"); !ok || r.Y < 47 {
				t.Errorf("session/%s: Toast 顶部偏移应 >= 48，got ok=%v rect=%+v", prof.name, ok, r)
			}
			ttSess.SetTitleBar(ui.TitleBar{Height: 48, Left: prof.bar.Left, Right: prof.bar.Right})
			ttSess.Frame()
			if r, ok := ttSess.Find("顶栏偏移测试"); !ok || r.Y < 55 {
				t.Errorf("session/%s: bar.Height=48 后 Toast 偏移应 >= 56，got ok=%v rect=%+v", prof.name, ok, r)
			}
			ttSess.Close()

			// 2. 独立面板窗口（普通长标题 & 内联多标签条，默认 720 与最小 360）
			for _, inline := range []bool{false, true} {
				var pwBody ui.Element
				aPan := &state.App{CurrentID: "s-main", Prefs: state.DefaultPreferences()}
				pw := &PanelPopoutWindow{
					ID:       3,
					WindowID: state.PanelWindowID(3),
					TabRef:   statewf.PanelTabRef{ID: 3, Kind: string(state.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(3), SessionID: "s-main"}},
					Win:      &maxStatePopoutWin{},
				}
				hPan := &Host{
					WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
					PanelPopoutMetaHost: PanelPopoutMetaHost{
						PanelTabIcon:  func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
						PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return longTitle },
						PanelTabMeta: func(int, string, locales.Messages) (stateplugins.PanelTabMeta, bool) {
							if !inline {
								return stateplugins.PanelTabMeta{Title: longTitle}, true
							}
							return stateplugins.PanelTabMeta{
								InlineTabs: []stateplugins.PanelInlineTab{
									{ID: "t1", Title: "标签一非常长非常长", Active: true, Closable: true, OnSelect: func() {}, OnClose: func() {}},
									{ID: "t2", Title: "标签二非常长非常长", Closable: true, OnSelect: func() {}, OnClose: func() {}},
									{ID: "t3", Title: "标签三非常长非常长", Closable: true, OnSelect: func() {}, OnClose: func() {}},
								},
								OnNewInlineTab: func() {},
							}, true
						},
						BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
							pwBody = ui.Box().Key("pw-body-marker").Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
						},
					},
					panelWindows: []*PanelPopoutWindow{pw},
				}
				vPan := newView(aPan, hPan)
				ttPan := ui.NewTester(func() {
					theme.Bind(ui.NewSignal(p))
					vPan.buildPanelWindowView(pw)
				}, 720, 560)
				ttPan.SetLocale("zh-Hans")
				ttPan.SetTitleBar(prof.bar)
				for _, winW := range []float32{720, 360} {
					ttPan.Resize(winW, 560)
					ttPan.Frame()
					assertReactiveClean(t, ttPan)
					ctx := fmt.Sprintf("panel(inline=%v)/%s/w=%.0f", inline, prof.name, winW)
					assertPopoutTopBarInvariants(t, ttPan, prof, winW, kit.MainToolbarHeight, pwBody, ctx)
					if _, ok := ttPan.AccessByRole(ui.RoleButton, m.WindowPin()); !ok {
						t.Fatalf("%s: 找不到置顶按钮", ctx)
					}
					if _, ok := ttPan.AccessByRole(ui.RoleButton, m.WindowDockToMain()); !ok {
						t.Fatalf("%s: 找不到停靠回主窗口按钮", ctx)
					}
					if !inline {
						if titleRect, ok := ttPan.Find(longTitle); ok {
							if prof.name == "mac-fullscreen" && titleRect.X > 36 {
								t.Errorf("%s: Mac 全屏面板窗标题左侧未收回: x=%.1f", ctx, titleRect.X)
							}
							if prof.name == "linux-left" && titleRect.X < prof.leftZone+8 {
								t.Errorf("%s: Linux 左侧按钮下标题未让开: x=%.1f leftZone=%.1f", ctx, titleRect.X, prof.leftZone)
							}
						}
					}
				}
				ttPan.Close()
			}
		})
	}
}

func TestPopoutWindowsCaptionMaximizeFollowsWindowState(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	cases := []struct {
		name  string
		mount func(a *state.App, fw *maxStatePopoutWin) (func(), *state.WindowScope)
	}{
		{
			name: "session",
			mount: func(a *state.App, fw *maxStatePopoutWin) (func(), *state.WindowScope) {
				sw := &state.SessionPopoutWindow{SessionID: "s-max", Win: fw}
				sc := sw.EnsureScope(a)
				h := &Host{WindowChromeHost: WindowChromeHost{PlatformOS: "windows"}}
				v := newView(a, h)
				return func() { v.buildSessionWindowView(sw) }, sc
			},
		},
		{
			name: "panel",
			mount: func(a *state.App, fw *maxStatePopoutWin) (func(), *state.WindowScope) {
				pw := &PanelPopoutWindow{
					ID:       5,
					WindowID: state.PanelWindowID(5),
					TabRef:   statewf.PanelTabRef{ID: 5, Kind: string(state.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(5), SessionID: "s-max"}},
					Win:      fw,
				}
				sc := pw.EnsureScope(a)
				h := &Host{
					WindowChromeHost: WindowChromeHost{PlatformOS: "windows"},
					PanelPopoutMetaHost: PanelPopoutMetaHost{
						PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
					},
					panelWindows: []*PanelPopoutWindow{pw},
				}
				v := newView(a, h)
				return func() { v.buildPanelWindowView(pw) }, sc
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := &state.App{CurrentID: "s-max", Prefs: state.DefaultPreferences()}
			fw := &maxStatePopoutWin{}
			render, sc := tc.mount(a, fw)
			tt := ui.NewTester(func() {
				theme.Bind(ui.NewSignal(p))
				render()
			}, 720, 560)
			tt.SetLocale("zh-Hans")
			tt.Frame()

			maxBtn, ok := tt.AccessByRole(ui.RoleButton, zh.WindowMaximizeLabel())
			if !ok {
				t.Fatalf("未最大化时应显示「%s」", zh.WindowMaximizeLabel())
			}
			imgBefore := tt.Image()
			crop := make([]byte, 0, int(maxBtn.Bounds.W*maxBtn.Bounds.H)*4)
			for y := int(maxBtn.Bounds.Y); y < int(maxBtn.Bounds.Y+maxBtn.Bounds.H); y++ {
				for x := int(maxBtn.Bounds.X); x < int(maxBtn.Bounds.X+maxBtn.Bounds.W); x++ {
					c := imgBefore.RGBAAt(x, y)
					crop = append(crop, c.R, c.G, c.B, c.A)
				}
			}

			fw.maximized = true
			if fw.onMaximize == nil {
				t.Fatal("未注册 OnMaximize 监听")
			}
			fw.onMaximize()
			tt.Frame()
			if !sc.Maximized {
				t.Fatal("OnMaximize 后 WindowScope.Maximized 应为 true")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, zh.WindowRestoreLabel()); !ok {
				t.Fatalf("最大化后应显示「%s」", zh.WindowRestoreLabel())
			}
			imgAfter := tt.Image()
			diffPx, idx := 0, 0
			for y := int(maxBtn.Bounds.Y); y < int(maxBtn.Bounds.Y+maxBtn.Bounds.H); y++ {
				for x := int(maxBtn.Bounds.X); x < int(maxBtn.Bounds.X+maxBtn.Bounds.W); x++ {
					c := imgAfter.RGBAAt(x, y)
					if c.R != crop[idx] || c.G != crop[idx+1] || c.B != crop[idx+2] || c.A != crop[idx+3] {
						diffPx++
					}
					idx += 4
				}
			}
			if diffPx == 0 {
				t.Fatal("最大化后图标应从 Square 切换到 Copy，像素无变化")
			}

			tt.SetLocale("en")
			tt.Frame()
			if _, ok := tt.AccessByRole(ui.RoleButton, en.WindowRestoreLabel()); !ok {
				t.Fatalf("英文最大化后应显示 %q", en.WindowRestoreLabel())
			}

			fw.maximized = false
			fw.onUnmaximize()
			tt.Frame()
			if sc.Maximized {
				t.Fatal("OnUnmaximize 后 WindowScope.Maximized 应为 false")
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, en.WindowMaximizeLabel()); !ok {
				t.Fatalf("英文还原后应显示 %q", en.WindowMaximizeLabel())
			}

			tt.Close()
			if fw.offMaxCalls != 1 || fw.offUnmCalls != 1 || fw.onMaximize != nil || fw.onUnmaximize != nil {
				t.Fatalf("关闭副窗口应释放监听：offMax=%d offUnm=%d", fw.offMaxCalls, fw.offUnmCalls)
			}
		})
	}
}

func savePopoutChromeShot(t *testing.T, tt *ui.Tester, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	path := filepath.Join(dir, name+".png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建截图失败: %v", err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("编码截图失败: %v", err)
	}
	t.Logf("saved shot: %s", path)
}

func TestDumpChrome2PopoutScreenshots(t *testing.T) {
	dir := strings.TrimSpace(os.Getenv("PLUME_DUMP_CHROME2_SHOTS"))
	if dir == "" {
		t.Skip("未设置 PLUME_DUMP_CHROME2_SHOTS，跳过截图导出")
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	for _, prof := range popoutChromeProfiles {
		if prof.name == "mac-fullscreen" {
			continue
		}
		// 独立会话窗
		aSess := &state.App{
			CurrentID: "s-shot",
			RT:        &state.Runtime{},
			Prefs:     state.DefaultPreferences(),
			Views:     map[string]*state.SessionView{"s-shot": {Id: "s-shot"}},
		}
		hSess := &Host{
			WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
			SessionPopoutHost: SessionPopoutHost{
				SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立会话窗口 · " + prof.name }},
				BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(8)).Children(func() {
						ui.Text("独立会话主体区域（顶栏高 40px）").Style(s.FontSize(14), s.TextColor(p.InkMuted))
					})
				},
			},
		}
		sw := &state.SessionPopoutWindow{SessionID: "s-shot", Win: &maxStatePopoutWin{}}
		vSess := newView(aSess, hSess)
		ttSess := ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			vSess.buildSessionWindowView(sw)
		}, 780, 420)
		ttSess.SetLocale("zh-Hans")
		ttSess.SetTitleBar(prof.bar)
		ttSess.Frame()
		savePopoutChromeShot(t, ttSess, dir, "popout_session_"+prof.name)
		ttSess.Close()

		// 独立面板窗
		aPan := &state.App{CurrentID: "s-shot", Prefs: state.DefaultPreferences()}
		pw := &PanelPopoutWindow{
			ID:       4,
			WindowID: state.PanelWindowID(4),
			TabRef:   statewf.PanelTabRef{ID: 4, Kind: string(state.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(4), SessionID: "s-shot"}},
			Win:      &maxStatePopoutWin{},
		}
		hPan := &Host{
			WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
			PanelPopoutMetaHost: PanelPopoutMetaHost{
				PanelTabIcon:  func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
				PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "独立面板窗口 · " + prof.name },
				BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(8)).Children(func() {
						ui.Text("独立面板主体区域（顶栏高 40px）").Style(s.FontSize(14), s.TextColor(p.InkMuted))
					})
				},
			},
			panelWindows: []*PanelPopoutWindow{pw},
		}
		vPan := newView(aPan, hPan)
		ttPan := ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			vPan.buildPanelWindowView(pw)
		}, 720, 420)
		ttPan.SetLocale("zh-Hans")
		ttPan.SetTitleBar(prof.bar)
		ttPan.Frame()
		savePopoutChromeShot(t, ttPan, dir, "popout_panel_"+prof.name)
		ttPan.Close()
	}
}

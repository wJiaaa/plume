// windows_chrome_layout_test.go 验证独立会话窗与独立面板窗在三端（含 Mac 全屏、Linux 左右按钮、最小宽）下的 40px 顶栏几何、命中、Toast 偏移与 Windows 最大化状态联动。
package windows

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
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
	minimizeCalls   int
	maximizeCalls   int
	unmaximizeCalls int
	restoreCalls    int
	onWindowMethod  func(method string)
}

func (w *maxStatePopoutWin) IsFocused() bool {
	if w.onWindowMethod != nil {
		w.onWindowMethod("IsFocused")
	}
	return w.hookablePanelPopoutWin.IsFocused()
}

func (w *maxStatePopoutWin) IsMaximized() bool { return w.maximized }
func (w *maxStatePopoutWin) Maximize()         { w.maximizeCalls++; w.maximized = true }
func (w *maxStatePopoutWin) Unmaximize()       { w.unmaximizeCalls++; w.maximized = false }
func (w *maxStatePopoutWin) Restore()          { w.restoreCalls++ }
func (w *maxStatePopoutWin) Minimize()         { w.minimizeCalls++ }
func (w *maxStatePopoutWin) SetAutoHideMenuBar(v bool) {
	if w.onWindowMethod != nil {
		w.onWindowMethod("SetAutoHideMenuBar")
	}
	w.autoHideMenuBar = v
}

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
			a := &state.App{
				CurrentID: "s-1",
				RT:        &state.Runtime{},
				Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
				Views:     map[string]*state.SessionView{"s-1": {Id: "s-1"}},
				Host: state.HostBridgeState{
					NewPopoutWindow: func(opts mygo.WindowOptions) state.PopoutWindow {
						gotOpts = append(gotOpts, opts)
						return &maxStatePopoutWin{}
					},
				},
			}
			h := &Host{Deps: Deps{
				WindowChromeHost: WindowChromeHost{PlatformOS: goos},
				SessionPopoutHost: SessionPopoutHost{
					SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立会话" }},
				},
				PanelPopoutMetaHost: PanelPopoutMetaHost{
					DetachPanelTab: func(tabID int, winID string) (statewf.PanelTabRef, bool) {
						return statewf.PanelTabRef{
							ID:    tabID,
							Kind:  string(statewf.PanelFiles),
							Owner: statewf.PanelOwnerKey{WindowID: winID, SessionID: "s-1"},
						}, true
					},
					PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
				},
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
					if !opts.HideWindowButtons || !opts.AutoHideMenuBar {
						t.Errorf("%s win[%d]: windows 应隐藏原生按钮并在建窗选项启用自动隐藏菜单栏: %+v", goos, i, opts)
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
			sessPrefs := prefs.DefaultPreferences()
			sessPrefs.ReduceMotion = "on"
			aSess := &state.App{
				CurrentID: "s-pop",
				RT:        &state.Runtime{},
				Prefs:     prefs.NewStore(sessPrefs),
				Views:     map[string]*state.SessionView{"s-pop": {Id: "s-pop", Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "hi", Done: true}}}},
			}
			hSess := &Host{Deps: Deps{
				WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
				SessionPopoutHost: SessionPopoutHost{
					SessionActions: &stubSessionActions{titleByID: func(string) string { return longTitle }},
					BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {
						swBody = ui.Box().Key("sw-body-marker").Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill))
					},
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
				panPrefs := prefs.DefaultPreferences()
				panPrefs.ReduceMotion = "on"
				aPan := &state.App{CurrentID: "s-main", Prefs: prefs.NewStore(panPrefs)}
				pw := &PanelPopoutWindow{
					ID:       3,
					WindowID: state.PanelWindowID(3),
					TabRef:   statewf.PanelTabRef{ID: 3, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(3), SessionID: "s-main"}},
					Win:      &maxStatePopoutWin{},
				}
				hPan := &Host{Deps: Deps{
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
				h := &Host{Deps: Deps{WindowChromeHost: WindowChromeHost{PlatformOS: "windows"}}}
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
					TabRef:   statewf.PanelTabRef{ID: 5, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(5), SessionID: "s-max"}},
					Win:      fw,
				}
				sc := pw.EnsureScope(a)
				h := &Host{Deps: Deps{
					WindowChromeHost: WindowChromeHost{PlatformOS: "windows"},
					PanelPopoutMetaHost: PanelPopoutMetaHost{
						PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
					},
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
			a := &state.App{CurrentID: "s-max", Prefs: prefs.NewStore(prefs.DefaultPreferences())}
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

func TestPopoutWindowsBindHandleBeforeFirstWindowCallAndDispatchCaptionActions(t *testing.T) {
	t.Run("建窗后首次窗口方法调用前已写入句柄", func(t *testing.T) {
		var a *state.App
		var h *Host
		var violations []string
		a = &state.App{
			CurrentID: "s-1",
			RT:        &state.Runtime{},
			Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
			Views:     map[string]*state.SessionView{"s-1": {Id: "s-1"}},
			Host: state.HostBridgeState{
				NewPopoutWindow: func(opts mygo.WindowOptions) state.PopoutWindow {
					var fw *maxStatePopoutWin
					fw = &maxStatePopoutWin{
						onWindowMethod: func(method string) {
							if sw := a.SessionWindows["s-1"]; sw != nil && sw.Win == fw {
								return
							}
							for _, pw := range h.panelWindows {
								if pw != nil && pw.Win == fw {
									return
								}
							}
							violations = append(violations, method)
						},
					}
					return fw
				},
			},
		}
		h = &Host{Deps: Deps{
			WindowChromeHost: WindowChromeHost{PlatformOS: "windows"},
			SessionPopoutHost: SessionPopoutHost{
				SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立会话" }},
			},
			PanelPopoutMetaHost: PanelPopoutMetaHost{
				DetachPanelTab: func(tabID int, winID string) (statewf.PanelTabRef, bool) {
					return statewf.PanelTabRef{
						ID:    tabID,
						Kind:  string(statewf.PanelFiles),
						Owner: statewf.PanelOwnerKey{WindowID: winID, SessionID: "s-1"},
					}, true
				},
				PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
			},
		}}
		OpenSessionWindow(a, h, "s-1")
		PopoutPanelTab(a, h, 9)
		if len(violations) > 0 {
			t.Fatalf("在 sw.Win/pw.Win 赋值前调用了会触发 settleShow 挂载视图的窗口方法：%v", violations)
		}
	})

	t.Run("点击最小化最大化还原与关闭生效且支持延后挂载句柄", func(t *testing.T) {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = true
		zh := locales.In("zh-Hans")

		cases := []struct {
			name  string
			setup func(a *state.App) (render func(), bindWin func(fw *maxStatePopoutWin))
		}{
			{
				name: "session",
				setup: func(a *state.App) (func(), func(*maxStatePopoutWin)) {
					sw := &state.SessionPopoutWindow{SessionID: "s-act"}
					h := &Host{Deps: Deps{WindowChromeHost: WindowChromeHost{PlatformOS: "windows"}}}
					v := newView(a, h)
					return func() { v.buildSessionWindowView(sw) }, func(fw *maxStatePopoutWin) { sw.Win = fw }
				},
			},
			{
				name: "panel",
				setup: func(a *state.App) (func(), func(*maxStatePopoutWin)) {
					pw := &PanelPopoutWindow{
						ID:       6,
						WindowID: state.PanelWindowID(6),
						TabRef:   statewf.PanelTabRef{ID: 6, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(6), SessionID: "s-act"}},
					}
					h := &Host{
						Deps: Deps{
							WindowChromeHost: WindowChromeHost{PlatformOS: "windows"},
							PanelPopoutMetaHost: PanelPopoutMetaHost{
								PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "文件" },
							},
						},
						panelWindows: []*PanelPopoutWindow{pw},
					}
					v := newView(a, h)
					return func() { v.buildPanelWindowView(pw) }, func(fw *maxStatePopoutWin) { pw.Win = fw }
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a := &state.App{CurrentID: "s-act", Prefs: prefs.NewStore(prefs.DefaultPreferences())}
				render, bindWin := tc.setup(a)
				tt := ui.NewTester(func() {
					theme.Bind(ui.NewSignal(p))
					render()
				}, 720, 560)
				t.Cleanup(tt.Close)
				tt.SetLocale("zh-Hans")
				tt.Frame()

				fw := &maxStatePopoutWin{}
				bindWin(fw)

				if err := tt.Click(zh.WindowMinimizeLabel()); err != nil {
					t.Fatalf("点击最小化失败：%v", err)
				}
				if err := tt.Click(zh.WindowMaximizeLabel()); err != nil {
					t.Fatalf("点击最大化失败：%v", err)
				}
				// 窗口已最大化后再点击同一按钮，应调用 Unmaximize 而非仅还原最小化的 Restore。
				if err := tt.Click(zh.WindowMaximizeLabel()); err != nil {
					t.Fatalf("再次点击最大化/还原按钮失败：%v", err)
				}
				if err := tt.Click(zh.WindowCloseLabel()); err != nil {
					t.Fatalf("点击关闭失败：%v", err)
				}
				if fw.minimizeCalls != 1 || fw.maximizeCalls != 1 || fw.unmaximizeCalls != 1 || fw.restoreCalls != 0 || !fw.closed {
					t.Fatalf("副窗控制钮调用异常：min=%d max=%d unmax=%d restore=%d closed=%v",
						fw.minimizeCalls, fw.maximizeCalls, fw.unmaximizeCalls, fw.restoreCalls, fw.closed)
				}
				assertReactiveClean(t, tt)
			})
		}
	})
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
			Prefs:     prefs.NewStore(prefs.DefaultPreferences()),
			Views:     map[string]*state.SessionView{"s-shot": {Id: "s-shot"}},
		}
		hSess := &Host{Deps: Deps{
			WindowChromeHost: WindowChromeHost{PlatformOS: prof.goos},
			SessionPopoutHost: SessionPopoutHost{
				SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立会话窗口 · " + prof.name }},
				BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {
					ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill), s.Padding(24), s.Gap(8)).Children(func() {
						ui.Text("独立会话主体区域（顶栏高 40px）").Style(s.FontSize(14), s.TextColor(p.InkMuted))
					})
				},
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
		aPan := &state.App{CurrentID: "s-shot", Prefs: prefs.NewStore(prefs.DefaultPreferences())}
		pw := &PanelPopoutWindow{
			ID:       4,
			WindowID: state.PanelWindowID(4),
			TabRef:   statewf.PanelTabRef{ID: 4, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(4), SessionID: "s-shot"}},
			Win:      &maxStatePopoutWin{},
		}
		hPan := &Host{Deps: Deps{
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

func saveSubwinMotionStrip(t *testing.T, name string, frames []image.Image) {
	t.Helper()
	if os.Getenv("PLUME_CHROME3_SHOTS") != "1" || len(frames) == 0 {
		return
	}
	dir := filepath.Join("..", "..", "..", "..", "notes", "agy", "shots", "chrome-3")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const gap = 6
	maxW, totalH := 0, 0
	for i, img := range frames {
		b := img.Bounds()
		if b.Dx() > maxW {
			maxW = b.Dx()
		}
		totalH += b.Dy()
		if i > 0 {
			totalH += gap
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, maxW, totalH))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{226, 232, 240, 255}}, image.Point{}, draw.Src)
	y := 0
	for _, img := range frames {
		b := img.Bounds()
		draw.Draw(dst, image.Rect(0, y, b.Dx(), y+b.Dy()), img, b.Min, draw.Src)
		y += b.Dy() + gap
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(f, dst); err != nil {
		t.Fatal(err)
	}
}

func cropSubwinTopStrip(img image.Image, h int) image.Image {
	b := img.Bounds()
	rect := image.Rect(b.Min.X, b.Min.Y, b.Max.X, min(b.Max.Y, b.Min.Y+h))
	out := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(out, out.Bounds(), img, rect.Min, draw.Src)
	return out
}

func titleInkTotal(img *image.RGBA, r ui.Rect) float64 {
	b := img.Bounds()
	x0 := max(b.Min.X, int(math.Floor(float64(r.X)))-2)
	y0 := max(b.Min.Y, int(math.Floor(float64(r.Y)))-2)
	x1 := min(b.Max.X, int(math.Ceil(float64(r.X+r.W)))+2)
	y1 := min(b.Max.Y, int(math.Ceil(float64(r.Y+r.H)))+2)
	var sum float64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			lum := 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
			if lum < 245 {
				sum += (255 - lum) / 255
			}
		}
	}
	return sum
}

func assertSubwinTitleSmooth(t *testing.T, label string, xs []float32, wantX float32) {
	t.Helper()
	if len(xs) == 0 {
		t.Fatalf("%s: 没有采集到标题坐标", label)
	}
	lo, hi := xs[0], xs[0]
	for _, x := range xs[1:] {
		lo, hi = min(lo, x), max(hi, x)
	}
	span := hi - lo
	if span < 50 {
		t.Fatalf("%s: 标题总位移异常偏小 span=%.2f xs=%v", label, span, xs)
	}
	dir := float32(1)
	if xs[len(xs)-1] < xs[0] {
		dir = -1
	}
	for i := 1; i < len(xs); i++ {
		delta := xs[i] - xs[i-1]
		if delta*dir < -0.5 {
			t.Errorf("%s 第 %d 帧方向反转: prev=%.2f cur=%.2f", label, i, xs[i-1], xs[i])
		}
		if float32(math.Abs(float64(delta))) > span*0.24+0.5 {
			t.Errorf("%s 第 %d 帧单帧跳变过大: prev=%.2f cur=%.2f span=%.2f", label, i, xs[i-1], xs[i], span)
		}
	}
	if len(xs) > 13 && math.Abs(float64(xs[13]-wantX)) > 0.5 {
		t.Errorf("%s 第 13 帧（≈208ms）尚未落位 %.2f: got=%.2f", label, wantX, xs[13])
	}
}

func TestPopoutTitleStyleSpacingAndFullscreenSmooth(t *testing.T) {
	m := locales.In("zh-Hans")
	macBar := popoutChromeProfiles[0].bar
	title := "副窗口标题统一验证"

	buildPair := func(reduced bool, bar ui.TitleBar) (sessTT, panTT *ui.Tester, sessPrefs, panPrefs prefs.Preferences) {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.Reduced = reduced
		sessPrefs = prefs.DefaultPreferences()
		panPrefs = prefs.DefaultPreferences()
		if reduced {
			sessPrefs.ReduceMotion = "on"
			panPrefs.ReduceMotion = "on"
		} else {
			sessPrefs.ReduceMotion = "off"
			panPrefs.ReduceMotion = "off"
		}
		aSess := &state.App{
			CurrentID: "s-style",
			RT:        &state.Runtime{},
			Prefs:     prefs.NewStore(sessPrefs),
			Views:     map[string]*state.SessionView{"s-style": {Id: "s-style"}},
		}
		hSess := &Host{Deps: Deps{
			WindowChromeHost: WindowChromeHost{PlatformOS: "darwin"},
			SessionPopoutHost: SessionPopoutHost{
				SessionActions:   &stubSessionActions{titleByID: func(string) string { return title }},
				BuildChatPaneFor: func(_ *state.WindowScope, _ *state.PaneScope) {},
			},
		},
		}
		sw := &state.SessionPopoutWindow{SessionID: "s-style", Win: &maxStatePopoutWin{}}
		vSess := newView(aSess, hSess)
		sessTT = ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			vSess.buildSessionWindowView(sw)
		}, 720, 420)
		sessTT.SetLocale("zh-Hans")
		sessTT.SetTitleBar(bar)
		sessTT.Advance(time.Second)
		sessTT.Frame()

		aPan := &state.App{CurrentID: "s-style", Prefs: prefs.NewStore(panPrefs)}
		pw := &PanelPopoutWindow{
			ID:       8,
			WindowID: state.PanelWindowID(8),
			TabRef:   statewf.PanelTabRef{ID: 8, Kind: string(statewf.PanelFiles), Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(8), SessionID: "s-style"}},
			Win:      &maxStatePopoutWin{},
		}
		hPan := &Host{Deps: Deps{
			WindowChromeHost: WindowChromeHost{PlatformOS: "darwin"},
			PanelPopoutMetaHost: PanelPopoutMetaHost{
				PanelTabIcon:               func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
				PanelTabLabel:              func(statewf.PanelTabRef, locales.Messages) string { return title },
				BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {},
			},
		},
			panelWindows: []*PanelPopoutWindow{pw},
		}
		vPan := newView(aPan, hPan)
		panTT = ui.NewTester(func() {
			theme.Bind(ui.NewSignal(p))
			vPan.buildPanelWindowView(pw)
		}, 720, 420)
		panTT.SetLocale("zh-Hans")
		panTT.SetTitleBar(bar)
		panTT.Advance(time.Second)
		panTT.Frame()
		return sessTT, panTT, sessPrefs, panPrefs
	}

	// 1. 按钮间距统一为 32px，标题墨迹粗细一致（统一为常规粗细，非 600 加粗）。
	sessTT, panTT, _, _ := buildPair(true, macBar)
	defer sessTT.Close()
	defer panTT.Close()
	btnDist := func(tt *ui.Tester, dockLabel string) float32 {
		pin, okP := tt.AccessByRole(ui.RoleButton, m.WindowPin())
		dock, okD := tt.AccessByRole(ui.RoleButton, dockLabel)
		if !okP || !okD {
			t.Fatalf("找不到置顶或回主窗按钮: pin=%v dock=%v", okP, okD)
		}
		return dock.Bounds.Center().X - pin.Bounds.Center().X
	}
	sessDist := btnDist(sessTT, m.WindowOpenInMain())
	panDist := btnDist(panTT, m.WindowDockToMain())
	if math.Abs(float64(sessDist-32)) > 0.5 || math.Abs(float64(panDist-32)) > 0.5 {
		t.Errorf("副窗口置顶与回主窗按钮中心距应统一为 32px: session=%.2f panel=%.2f", sessDist, panDist)
	}
	sessTR, okST := sessTT.Find(title)
	panTR, okPT := panTT.Find(title)
	if !okST || !okPT {
		t.Fatalf("找不到副窗口标题: sess=%v pan=%v", okST, okPT)
	}
	sessInk := titleInkTotal(sessTT.Image(), sessTR)
	panInk := titleInkTotal(panTT.Image(), panTR)
	if sessInk <= 0 || math.Abs(panInk-sessInk)/sessInk > 0.08 {
		t.Errorf("面板窗标题粗细/字号应与会话窗一致: sessInk=%.1f panInk=%.1f sessRect=%+v panRect=%+v", sessInk, panInk, sessTR, panTR)
	}
	saveSubwinMotionStrip(t, "1.8-popout-style-compare.png", []image.Image{
		cropSubwinTopStrip(sessTT.Image(), 48),
		cropSubwinTopStrip(panTT.Image(), 48),
	})

	// 2. Mac 全屏启动首帧直达。
	sessFS, panFS, _, _ := buildPair(false, ui.TitleBar{})
	defer sessFS.Close()
	defer panFS.Close()
	if r, ok := sessFS.Find(title); !ok || r.X > 40 {
		t.Errorf("全屏启动会话窗标题应直达左侧: ok=%v rect=%+v", ok, r)
	}
	if r, ok := panFS.Find(title); !ok || r.X > 40 {
		t.Errorf("全屏启动面板窗标题应直达左侧: ok=%v rect=%+v", ok, r)
	}

	// 3. Mac 进出全屏时两个副窗口标题 180ms 平滑移动（<=24%、不反转、208ms 内落位）。
	sessAnim, panAnim, _, _ := buildPair(false, macBar)
	defer sessAnim.Close()
	defer panAnim.Close()
	for _, tc := range []struct {
		name string
		tt   *ui.Tester
	}{
		{name: "session", tt: sessAnim},
		{name: "panel", tt: panAnim},
	} {
		normalRect, ok := tc.tt.Find(title)
		if !ok {
			t.Fatalf("%s 找不到初始标题", tc.name)
		}
		fsWantX := normalRect.X - 70
		run := func(phase string, bar ui.TitleBar, wantX float32) {
			var xs []float32
			var shots []image.Image
			record := func(i int) {
				if r, ok := tc.tt.Find(title); ok {
					xs = append(xs, r.X)
				}
				if i == 0 || i == 2 || i == 4 || i == 6 || i == 9 || i == 14 {
					shots = append(shots, cropSubwinTopStrip(tc.tt.Image(), 48))
				}
			}
			record(0)
			tc.tt.SetTitleBar(bar)
			for i := 1; i <= 20; i++ {
				tc.tt.Frame()
				record(i)
			}
			tc.tt.Advance(time.Second)
			assertSubwinTitleSmooth(t, tc.name+"-"+phase, xs, wantX)
			saveSubwinMotionStrip(t, fmt.Sprintf("1.8-popout-%s-fs-%s.png", tc.name, phase), shots)
		}
		run("enter", ui.TitleBar{}, fsWantX)
		run("exit", macBar, normalRect.X)
	}

	// 4. 减弱动效时进出全屏首帧直接到位。
	sessRed, panRed, _, _ := buildPair(true, macBar)
	defer sessRed.Close()
	defer panRed.Close()
	for _, tc := range []struct {
		name string
		tt   *ui.Tester
	}{
		{name: "session", tt: sessRed},
		{name: "panel", tt: panRed},
	} {
		normalRect, ok := tc.tt.Find(title)
		if !ok {
			t.Fatalf("reduced %s 找不到初始标题", tc.name)
		}
		tc.tt.SetTitleBar(ui.TitleBar{})
		tc.tt.Frame()
		if r, ok := tc.tt.Find(title); !ok || math.Abs(float64(r.X-(normalRect.X-70))) > 0.5 {
			t.Errorf("reduced %s 进全屏应直达 %.1f: ok=%v got=%+v", tc.name, normalRect.X-70, ok, r)
		}
	}
}

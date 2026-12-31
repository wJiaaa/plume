// windows_panel_popout_test.go 验证独立面板窗与独立会话窗的视图挂载、插件浮层/快捷键、灯箱所有权、背景层与作用域隔离。
package windows

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/overlays"
	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func assertReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tt.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

type stubPopoutSlots struct {
	overlayBuilt int
	shortcutHit  int
	shortcutSID  string
}

func (p *stubPopoutSlots) buildPanelOverlays() {
	p.overlayBuilt++
}

func (p *stubPopoutSlots) handleGlobalShortcut(sid string) bool {
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	ui.Shortcut(mod, ui.KeyT, func() {
		p.shortcutHit++
		p.shortcutSID = sid
	})
	return false
}

type stubPanelPopoutWin struct {
	focused    bool
	closed     bool
	focusCalls int
	updates    int
}

func (w *stubPanelPopoutWin) Focus() {
	w.focusCalls++
	w.focused = true
}
func (w *stubPanelPopoutWin) IsFocused() bool     { return w.focused }
func (w *stubPanelPopoutWin) Close()              { w.closed = true }
func (w *stubPanelPopoutWin) SetAlwaysOnTop(bool) {}
func (w *stubPanelPopoutWin) Update(fn func()) {
	w.updates++
	if fn != nil {
		fn()
	}
}
func (w *stubPanelPopoutWin) Bounds() mygo.Rectangle                { return mygo.Rectangle{} }
func (w *stubPanelPopoutWin) OnClose(func(*mygo.CloseEvent)) func() { return func() {} }
func (w *stubPanelPopoutWin) OnClosed(func()) func()                { return func() {} }

type hookablePanelPopoutWin struct {
	stubPanelPopoutWin
	onClose  []func(*mygo.CloseEvent)
	onClosed []func()
	onFocus  []func()
	onBlur   []func()
}

func (w *hookablePanelPopoutWin) OnClose(fn func(*mygo.CloseEvent)) func() {
	w.onClose = append(w.onClose, fn)
	return func() {}
}

func (w *hookablePanelPopoutWin) OnClosed(fn func()) func() {
	w.onClosed = append(w.onClosed, fn)
	return func() {}
}

func (w *hookablePanelPopoutWin) OnFocus(fn func()) func() {
	w.onFocus = append(w.onFocus, fn)
	return func() {}
}

func (w *hookablePanelPopoutWin) OnBlur(fn func()) func() {
	w.onBlur = append(w.onBlur, fn)
	return func() {}
}

func (w *hookablePanelPopoutWin) Close() {
	if w.closed {
		return
	}
	w.closed = true
	for _, fn := range w.onClosed {
		fn()
	}
}

func (w *hookablePanelPopoutWin) triggerFocus() {
	w.focused = true
	for _, fn := range w.onFocus {
		fn()
	}
}

func (w *hookablePanelPopoutWin) triggerBlur() {
	w.focused = false
	for _, fn := range w.onBlur {
		fn()
	}
}

func (w *hookablePanelPopoutWin) triggerOnClose() *mygo.CloseEvent {
	return w.triggerOnCloseWith(&mygo.CloseEvent{})
}

func (w *hookablePanelPopoutWin) triggerOnCloseWith(ev *mygo.CloseEvent) *mygo.CloseEvent {
	for _, fn := range w.onClose {
		fn(ev)
	}
	return ev
}

func TestPanelPopoutViewMountsOverlaysAndShortcuts(t *testing.T) {
	plug := &stubPopoutSlots{}
	a := &state.App{
		CurrentID: "sess-main",
	}
	h := &Host{Deps: Deps{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return icons.Folder },
			PanelTabLabel:        func(statewf.PanelTabRef, locales.Messages) string { return "项目文件" },
			PanelTabHasGitDialog: func(int) bool { return false },
			BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
			},
		},
		PluginSlotsHost: PluginSlotsHost{
			BuildPluginPanelOverlays:   plug.buildPanelOverlays,
			HandlePluginGlobalShortcut: plug.handleGlobalShortcut,
		},
	},
	}

	pw := &PanelPopoutWindow{
		ID:       7,
		WindowID: state.PanelWindowID(7),
		TabRef: statewf.PanelTabRef{
			ID:    11,
			Kind:  string(statewf.PanelFiles),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(7), SessionID: "sess-pop"},
		},
		Win: &stubPanelPopoutWin{focused: true},
	}
	h.panelWindows = []*PanelPopoutWindow{pw}

	v := newView(a, h)
	tester := ui.NewTester(func() {
		v.buildPanelWindowView(pw)
	}, 720, 560)
	tester.Frame()
	assertReactiveClean(t, tester)

	if plug.overlayBuilt == 0 {
		t.Fatal("独立面板弹出窗必须挂接 BuildPluginPanelOverlays")
	}

	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	tester.Key(mod, ui.KeyT)
	tester.Frame()
	assertReactiveClean(t, tester)
	if plug.shortcutHit != 1 || plug.shortcutSID != "sess-pop" {
		t.Fatalf("弹出面板窗应派发全局快捷键给插件并传入 TabRef.Owner.SessionID，got hit=%d sid=%q", plug.shortcutHit, plug.shortcutSID)
	}
}

func TestPanelPopoutWindowOwnsMarkdownImageLightboxAndCleansUpOnClose(t *testing.T) {
	docDir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.Set(x, y, color.RGBA{R: 60, G: 140, B: 230, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	imgPath := filepath.Join(docDir, "diagram.png")
	if err := os.WriteFile(imgPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	a := &state.App{
		Prefs: prefs.NewStore(prefs.Preferences{ReduceMotion: "on"}),
	}
	pw := &PanelPopoutWindow{
		ID:       7,
		WindowID: state.PanelWindowID(7),
		TabRef: statewf.PanelTabRef{
			ID:    11,
			Kind:  string(statewf.PanelPreview),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(7), SessionID: "s1"},
			Key:   filepath.Join(docDir, "README.md"),
		},
	}

	h := &Host{Deps: Deps{
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
			PanelTabLabel:        func(statewf.PanelTabRef, locales.Messages) string { return "README.md" },
			PanelTabHasGitDialog: func(int) bool { return false },
			ClosePanelTab:        func(int, bool) {},
			BuildSinglePanelTabContent: func(_ *state.WindowScope, _ statewf.PanelTabRef, _ float32) {
				btn := ui.ButtonBase().Key("preview-md-img").Style(s.Width(80), s.Height(40)).Label("预览图")
				btn.OnClick(func() {
					overlays.OpenSingleMarkdownImageLightbox(a, docDir, imgPath, "预览图")
				})
			},
		},
	},
		panelWindows: []*PanelPopoutWindow{pw},
	}

	tester := ui.NewTester(func() {
		BuildPanelWindowView(a, h, pw)
	}, 720, 560)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertReactiveClean(t, tester)

	// 1. 在独立面板窗内点击预览图：灯箱必须归属该面板窗的 popout:panel:7，且主窗 IsPopoutPaneID 为 true 避免落到主窗。
	if err := tester.Click("预览图"); err != nil {
		t.Fatalf("点击独立面板窗内图片失败：%v", err)
	}
	tester.Frame()
	assertReactiveClean(t, tester)
	pwWin := pw.EnsureScope(a)
	if pwWin.Lightbox.PeekActive() == nil {
		t.Fatal("独立面板窗点击图片应打开灯箱")
	}
	if pwWin.Lightbox.PeekActive().PaneID != "popout:panel:7" {
		t.Fatalf("独立面板窗灯箱 PaneID 归属错误：got=%q want=%q", pwWin.Lightbox.PeekActive().PaneID, "popout:panel:7")
	}
	if !a.IsPopoutPaneID(pwWin.Lightbox.PeekActive().PaneID) {
		t.Fatalf("面板独立窗灯箱 PaneID 应被主窗识别为独立窗以防错渲染到主窗：%q", pwWin.Lightbox.PeekActive().PaneID)
	}
	if _, ok := tester.Find(locales.In("zh-Hans").LightboxCloseLabel()); !ok {
		t.Fatalf("独立面板窗内应实际挂载灯箱关闭按钮，all=%+v", tester.AccessAll())
	}

	// 2. 关闭独立面板窗时应顺带清理归属该窗的灯箱与 WindowScope。
	ClosePanelWindow(a, h, pw, true)
	if pwWin.Lightbox.PeekActive() != nil || a.Window(state.PanelWindowID(pw.ID)) != nil {
		t.Fatalf("关闭独立面板窗后不应残留归属该窗的灯箱或作用域：got=%+v win=%v", pwWin.Lightbox.PeekActive(), a.Window(state.PanelWindowID(pw.ID)))
	}
}

func TestSessionPopoutViewBackdropAndShiftHeld(t *testing.T) {
	var scopes []string
	a := &state.App{
		CurrentID: "s-pop",
		Views: map[string]*state.SessionView{
			"s-pop": {Id: "s-pop", Messages: []*statetranscript.ChatMessage{{Id: 1, Mine: true, Text: "hi", Done: true}}},
		},
	}
	h := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			BuildBackdropLayer: func(scope string) {
				scopes = append(scopes, scope)
			},
		},
		SessionPopoutHost: SessionPopoutHost{
			SessionActions: &stubSessionActions{titleByID: func(string) string { return "独立窗会话" }},
			BuildComposerFor: func(_ *state.WindowScope, _ *state.PaneScope) {
				ui.Box().Key("stub-composer").Style(s.Height(40), s.Width(s.Fill))
			},
		},
	},
	}
	sw := &state.SessionPopoutWindow{
		SessionID: "s-pop",
		Win:       &stubPanelPopoutWin{focused: true},
	}
	v := newView(a, h)
	tester := ui.NewTester(func() {
		v.buildSessionWindowView(sw)
	}, 780, 640)
	tester.Frame()
	assertReactiveClean(t, tester)

	if len(scopes) < 2 || scopes[0] != "outer" || scopes[1] != "in_chat" {
		t.Fatalf("独立会话窗应先挂 outer 再挂底层 in_chat 背景层，got=%v", scopes)
	}

	tester.HoldModifiers(ui.Shift)
	tester.ClickAt(ui.Point{X: 200, Y: 200})
	tester.Frame()
	if !sw.EnsureScope(a).ShiftHeld || a.MainWindow().ShiftHeld {
		t.Fatalf("独立会话窗按住 Shift 点击后应仅更新所属窗口 ShiftHeld：popout=%v main=%v", sw.EnsureScope(a).ShiftHeld, a.MainWindow().ShiftHeld)
	}
	tester.HoldModifiers(0)
	tester.ClickAt(ui.Point{X: 200, Y: 200})
	tester.Frame()
	if sw.EnsureScope(a).ShiftHeld {
		t.Fatal("独立会话窗释放 Shift 后应重置所属窗口 ShiftHeld = false")
	}
	assertReactiveClean(t, tester)
}

func TestSessionPopoutReopenLateOnClosedDoesNotKillNewWindowScope(t *testing.T) {
	var queued []func()
	rt := state.NewRuntime(state.RuntimeOptions{
		Dispatch: func(fn func()) {
			if fn != nil {
				queued = append(queued, fn)
			}
		},
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	var wins []*hookablePanelPopoutWin
	a := &state.App{
		CurrentID:      "s-main",
		RT:             rt,
		SessionWindows: map[string]*state.SessionPopoutWindow{},
	}
	a.Host.NewPopoutWindow = func(mygo.WindowOptions) state.PopoutWindow {
		w := &hookablePanelPopoutWin{}
		wins = append(wins, w)
		return w
	}
	h := &Host{Deps: Deps{
		SessionPopoutHost: SessionPopoutHost{
			SessionActions: &stubSessionActions{titleByID: func(string) string { return "重开会话" }},
		},
	},
	}

	const sid = "s-reopen"
	winID := state.SessionWindowID(sid)
	OpenSessionWindow(a, h, sid)
	sw1 := a.SessionWindows[sid]
	if sw1 == nil || sw1.Scope == nil {
		t.Fatal("首次打开独立会话窗应创建 WindowScope")
	}

	// 同步关闭旧窗（其 OnClosed 投递到 queued 尚未执行），立即重开同会话新窗并在新窗打开 Cmd+K 与灯箱。
	CloseSessionWindow(a, sid)
	OpenSessionWindow(a, h, sid)
	sw2 := a.SessionWindows[sid]
	if sw2 == nil || sw2 == sw1 || sw2.Scope == nil || sw2.Scope == sw1.Scope {
		t.Fatal("重开同会话独立窗应分配全新的 SessionPopoutWindow 与 WindowScope")
	}
	sw2.Scope.CmdK.SetOpen(true)
	sw2.Scope.OpenImageLightbox(winID, []stateoverlay.LightboxImage{{Title: "new.png", Path: "new.png"}}, 0)

	// 回放旧窗 sw1 晚到的 OnClosed PostUI 回调：绝不得误杀或清空新窗 sw2 的 WindowScope。
	if len(queued) == 0 {
		t.Fatal("关闭旧窗应产生待执行的异步 OnClosed 回调")
	}
	for _, fn := range queued {
		fn()
	}
	if got := a.Window(winID); got != sw2.Scope {
		t.Fatalf("旧窗晚到 OnClosed 不得销毁重开的新 WindowScope：got=%p want=%p", got, sw2.Scope)
	}
	if !sw2.Scope.CmdK.IsOpen() || sw2.Scope.Lightbox.PeekActive() == nil {
		t.Fatalf("旧窗晚到 OnClosed 不得误关新窗浮层或灯箱：cmdk=%v lb=%v", sw2.Scope.CmdK.IsOpen(), sw2.Scope.Lightbox.PeekActive())
	}
	if a.SessionWindows[sid] != sw2 {
		t.Fatal("旧窗晚到 OnClosed 不得删除新窗表项")
	}
}

func TestPopoutCaptionDimmingTracksWindowModalSources(t *testing.T) {
	a := &state.App{Prefs: prefs.NewStore(prefs.Preferences{ReduceMotion: "on"})}
	zh := locales.In("zh-Hans")
	cropRect := func(tt *ui.Tester, rect ui.Rect) []byte {
		t.Helper()
		img := tt.Image()
		out := make([]byte, 0, int(rect.W*rect.H)*4)
		for y := int(rect.Y); y < int(rect.Y+rect.H); y++ {
			for x := int(rect.X); x < int(rect.X+rect.W); x++ {
				c := img.RGBAAt(x, y)
				out = append(out, c.R, c.G, c.B, c.A)
			}
		}
		return out
	}
	findBtnRect := func(tt *ui.Tester, label string) ui.Rect {
		t.Helper()
		btn, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("未找到 Windows 标题栏按钮 %q", label)
		}
		return btn.Bounds
	}

	// 1. 独立会话弹出窗在 Windows 自绘标题栏下：主窗设置不误压暗副窗，副窗自身灯箱开启时同步压暗并在关闭后恢复。
	sw := &state.SessionPopoutWindow{SessionID: "sess-dim"}
	swScope := sw.EnsureScope(a)
	var swCtx *ui.Context
	swHost := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			PlatformOS: "windows",
		},
	},
	}
	swTester := ui.NewTester(func() {
		swCtx = ui.Current()
		newView(a, swHost).buildSessionWindowView(sw)
	}, 640, 420)
	t.Cleanup(swTester.Close)
	swTester.SetLocale("zh-Hans")
	swTester.Frame()

	swMinRect := findBtnRect(swTester, zh.WindowMinimizeLabel())
	swBase := cropRect(swTester, swMinRect)
	swCtx.Post(func() { a.OpenSettings("") })
	swTester.Frame()
	if !bytes.Equal(swBase, cropRect(swTester, swMinRect)) {
		t.Fatal("主窗设置打开不应压暗独立会话弹出窗标题栏按钮")
	}
	swCtx.Post(func() {
		swScope.OpenImageLightbox(swScope.WindowID, []stateoverlay.LightboxImage{{Title: "x.png", Path: "x.png"}}, 0)
	})
	swTester.Frame()
	if bytes.Equal(swBase, cropRect(swTester, swMinRect)) {
		t.Fatal("独立会话弹出窗打开灯箱后标题栏按钮必须同步压暗")
	}
	swCtx.Post(func() { swScope.CloseImageLightbox() })
	swTester.Frame()
	if !bytes.Equal(swBase, cropRect(swTester, swMinRect)) {
		t.Fatal("独立会话弹出窗关闭灯箱后标题栏按钮应恢复原亮度")
	}
	if got := swTester.Untracked(); len(got) != 0 {
		t.Fatalf("会话弹出窗存在未跟踪读取：%v", got)
	}
	if got := swTester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("会话弹出窗存在构建期写入：%v", got)
	}
	if got := swTester.StaticEffects(); len(got) != 0 {
		t.Fatalf("会话弹出窗存在静态 Effect：%v", got)
	}

	// 2. 独立面板弹出窗在 Windows 自绘标题栏下：同时响应自身灯箱与 Git 弹窗模态并准确恢复。
	gitDialogOpen := false
	pw := &PanelPopoutWindow{
		ID:       9,
		WindowID: state.PanelWindowID(9),
		TabRef: statewf.PanelTabRef{
			ID:    9,
			Kind:  string(statewf.PanelGit),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(9), SessionID: "sess-dim"},
		},
	}
	pwScope := pw.EnsureScope(a)
	var pwCtx *ui.Context
	pwHost := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			PlatformOS: "windows",
		},
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:         func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
			PanelTabLabel:        func(statewf.PanelTabRef, locales.Messages) string { return "Git" },
			PanelTabHasGitDialog: func(int) bool { return gitDialogOpen },
		},
	},
	}
	pwTester := ui.NewTester(func() {
		pwCtx = ui.Current()
		newView(a, pwHost).buildPanelWindowView(pw)
	}, 640, 420)
	t.Cleanup(pwTester.Close)
	pwTester.SetLocale("zh-Hans")
	pwTester.Frame()

	pwMinRect := findBtnRect(pwTester, zh.WindowMinimizeLabel())
	pwBase := cropRect(pwTester, pwMinRect)
	pwCtx.Post(func() {
		pwScope.OpenImageLightbox(pwScope.WindowID, []stateoverlay.LightboxImage{{Title: "p.png", Path: "p.png"}}, 0)
	})
	pwTester.Frame()
	if bytes.Equal(pwBase, cropRect(pwTester, pwMinRect)) {
		t.Fatal("独立面板弹出窗打开灯箱后标题栏按钮必须同步压暗")
	}
	pwCtx.Post(func() {
		pwScope.CloseImageLightbox()
		gitDialogOpen = true
		a.PanelSignals().BumpPanelModal()
	})
	pwTester.Frame()
	if bytes.Equal(pwBase, cropRect(pwTester, pwMinRect)) {
		t.Fatal("独立面板弹出窗打开 Git 子弹窗后标题栏按钮必须同步压暗")
	}
	pwCtx.Post(func() {
		gitDialogOpen = false
		a.PanelSignals().BumpPanelModal()
	})
	pwTester.Frame()
	if !bytes.Equal(pwBase, cropRect(pwTester, pwMinRect)) {
		t.Fatal("独立面板弹出窗关闭全部模态后标题栏按钮应恢复原亮度")
	}
	if got := pwTester.Untracked(); len(got) != 0 {
		t.Fatalf("面板弹出窗存在未跟踪读取：%v", got)
	}
	if got := pwTester.OwnedWrites(); len(got) != 0 {
		t.Fatalf("面板弹出窗存在构建期写入：%v", got)
	}
	if got := pwTester.StaticEffects(); len(got) != 0 {
		t.Fatalf("面板弹出窗存在静态 Effect：%v", got)
	}
}

func TestPanelPopoutWindowMountsFilesConfirmDialogs(t *testing.T) {
	a := &state.App{}
	a.Prefs.SetReduceMotion("on")
	focusMainCalls := 0
	a.Host.FocusMainWindow = func() { focusMainCalls++ }

	pw := &PanelPopoutWindow{
		ID:       14,
		WindowID: state.PanelWindowID(14),
		TabRef: statewf.PanelTabRef{
			ID:    14,
			Kind:  string(statewf.PanelFiles),
			Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(14), SessionID: "sess-files"},
		},
	}
	pwScope := pw.EnsureScope(a)

	ovHost := &overlays.Host{Deps: overlays.Deps{
		OverlayCoreHost: overlays.OverlayCoreHost{
			Builders: &overlays.OverlayBuilders{
				BuildFilesConfirmDialogs: func(win *state.WindowScope) {
					ui.Show(func() bool {
						dc := win.Confirms.WatchFileDelete()
						return dc != nil && len(dc.Paths) > 0
					}, func() {
						dc := win.Confirms.PeekFileDelete()
						ui.Text("files-popout-delete:" + filepath.Base(dc.Paths[0]))
					})
					ui.Show(func() bool {
						return win.Confirms.WatchFileConflict() != nil
					}, func() {
						fc := win.Confirms.PeekFileConflict()
						ui.Text("files-popout-conflict:" + fc.Name)
					})
				},
			},
		},
	},
	}
	pwHost := &Host{Deps: Deps{
		WindowChromeHost: WindowChromeHost{
			Overlays: ovHost,
		},
		PanelPopoutMetaHost: PanelPopoutMetaHost{
			PanelTabIcon:  func(statewf.PanelTabRef) *ui.SVG { return icons.FileText },
			PanelTabLabel: func(statewf.PanelTabRef, locales.Messages) string { return "Files" },
		},
	},
	}

	var pwCtx *ui.Context
	pwTester := ui.NewTester(func() {
		pwCtx = ui.Current()
		newView(a, pwHost).buildPanelWindowView(pw)
	}, 640, 420)
	t.Cleanup(pwTester.Close)
	pwTester.SetLocale("zh-Hans")
	pwTester.Frame()

	pwCtx.Post(func() {
		pwScope.Confirms.SetFileDelete(&stateoverlay.FileDeleteConfirmState{Paths: []string{"/ws/secret.txt"}})
	})
	pwTester.Frame()
	if !pwTester.HasText("files-popout-delete:secret.txt") {
		t.Fatalf("独立文件面板窗必须渲染归属本窗的删除确认弹窗，texts=%q", pwTester.Texts())
	}
	if a.MainWindow().Confirms.PeekFileDelete() != nil || focusMainCalls != 0 {
		t.Fatalf("独立文件面板窗确认框不应串入主窗或抢焦主窗：main=%+v focusMain=%d", a.MainWindow().Confirms.PeekFileDelete(), focusMainCalls)
	}

	pwCtx.Post(func() {
		pwScope.Confirms.SetFileDelete(nil)
		pwScope.Confirms.SetFileConflict(&stateoverlay.FileConflictConfirmState{Name: "dup.go"})
	})
	pwTester.Frame()
	if !pwTester.HasText("files-popout-conflict:dup.go") {
		t.Fatalf("独立文件面板窗必须渲染归属本窗的同名冲突确认弹窗，texts=%q", pwTester.Texts())
	}

	newView(a, pwHost).cleanupPanelWindowOverlays(pw)
	if pwScope.Confirms.PeekFileConflict() != nil {
		t.Fatal("关闭独立面板窗清理浮层时应清空本窗确认框状态")
	}
	assertReactiveClean(t, pwTester)
}

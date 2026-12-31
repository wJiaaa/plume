// panel_terminal_ui_test.go 验证终端面板重命名/关闭确认弹窗、查找条、主题插值与已开终端字号/主题原地热更新（零响应违规）。
package terminal

import (
	"testing"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func assertNoReactiveIssues(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现绑定/视图内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestTerminalPaneDialogsSearchAndKeyedSwitch(t *testing.T) {
	lightTh := theme.MixTerminalColors(0)
	midTh := theme.MixTerminalColors(0.5)
	darkTh := theme.MixTerminalColors(1)
	if lightTh.Background == darkTh.Background || midTh.Background == lightTh.Background || midTh.Background == darkTh.Background {
		t.Fatalf("theme.MixTerminalColors 应按 darkMix 连续插值：light=%v mid=%v dark=%v", lightTh.Background, midTh.Background, darkTh.Background)
	}

	dir := t.TempDir()
	a := &state.App{}
	closedID := 0
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
			ForceClosePanelTab: func(id int) { closedID = id },
		},
	}
	ref := statewf.PanelTabRef{
		ID:    1,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}
	ref2 := statewf.PanelTabRef{
		ID:    2,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}
	StartTab(a, h, ref, dir)
	StartTab(a, h, ref2, dir)
	st := h.tab(1)
	st2 := h.tab(2)
	if st == nil || st.Term == nil || st2 == nil || st2.Term == nil {
		t.Fatalf("启动测试终端失败: st1=%+v st2=%+v", st, st2)
	}
	st2.CustomTitle = "Worker B"
	leaf := NewLeaf(a, h)
	defer leaf.Dispose(1)
	defer leaf.Dispose(2)

	p := theme.Compute(false, s.Hex("#3b82f6"), 0.5)
	p.Reduced = true

	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		BuildTerminalPaneLive(a, h, ref, nil)
		BuildTerminalRenameDialog(a, h)
		BuildTerminalCloseConfirmDialog(a, h)
	}, 640, 480)
	defer tt.Close()
	tt.Frame()

	// 1. 打开终端查找条并验证重复触发重聚焦、Escape 消费与关闭。
	m := locales.In("")
	OpenSearch(a, h, 1)
	tt.Frame()
	if !tt.HasText(m.PanelTerminalSearchClose()) {
		t.Fatalf("打开终端查找条后应渲染关闭按钮，texts=%v", tt.Texts())
	}
	if !st.SearchBar.InputFocused() || !ConsumesEscape(h, 1) {
		t.Fatalf("打开终端查找条后输入框应获焦且 ConsumesEscape 为 true：focused=%v", st.SearchBar.InputFocused())
	}
	tt.Type("alpha")
	tt.Frame()
	if got := st.SearchQuerySignal().Peek(); got != "alpha" {
		t.Fatalf("在终端查找条键入后单源查询信号应为 alpha，got=%q", got)
	}
	if st.Handle.Valid() {
		st.Handle.Focus()
		tt.Frame()
	}
	OpenSearch(a, h, 1)
	tt.Frame()
	if !st.SearchBar.InputFocused() {
		t.Fatal("终端查找条已打开时再次 OpenSearch 应重新聚焦查找输入框")
	}
	tt.Type("beta")
	tt.Frame()
	if got := st.SearchQuerySignal().Peek(); got != "beta" {
		t.Fatalf("终端查找条重聚焦全选后键入应替换为 beta，got=%q", got)
	}
	if err := tt.Click(m.PanelTerminalSearchClose()); err != nil {
		t.Fatalf("关闭终端查找条失败: %v", err)
	}
	tt.Frame()
	if st.SearchOpen || st.SearchBar != nil {
		t.Fatalf("点击关闭后 SearchOpen 应为 false 且 SearchBar 清理：open=%v bar=%v", st.SearchOpen, st.SearchBar)
	}

	// 2. 重命名弹窗：输入自定义标题并保存。
	OpenRenameDialog(a, h, 1)
	tt.Frame()
	if !tt.HasText(m.TerminalRenameTitle()) {
		t.Fatalf("重命名弹窗应可见，texts=%v", tt.Texts())
	}
	tt.Type("Dev Server")
	tt.Frame()
	if err := tt.Click(m.ProjectEditSave()); err != nil {
		t.Fatalf("保存终端重命名失败: %v", err)
	}
	tt.Frame()
	if st.CustomTitle != "Dev Server" {
		t.Fatalf("保存后 CustomTitle 应为 Dev Server，got=%q", st.CustomTitle)
	}

	// 3. 重命名弹窗直切目标 TabID：从标签 1 直切标签 2 必须重建并展示标签 2 的草稿且仅修改标签 2。
	OpenRenameDialog(a, h, 1)
	tt.Frame()
	OpenRenameDialog(a, h, 2)
	tt.Frame()
	if err := tt.Click(m.ProjectEditSave()); err != nil {
		t.Fatalf("保存切换后的终端重命名失败: %v", err)
	}
	tt.Frame()
	if st.CustomTitle != "Dev Server" || st2.CustomTitle != "Worker B" {
		t.Fatalf("直切重命名目标 TabID 不应串写标签标题：st1=%q st2=%q", st.CustomTitle, st2.CustomTitle)
	}

	// 4. 关闭确认弹窗直切目标 TabID：从标签 1 直切标签 2 时必须立即显示标签 2 标题并仅关闭标签 2。
	a.MainWindow().Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{
		TabID: 1,
		Title: "Dev Server",
	})
	tt.Frame()
	a.MainWindow().Confirms.SetTerminalClose(&stateoverlay.TerminalCloseConfirmState{
		TabID: 2,
		Title: "Worker B",
	})
	tt.Frame()
	if !tt.HasText(m.PanelTerminalCloseConfirmDetail("Worker B")) {
		t.Fatalf("关闭确认弹窗直切 TabID=2 时应更新为 B 标题，texts=%v", tt.Texts())
	}
	if err := tt.Click(m.PanelTerminalCloseConfirmButton()); err != nil {
		t.Fatalf("点击确认关闭终端失败: %v", err)
	}
	tt.Frame()
	if closedID != 2 || a.MainWindow().Confirms.PeekTerminalClose() != nil {
		t.Fatalf("确认关闭应回调 ForceClosePanelTab(2) 并清空确认框：got id=%d state=%v", closedID, a.MainWindow().Confirms.PeekTerminalClose())
	}

	assertNoReactiveIssues(t, tt)
}

func TestTerminalSettingsHotUpdateFontCopyOnSelectAndReactiveTheme(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{
		Prefs: prefs.NewStore(prefs.Preferences{
			CodeFontSize:        13,
			TerminalOptionAsAlt: true,
			TerminalCursorStyle: prefs.TerminalCursorBar,
			TerminalCursorBlink: prefs.BoolPtr(false),
		}),
	}
	var gotOpts terminal.Options
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				gotOpts = opts
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
		},
	}
	ref := statewf.PanelTabRef{
		ID:    1,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}
	StartTab(a, h, ref, dir)
	st := h.tab(1)
	if st == nil || st.Term == nil {
		t.Fatalf("启动测试终端失败：%+v", st)
	}
	defer NewLeaf(a, h).Dispose(1)
	if !gotOpts.OptionAsAlt || gotOpts.Cursor != terminal.CursorBar || !gotOpts.NoBlink || gotOpts.CopyOnSelect != terminal.CopyOnSelectNone || len(gotOpts.Command) == 0 {
		t.Fatalf("终端偏好应传入初始 Options：optAlt=%v cursor=%v noBlink=%v copy=%v cmd=%v",
			gotOpts.OptionAsAlt, gotOpts.Cursor, gotOpts.NoBlink, gotOpts.CopyOnSelect, gotOpts.Command)
	}

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildTerminalPaneLive(a, h, ref, nil)
	}, 640, 480, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	if st.TermFontSize != 13 {
		t.Fatalf("初始终端字号应为 13，got=%v", st.TermFontSize)
	}

	// 1. 修改代码字号，已开终端应通过原生偏好信号与 ui.Watch 原地热更新，无需重建或重启。
	a.Prefs.SetCodeFontSize(16)
	tt.Frame()
	if st.TermFontSize != 16 {
		t.Fatalf("代码字号偏好更新后已开终端字号应热更新为 16，got=%v", st.TermFontSize)
	}

	// 2. 开启选中即复制偏好，已开终端应立即热更新 CopyOnSelectClipboard。
	a.Prefs.SetTerminalCopyOnSelect(true)
	tt.Frame()
	if st.TermCopyOnSelect != terminal.CopyOnSelectClipboard {
		t.Fatalf("选中即复制开启后应热更新至已开终端，got=%v", st.TermCopyOnSelect)
	}

	// 3. 切换深色主题，终端底色与 darkMix 同步更新且零响应式违规。
	palSig.Set(darkPal)
	tt.Frame()
	if st.TermThemeBg != darkPal.Shell {
		t.Fatalf("切深色主题后终端底色应同步更新：want=%v got=%v", darkPal.Shell, st.TermThemeBg)
	}

	assertNoReactiveIssues(t, tt)
}

func TestTerminalDragFreezeAppliesOnlyToDockedMainWindowNotPopout(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{}
	dragging := true
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
			IsDraggingResizer:  func() bool { return dragging },
			LastPanelBodyWidth: func() float32 { return 240 },
		},
	}
	dockedRef := statewf.PanelTabRef{
		ID:    11,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "s1"},
	}
	popoutRef := statewf.PanelTabRef{
		ID:    12,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.PanelWindowID(1), SessionID: "s1"},
	}
	StartTab(a, h, dockedRef, dir)
	StartTab(a, h, popoutRef, dir)
	leaf := NewLeaf(a, h)
	defer leaf.Dispose(11)
	defer leaf.Dispose(12)

	tt := ui.NewTesterWith(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildTerminalPaneLive(a, h, dockedRef, func() float32 { return 240 })
			BuildTerminalPaneLive(a, h, popoutRef, func() float32 { return 240 })
		})
	}, 640, 480, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	dockedW := h.tab(11).Handle.Bounds().W
	popoutW := h.tab(12).Handle.Bounds().W
	if dockedW != 240 {
		t.Fatalf("主窗停靠终端在拖拽期间应冻结为 240px 防 SIGWINCH 闪烁，got=%v", dockedW)
	}
	if popoutW < 600 {
		t.Fatalf("独立弹出副窗终端在主窗拖拽期间不得被误冻为 240px，got=%v", popoutW)
	}
	assertNoReactiveIssues(t, tt)
}

func TestTerminalThemeAnimationQuantizationAndTitleDedup(t *testing.T) {
	dir := t.TempDir()
	var capturedOpts terminal.Options
	a := &state.App{
		RT: state.NewRuntime(state.RuntimeOptions{Dispatch: func(fn func()) { fn() }}),
	}
	popoutCalls := 0
	a.Host.NotifyPopoutWindows = func() { popoutCalls++ }
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				capturedOpts = opts
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
		},
	}
	ref := statewf.PanelTabRef{
		ID:    2,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}
	StartTab(a, h, ref, dir)
	st := h.tab(2)
	if st == nil || st.Term == nil {
		t.Fatalf("启动测试终端失败：%+v", st)
	}
	defer NewLeaf(a, h).Dispose(2)

	// 1. OnTitle 收到相同标题时应直接去重，不重复通知面板与弹出窗。
	ps := a.PanelSignals()
	termBefore, metaBefore, frameBefore := ps.TerminalRev.Peek(), ps.TabMetaRev.Peek(), ps.FrameRev.Peek()
	popoutBefore := popoutCalls
	capturedOpts.OnTitle("zsh")
	termAfterFirst, metaAfterFirst, frameAfterFirst := ps.TerminalRev.Peek(), ps.TabMetaRev.Peek(), ps.FrameRev.Peek()
	popoutAfterFirst := popoutCalls
	if termAfterFirst == termBefore || metaAfterFirst == metaBefore || frameAfterFirst == frameBefore || popoutAfterFirst != popoutBefore+1 {
		t.Fatalf("首次标题变更应通知终端/标签元数据/框架信号与弹出窗：term=%d->%d meta=%d->%d frame=%d->%d popout=%d->%d",
			termBefore, termAfterFirst, metaBefore, metaAfterFirst, frameBefore, frameAfterFirst, popoutBefore, popoutAfterFirst)
	}
	capturedOpts.OnTitle("zsh")
	if ps.TerminalRev.Peek() != termAfterFirst || ps.TabMetaRev.Peek() != metaAfterFirst || ps.FrameRev.Peek() != frameAfterFirst || popoutCalls != popoutAfterFirst {
		t.Fatal("重复相同标题不应重复通知面板或弹出窗")
	}

	// 2. 主题过渡动画期间仅按量化 DarkMix 步进同步，动画结束后回补精确 Shell/Ink。
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]
	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildTerminalPaneLive(a, h, ref, nil)
	}, 640, 480, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	// 同一量化档（DarkMix=0.05 -> 0）的动画帧不应改写静止色缓存。
	animFrame1 := lightPal
	animFrame1.Animating = true
	animFrame1.DarkMix = 0.05
	animFrame1.Shell = lightPal.Shell.MixOklab(darkPal.Shell, 0.05)
	palSig.Set(animFrame1)
	tt.Frame()
	if st.TermThemeBg != lightPal.Shell || st.TermDarkMix != 0 {
		t.Fatalf("同量化桶首帧动画不应重复同步主题：mix=%v bg=%v", st.TermDarkMix, st.TermThemeBg)
	}

	// 跨入 0.5 量化桶后推进 TermDarkMix 并清空静止色标记，等待动画结束补齐精确色。
	animFrameMid := darkPal
	animFrameMid.Animating = true
	animFrameMid.DarkMix = 0.48
	animFrameMid.Shell = lightPal.Shell.MixOklab(darkPal.Shell, 0.48)
	palSig.Set(animFrameMid)
	tt.Frame()
	if st.TermDarkMix != 0.5 || st.TermThemeBg != (s.Color{}) {
		t.Fatalf("动画跨量化桶应仅记录量化 DarkMix 并等待终态补色：mix=%v bg=%v", st.TermDarkMix, st.TermThemeBg)
	}

	// 动画结束（!Animating）后应同步精确深色 Shell/Ink。
	palSig.Set(darkPal)
	tt.Frame()
	if st.TermDarkMix != 1 || st.TermThemeBg != darkPal.Shell || st.TermThemeFg != darkPal.Ink {
		t.Fatalf("动画结束后应回补精确主题色：mix=%v bg=%v fg=%v", st.TermDarkMix, st.TermThemeBg, st.TermThemeFg)
	}
	assertNoReactiveIssues(t, tt)
}

func TestTerminalHandlesViewMenuZoomCommands(t *testing.T) {
	dir := t.TempDir()
	a := &state.App{
		Prefs: prefs.NewStore(prefs.Preferences{CodeFontSize: 13}),
	}
	h := &Host{
		Deps: Deps{
			NewTerminal: func(opts terminal.Options) (*terminal.Terminal, error) {
				opts.Command = []string{"/bin/sh"}
				opts.Dir = dir
				opts.ShellIntegration = false
				return terminal.New(opts)
			},
		},
	}
	ref := statewf.PanelTabRef{
		ID:    3,
		Kind:  "terminal",
		Owner: statewf.PanelOwnerKey{WindowID: state.MainWindowID},
	}
	StartTab(a, h, ref, dir)
	st := h.tab(3)
	if st == nil || st.Term == nil {
		t.Fatalf("启动测试终端失败：%+v", st)
	}
	defer NewLeaf(a, h).Dispose(3)

	tt := ui.NewTesterWith(func() {
		BuildTerminalPaneLive(a, h, ref, nil)
	}, 640, 480, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	if !st.Handle.Valid() {
		t.Fatal("终端视图元素句柄应有效")
	}
	st.Handle.Focus()
	tt.Frame()

	if !tt.Command("zoomIn") || !tt.Command("zoomOut") || !tt.Command("resetZoom") {
		t.Fatal("聚焦的 terminal.View 应原生接管 View 菜单的 zoomIn/zoomOut/resetZoom 命令")
	}
	tt.Frame()
	assertNoReactiveIssues(t, tt)
}

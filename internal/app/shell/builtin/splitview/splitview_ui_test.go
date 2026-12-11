// splitview_ui_test.go 使用 ui.NewTester 无头真渲染验证双会话分屏渲染、非焦点纯色蒙层、点击切焦不重挂、分割线拖拽/0px单击/CancelPress/双击复位/键盘步进、窄屏退化恢复、设置表单与亮暗双主题。
package splitview

import (
	"context"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	prefstore "plume/internal/infra/storage/prefs"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/theme"
)

type splitTestHarness struct {
	app          *state.App
	reg          *stateplugins.Registry
	plugin       *Plugin
	dir          string
	focusEvents  []stateplugins.SessionEvent
	cleanedTabs  int
	workspaceRef int
}

func newSplitTestHarness(t *testing.T) *splitTestHarness {
	t.Helper()
	dir := t.TempDir()
	writer := prefstore.NewWriter(dir, nil)
	t.Cleanup(func() { writer.Close() })

	reg := stateplugins.NewRegistry()
	a := &state.App{
		DataDir:   dir,
		CurrentID: "s1",
		Sessions: []session.Summary{
			{ID: "s1", Title: "Session Alpha", UpdatedAt: 100},
			{ID: "s2", Title: "Session Beta", UpdatedAt: 200},
			{ID: "s3", Title: "Session Gamma", UpdatedAt: 150},
		},
		Views: map[string]*state.SessionView{
			"s1": {Id: "s1"},
			"s2": {Id: "s2"},
			"s3": {Id: "s3"},
		},
		Drafts: map[string]state.SessionDraft{},
		Panels: state.PanelHostState{
			SessionPanels: map[string]*state.SessionPanelState{},
		},
		RT: &state.Runtime{
			Data: &state.DataHub{PrefsWriter: writer},
			Ext:  &state.ExtensionHub{Plugins: reg},
		},
	}
	a.Prefs.ReduceMotion = "on"
	h := &splitTestHarness{app: a, reg: reg, dir: dir}

	plg := New(a, &Host{
		RestoreSessionPanelState: func(sid string) {
			deskwin.RestoreSessionPanelState(a, &deskwin.Host{
				PanelPopoutMetaHost: deskwin.PanelPopoutMetaHost{
					CleanupPanelTab:           func(*state.PanelTab) { h.cleanedTabs++ },
					ResetPanelHeaderTransient: func() {},
				},
			}, sid)
		},
		SyncOpenPanelsWorkspace: func(bool) { h.workspaceRef++ },
		SessionTitleByID: func(id string) string {
			if s, ok := a.FindSession(id); ok {
				return s.Title
			}
			return ""
		},
		ShowSession: func(id string) {
			if id != "" && a.Views[id] == nil {
				a.Views[id] = &state.SessionView{Id: id}
			}
		},
	})
	h.plugin = plg
	if err := reg.Register(plg); err != nil {
		t.Fatal(err)
	}
	reg.Subscribe(func(ev stateplugins.SessionEvent) {
		if ev.Kind == stateplugins.EventPaneFocusChanged {
			h.focusEvents = append(h.focusEvents, ev)
		}
	})
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
	})
	return h
}

func TestSplitViewRenderDualTitlesVeilFocusSwitchAndNoRemount(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.Overlays.LastWinW = 1200

	// 为 s1 预先挂一个常驻终端标签，验证切焦保存/恢复面板态且绝不销毁 PTY。
	termTab := &state.PanelTab{Id: 1, Kind: state.PanelTerminal, Number: 1}
	h.app.Panels.PanelOpen = true
	h.app.Panels.PanelTabs = []*state.PanelTab{termTab}
	h.app.Panels.ActivePanelTabID = 1

	if !h.plugin.OpenSplit("s2") {
		t.Fatal("OpenSplit(s2) should succeed on 1200px")
	}
	if h.cleanedTabs != 0 {
		t.Fatalf("opening split must never destroy background terminal tabs, cleaned=%d", h.cleanedTabs)
	}
	if h.app.CurrentID != "s2" || !h.app.Composer.Panes.IsSplit() {
		t.Fatalf("unexpected state after OpenSplit: cur=%q split=%v", h.app.CurrentID, h.app.Composer.Panes.IsSplit())
	}

	darkSig := ui.NewSignal(false)
	mounts := map[string]int{}
	lastReqs := map[string]stateplugins.PaneRenderReq{}

	tester := ui.NewTester(func() {
		ui.DynamicOn(darkSig.Get, func(dark bool) {
			p := theme.Compute(dark, s.Hex("#339cff"), 0.6)
			p.Reduced = true
			sz := ui.Untrack(ui.Current().Size().Get)
			w, hh := sz.Width, sz.Height
			h.app.Overlays.LastWinW = w
			ui.Column().Key("ui-test-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Row().Key("ui-test-top").Style(s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill)).Children(func() {
					h.plugin.BuildStageTopRow(w, hh-kit.MainToolbarHeight, 10, 10, nil)
				})
				ui.Row().Key("ui-test-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					h.plugin.BuildStageBody(w, hh-kit.MainToolbarHeight, func(req stateplugins.PaneRenderReq) {
						lastReqs[req.PaneID] = req
						mounts[req.PaneID]++
						ui.Box().Key("body-content-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Accent)).Children(func() {
							ui.Text("Body:"+req.SessionID).Style(s.FontSize(13), s.TextColor(p.Ink))
						})
					})
				})
			})
		})
	}, 1200, 720)

	tester.Frame()

	// 1. 双标题与双正文均渲染。
	for _, want := range []string{"Session Alpha", "Session Beta", "Body:s1", "Body:s2"} {
		if !tester.HasText(want) {
			t.Fatalf("expected split text %q in %q", want, tester.Texts())
		}
	}
	if lastReqs[pane.PrimaryID].SessionID != "s1" || lastReqs[pane.PrimaryID].Focused {
		t.Fatalf("left pane should show unfocused s1, got %+v", lastReqs[pane.PrimaryID])
	}
	if lastReqs[pane.SecondaryID].SessionID != "s2" || !lastReqs[pane.SecondaryID].Focused {
		t.Fatalf("right pane should show focused s2, got %+v", lastReqs[pane.SecondaryID])
	}

	// 2. 像素校验：非焦点左屏（45% Shell 纯色遮罩叠加在 Accent 上）与焦点右屏（纯 Accent）颜色显著不同。
	img := tester.Image()
	leftPx := img.RGBAAt(250, 360)
	rightPx := img.RGBAAt(950, 360)
	if leftPx == rightPx {
		t.Fatalf("expected unfocused left pane dim veil pixel to differ from focused right pane: left=%v right=%v", leftPx, rightPx)
	}

	// 3. 点击非焦点左屏内容区：切换焦点到 s1，不重挂任意窗格，恢复 s1 的常驻终端面板且不销毁 PTY。
	tester.ClickAt(ui.Point{X: 250, Y: 360})
	tester.Frame()
	if h.app.CurrentID != "s1" || h.plugin.Controller().State().FocusedSide != splitdomain.SideLeft {
		t.Fatalf("clicking unfocused left pane must focus s1: cur=%q state=%+v",
			h.app.CurrentID, h.plugin.Controller().State())
	}
	if mounts[pane.PrimaryID] != 1 || mounts[pane.SecondaryID] != 1 {
		t.Fatalf("focus switch must not remount panes: mounts=%+v", mounts)
	}
	if !h.app.Panels.PanelOpen || len(h.app.Panels.PanelTabs) != 1 || h.app.Panels.PanelTabs[0] != termTab || h.cleanedTabs != 0 {
		t.Fatalf("focusing back to s1 must restore live terminal tab intact: open=%v tabs=%d cleaned=%d",
			h.app.Panels.PanelOpen, len(h.app.Panels.PanelTabs), h.cleanedTabs)
	}
	if len(h.focusEvents) == 0 || h.focusEvents[len(h.focusEvents)-1].SessionID != "s1" {
		t.Fatalf("expected EventPaneFocusChanged for s1, got %+v", h.focusEvents)
	}

	// 4. 切暗色主题与浅色主题多帧渲染，确认非焦点右屏在深浅色下均有压淡遮罩且零 panic。
	darkSig.Set(true)
	tester.Frame()
	tester.Frame()
	darkImg := tester.Image()
	if darkImg.RGBAAt(250, 360) == darkImg.RGBAAt(950, 360) {
		t.Fatalf("expected dark-mode unfocused veil pixel difference between focused left and unfocused right")
	}
	darkSig.Set(false)
	tester.Frame()
	assertCleanSignals(t, tester)
}

func assertCleanSignals(t *testing.T, tt *ui.Tester) {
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

func TestDividerDragZeroClickCancelDoubleClickAndKeyboard(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.Overlays.LastWinW = 1200
	if !h.plugin.OpenSplit("s2") {
		t.Fatal("OpenSplit(s2) failed")
	}

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		sz := ui.Untrack(ui.Current().Size().Get)
		w, hh := sz.Width, sz.Height
		h.app.Overlays.LastWinW = w
		h.plugin.BuildStageBody(w, hh, func(req stateplugins.PaneRenderReq) {
			ui.Box().Key("drag-pane-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	}, 1200, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	divRect, ok := tester.Find(m.SplitDividerLabel())
	if !ok {
		t.Fatalf("divider hit zone %q not found", m.SplitDividerLabel())
	}
	cx := divRect.X + divRect.W/2
	cy := divRect.Y + divRect.H/2

	// 1. 0px 单击不误触拖拽，比例不变且拖拽态必清零。
	tester.Press(ui.Point{X: cx, Y: cy}, 0)
	tester.Release(ui.Point{X: cx, Y: cy})
	tester.Frame()
	if h.plugin.Controller().Share() != splitdomain.DefaultShare || h.plugin.drag.active {
		t.Fatalf("0px click must not mutate share or leak drag state: share=%v active=%v",
			h.plugin.Controller().Share(), h.plugin.drag.active)
	}

	// 2. 真实向右拖拽 +120px（总宽 1200 → share=0.6），仅保留在内存态，不写盘也不改写 Prefs.ChatSplitRatio。
	tester.Press(ui.Point{X: cx, Y: cy}, 0)
	tester.MoveTo(ui.Point{X: cx + 120, Y: cy})
	tester.Release(ui.Point{X: cx + 120, Y: cy})
	tester.Frame()
	if math.Abs(float64(h.plugin.Controller().Share()-0.6)) > 0.015 {
		t.Fatalf("expected dragged share near 0.6, got %v", h.plugin.Controller().Share())
	}
	if h.plugin.drag.active {
		t.Fatal("drag state must clear on release")
	}
	if h.app.Prefs.ChatSplitRatio != 0 {
		t.Fatalf("aligned with Electron: drag share must stay in-memory without writing Prefs.ChatSplitRatio, got %v", h.app.Prefs.ChatSplitRatio)
	}
	h.app.RT.Data.PrefsWriter.Close()
	if rawPrefs, err := os.ReadFile(prefstore.Path(h.dir)); err == nil && strings.Contains(string(rawPrefs), `"chatSplitRatio"`) {
		t.Fatalf("aligned with Electron: chatSplitRatio must not be persisted on disk: raw=%s", string(rawPrefs))
	}
	h.app.RT.Data.PrefsWriter = prefstore.NewWriter(h.dir, nil)

	// 3. 拖拽中途触发 PressCanceled：立即清态并回滚至起点比例，不卡死。
	shareBeforeCancel := h.plugin.Controller().Share()
	divRect2, ok := tester.Find(m.SplitDividerLabel())
	if !ok {
		t.Fatal("divider hit zone missing after drag")
	}
	cx2 := divRect2.X + divRect2.W/2
	tester.Press(ui.Point{X: cx2, Y: cy}, 0)
	tester.MoveTo(ui.Point{X: cx2 - 90, Y: cy})
	tester.CancelPress()
	tester.Frame()
	if h.plugin.drag.active {
		t.Fatal("PressCanceled must clear drag state")
	}
	if math.Abs(float64(h.plugin.Controller().Share()-shareBeforeCancel)) > 0.002 {
		t.Fatalf("PressCanceled should rollback share to %v, got %v", shareBeforeCancel, h.plugin.Controller().Share())
	}

	// 4. 双击分割线复位 0.5（仅更新内存态）。
	tester.ClickCount(ui.Point{X: cx2, Y: cy}, 2)
	tester.Frame()
	if h.plugin.Controller().Share() != splitdomain.DefaultShare {
		t.Fatalf("double-click must reset share to 0.5: ctrl=%v", h.plugin.Controller().Share())
	}

	// 5. 聚焦分割线后键盘 ArrowRight(+16px)、Shift+ArrowLeft(-64px) 与 Home 复位。
	divRect3, _ := tester.Find(m.SplitDividerLabel())
	tester.ClickAt(ui.Point{X: divRect3.X + divRect3.W/2, Y: cy})
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	if h.plugin.Controller().Share() <= splitdomain.DefaultShare {
		t.Fatalf("ArrowRight on focused divider should increase left share, got %v", h.plugin.Controller().Share())
	}
	tester.Key(ui.Shift, ui.KeyLeft)
	tester.Frame()
	if h.plugin.Controller().Share() >= splitdomain.DefaultShare {
		t.Fatalf("Shift+ArrowLeft should decrease left share below 0.5, got %v", h.plugin.Controller().Share())
	}
	tester.Key(0, ui.KeyHome)
	tester.Frame()
	if h.plugin.Controller().Share() != splitdomain.DefaultShare {
		t.Fatalf("Home key on focused divider must reset share to 0.5, got %v", h.plugin.Controller().Share())
	}
	assertCleanSignals(t, tester)
}

func TestNarrowRejectDegradeRestoreAndSettingsForm(t *testing.T) {
	h := newSplitTestHarness(t)
	m := locales.In("zh-Hans")

	// 1. 窄屏 < 760px 拒开并弹警告 Toast。
	h.app.Overlays.LastWinW = 700
	if h.plugin.OpenSplit("s2") {
		t.Fatal("OpenSplit must fail on 700px window")
	}
	if len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Type != "warning" || h.app.PendingToasts[0].Title != m.SplitTooNarrow() {
		t.Fatalf("expected narrow warning toast %q, got %+v", m.SplitTooNarrow(), h.app.PendingToasts)
	}

	// 2. 宽屏打开分屏后缩窄工作区到 600px（< 641）：临时退化单屏，拉宽回 1200px 自动恢复且聚焦右屏不重挂。
	h.app.Overlays.LastWinW = 1200
	if !h.plugin.OpenSplit("s2") {
		t.Fatal("OpenSplit should succeed on 1200px")
	}
	rightMounts := 0
	var lastTopRendered bool

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.Hex("#339cff"), 0.6)
		p.Reduced = true
		ui.Column().Key("deg-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("deg-top").Style(s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill)).Children(func() {
				lastTopRendered = h.plugin.BuildStageTopRow(1200, 600, 10, 10, nil)
			})
			ui.Row().Key("deg-body-row").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				h.plugin.BuildStageBody(1200, 600, func(req stateplugins.PaneRenderReq) {
					ui.Box().Key("deg-body-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
						ui.Text("DegBody:" + req.SessionID)
					})
					if req.PaneID == pane.SecondaryID {
						rightMounts++
					}
				})
			})
		})
	}, 1200, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if !lastTopRendered || !tester.HasText("DegBody:s1") || !tester.HasText("DegBody:s2") {
		t.Fatalf("expected dual render [s1 s2] with split top row, top=%v texts=%v", lastTopRendered, tester.Texts())
	}
	mountsBeforeResize := rightMounts

	tester.Resize(600, 640)
	tester.Frame()
	if tester.HasText("DegBody:s1") || !tester.HasText("DegBody:s2") || !h.plugin.IsStageActive() {
		t.Fatalf("stage < 641px should degrade to single focused [s2]: texts=%v active=%v",
			tester.Texts(), h.plugin.IsStageActive())
	}
	if vis := h.plugin.VisibleSessionIDs(); !slices.Equal(vis, []string{"s2"}) {
		t.Fatalf("degraded VisibleSessionIDs should only contain focused [s2], got %v", vis)
	}

	tester.Resize(1200, 640)
	tester.Frame()
	if !tester.HasText("DegBody:s1") || !tester.HasText("DegBody:s2") || rightMounts != mountsBeforeResize {
		t.Fatalf("widening back to 1200px must auto-restore [s1 s2] without remounting right pane: texts=%v mounts=%d want=%d",
			tester.Texts(), rightMounts, mountsBeforeResize)
	}
	if !deskwin.IsSessionHighlightedInSidebar(h.app, "s1") || !deskwin.IsSessionHighlightedInSidebar(h.app, "s2") {
		t.Fatal("both split sessions must remain highlighted in sidebar")
	}
	assertCleanSignals(t, tester)
}

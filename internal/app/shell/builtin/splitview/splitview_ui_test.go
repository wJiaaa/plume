// splitview_ui_test.go 使用 ui.NewTester 无头真渲染验证双会话分屏渲染、非焦点纯色蒙层、点击切焦不重挂、分割线拖拽/0px单击/CancelPress/双击复位/键盘步进、窄屏退化恢复、设置表单与亮暗双主题。
package splitview

import (
	"context"
	"math"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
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
		Drafts:        map[string]state.SessionDraft{},
		SessionPanels: map[string]*state.SessionPanelState{},
		AgentRuntime: state.AgentRuntimeState{
			Plugins: reg,
		},
		HostBridgeState: state.HostBridgeState{
			PrefsWriter: writer,
		},
	}
	a.Prefs.ReduceMotion = "on"
	h := &splitTestHarness{app: a, reg: reg, dir: dir}

	a.Bus.ResetPanelHeaderTransient = func() {}
	a.Bus.CleanupPanelTab = func(*state.PanelTab) { h.cleanedTabs++ }
	a.Bus.SyncOpenPanelsWorkspace = func(bool) { h.workspaceRef++ }
	a.Bus.SessionTitleByID = func(id string) string {
		if s, ok := a.FindSession(id); ok {
			return s.Title
		}
		return ""
	}
	a.Bus.ShowSession = func(id string) {
		if id != "" && a.Views[id] == nil {
			a.Views[id] = &state.SessionView{Id: id}
		}
	}

	plg := New(a)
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
	h.app.LastWinW = 1200

	// 为 s1 预先挂一个常驻终端标签，验证切焦保存/恢复面板态且绝不销毁 PTY。
	termTab := &state.PanelTab{Id: 1, Kind: state.PanelTerminal, Number: 1}
	h.app.PanelOpen = true
	h.app.PanelTabs = []*state.PanelTab{termTab}
	h.app.ActivePanelTabID = 1

	if !h.plugin.OpenSplit(nil, "s2") {
		t.Fatal("OpenSplit(s2) should succeed on 1200px")
	}
	if h.cleanedTabs != 0 {
		t.Fatalf("opening split must never destroy background terminal tabs, cleaned=%d", h.cleanedTabs)
	}
	if h.app.CurrentID != "s2" || !h.app.Panes.IsSplit() {
		t.Fatalf("unexpected state after OpenSplit: cur=%q split=%v", h.app.CurrentID, h.app.Panes.IsSplit())
	}

	dark := false
	mounts := map[string]int{}
	lastReqs := map[string]stateplugins.PaneRenderReq{}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		w, hh := c.Size()
		h.app.LastWinW = w
		h.plugin.BuildStageBody(c, p, w, hh, func(req stateplugins.PaneRenderReq) {
			lastReqs[req.PaneID] = req
			body := ui.Box(c.Key("body-content-" + req.PaneID)).Fill().Background(p.Accent)
			ui.Local(body, "mount-marker", func() int {
				mounts[req.PaneID]++
				return mounts[req.PaneID]
			})
			body.Children(func() {
				ui.Text(c, "Body:"+req.SessionID).FontSize(13).TextColor(p.Ink)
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
	tester.ClickAt(250, 360)
	tester.Frame()
	if h.app.CurrentID != "s1" || !lastReqs[pane.PrimaryID].Focused || lastReqs[pane.SecondaryID].Focused {
		t.Fatalf("clicking unfocused left pane must focus s1: cur=%q left=%+v right=%+v",
			h.app.CurrentID, lastReqs[pane.PrimaryID], lastReqs[pane.SecondaryID])
	}
	if mounts[pane.PrimaryID] != 1 || mounts[pane.SecondaryID] != 1 {
		t.Fatalf("focus switch must not remount panes: mounts=%+v", mounts)
	}
	if !h.app.PanelOpen || len(h.app.PanelTabs) != 1 || h.app.PanelTabs[0] != termTab || h.cleanedTabs != 0 {
		t.Fatalf("focusing back to s1 must restore live terminal tab intact: open=%v tabs=%d cleaned=%d",
			h.app.PanelOpen, len(h.app.PanelTabs), h.cleanedTabs)
	}
	if len(h.focusEvents) == 0 || h.focusEvents[len(h.focusEvents)-1].SessionID != "s1" {
		t.Fatalf("expected EventPaneFocusChanged for s1, got %+v", h.focusEvents)
	}

	// 4. 切暗色主题与浅色主题多帧渲染，确认非焦点右屏在深浅色下均有压淡遮罩且零 panic。
	dark = true
	tester.Frame()
	tester.Frame()
	darkImg := tester.Image()
	if darkImg.RGBAAt(250, 360) == darkImg.RGBAAt(950, 360) {
		t.Fatalf("expected dark-mode unfocused veil pixel difference between focused left and unfocused right")
	}
	dark = false
	tester.Frame()
}

func TestDividerDragZeroClickCancelDoubleClickAndKeyboard(t *testing.T) {
	h := newSplitTestHarness(t)
	h.app.LastWinW = 1200
	if !h.plugin.OpenSplit(nil, "s2") {
		t.Fatal("OpenSplit(s2) failed")
	}

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		w, hh := c.Size()
		h.app.LastWinW = w
		h.plugin.BuildStageBody(c, p, w, hh, func(req stateplugins.PaneRenderReq) {
			ui.Box(c.Key("drag-pane-" + req.PaneID)).Fill()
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
	tester.Press(cx, cy)
	tester.Release(cx, cy)
	tester.Frame()
	if h.plugin.Controller().Share() != splitdomain.DefaultShare || h.plugin.drag.active {
		t.Fatalf("0px click must not mutate share or leak drag state: share=%v active=%v",
			h.plugin.Controller().Share(), h.plugin.drag.active)
	}

	// 2. 真实向右拖拽 +120px（总宽 1200 → share=0.6），松手持久化 ChatSplitRatio。
	tester.Press(cx, cy)
	tester.Move(cx+120, cy)
	tester.Release(cx+120, cy)
	tester.Frame()
	if math.Abs(float64(h.plugin.Controller().Share()-0.6)) > 0.015 {
		t.Fatalf("expected dragged share near 0.6, got %v", h.plugin.Controller().Share())
	}
	if h.plugin.drag.active {
		t.Fatal("drag state must clear on release")
	}
	if math.Abs(float64(h.app.Prefs.ChatSplitRatio-h.plugin.Controller().Share())) > 0.001 {
		t.Fatalf("expected Prefs.ChatSplitRatio synced: pref=%v ctrl=%v", h.app.Prefs.ChatSplitRatio, h.plugin.Controller().Share())
	}
	h.app.PrefsWriter.Close()
	rawPrefs, err := os.ReadFile(prefstore.Path(h.dir))
	if err != nil || !strings.Contains(string(rawPrefs), `"chatSplitRatio"`) {
		t.Fatalf("expected chatSplitRatio persisted on disk: err=%v raw=%s", err, string(rawPrefs))
	}
	// 重建 writer 供后续持久化断言。
	h.app.PrefsWriter = prefstore.NewWriter(h.dir, nil)

	// 3. 拖拽中途触发 PressCanceled：立即清态并回滚至起点比例，不卡死。
	shareBeforeCancel := h.plugin.Controller().Share()
	divRect2, ok := tester.Find(m.SplitDividerLabel())
	if !ok {
		t.Fatal("divider hit zone missing after drag")
	}
	cx2 := divRect2.X + divRect2.W/2
	tester.Press(cx2, cy)
	tester.Move(cx2-90, cy)
	tester.CancelPress()
	tester.Frame()
	if h.plugin.drag.active {
		t.Fatal("PressCanceled must clear drag state")
	}
	if math.Abs(float64(h.plugin.Controller().Share()-shareBeforeCancel)) > 0.002 {
		t.Fatalf("PressCanceled should rollback share to %v, got %v", shareBeforeCancel, h.plugin.Controller().Share())
	}

	// 4. 双击分割线复位 0.5。
	tester.ClickAt(cx2, cy)
	tester.ClickAt(cx2, cy)
	tester.Frame()
	if h.plugin.Controller().Share() != splitdomain.DefaultShare || h.app.Prefs.ChatSplitRatio != splitdomain.DefaultShare {
		t.Fatalf("double-click must reset share to 0.5: ctrl=%v pref=%v",
			h.plugin.Controller().Share(), h.app.Prefs.ChatSplitRatio)
	}

	// 5. 聚焦分割线后键盘 ArrowRight(+16px)、Shift+ArrowLeft(-64px) 与 Home 复位。
	divRect3, _ := tester.Find(m.SplitDividerLabel())
	tester.ClickAt(divRect3.X+divRect3.W/2, cy)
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
}

func TestNarrowRejectDegradeRestoreAndSettingsForm(t *testing.T) {
	h := newSplitTestHarness(t)
	m := locales.In("zh-Hans")

	// 1. 窄屏 < 760px 拒开并弹警告 Toast。
	h.app.LastWinW = 700
	if h.plugin.OpenSplit(nil, "s2") {
		t.Fatal("OpenSplit must fail on 700px window")
	}
	if len(h.app.PendingToasts) == 0 || h.app.PendingToasts[0].Type != "warning" || h.app.PendingToasts[0].Title != m.SplitTooNarrow() {
		t.Fatalf("expected narrow warning toast %q, got %+v", m.SplitTooNarrow(), h.app.PendingToasts)
	}

	// 2. 宽屏打开分屏后缩窄工作区到 800px（< 841）：临时退化单屏，拉宽回 1200px 自动恢复且聚焦右屏不重挂。
	h.app.LastWinW = 1200
	if !h.plugin.OpenSplit(nil, "s2") {
		t.Fatal("OpenSplit should succeed on 1200px")
	}
	stageW := float32(1200)
	rightMounts := 0
	var renderedSessions []string

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		renderedSessions = renderedSessions[:0]
		h.plugin.BuildStageBody(c, p, stageW, 640, func(req stateplugins.PaneRenderReq) {
			renderedSessions = append(renderedSessions, req.SessionID)
			box := ui.Box(c.Key("deg-body-" + req.PaneID)).Fill()
			if req.PaneID == pane.SecondaryID {
				ui.Local(box, "m", func() int {
					rightMounts++
					return rightMounts
				})
			}
		})
	}, 1200, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if !slices.Equal(renderedSessions, []string{"s1", "s2"}) {
		t.Fatalf("expected dual render [s1 s2], got %v", renderedSessions)
	}

	stageW = 800
	tester.Frame()
	if !slices.Equal(renderedSessions, []string{"s2"}) || !h.plugin.IsStageActive() {
		t.Fatalf("stage < 841px should degrade to single focused [s2] keeping memory active: rendered=%v active=%v",
			renderedSessions, h.plugin.IsStageActive())
	}
	if vis := h.plugin.VisibleSessionIDs(); !slices.Equal(vis, []string{"s2"}) {
		t.Fatalf("degraded VisibleSessionIDs should only contain focused [s2], got %v", vis)
	}

	stageW = 1200
	tester.Frame()
	if !slices.Equal(renderedSessions, []string{"s1", "s2"}) || rightMounts != 1 {
		t.Fatalf("widening back to 1200px must auto-restore [s1 s2] without remounting right pane: rendered=%v mounts=%d",
			renderedSessions, rightMounts)
	}

	// 3. 设置面板 SettingsContributor：渲染当前比例、点击 40/60、60/40 与一键重置 50/50。
	settingsTester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		p.Reduced = true
		h.plugin.BuildSettingsBody(c, p, m)
	}, 640, 240)
	settingsTester.SetLocale("zh-Hans")
	settingsTester.Frame()
	if !settingsTester.HasText(m.SplitSettingsRatioValue(50, 50)) {
		t.Fatalf("expected 50%%/50%% badge in settings, got %q", settingsTester.Texts())
	}
	if err := settingsTester.Click(m.SplitSettingsPreset4060()); err != nil {
		t.Fatalf("click 40/60 preset failed: %v", err)
	}
	settingsTester.Frame()
	if math.Abs(float64(h.app.Prefs.ChatSplitRatio-0.4)) > 0.001 || !settingsTester.HasText(m.SplitSettingsRatioValue(40, 60)) {
		t.Fatalf("expected 40/60 applied, ratio=%v texts=%q", h.app.Prefs.ChatSplitRatio, settingsTester.Texts())
	}
	if err := settingsTester.Click(m.SplitSettingsReset()); err != nil {
		t.Fatalf("click reset ratio failed: %v", err)
	}
	settingsTester.Frame()
	if math.Abs(float64(h.app.Prefs.ChatSplitRatio-0.5)) > 0.001 {
		t.Fatalf("expected reset to 0.5, got %v", h.app.Prefs.ChatSplitRatio)
	}
	if !deskwin.IsSessionHighlightedInSidebar(h.app, "s1") || !deskwin.IsSessionHighlightedInSidebar(h.app, "s2") {
		t.Fatal("both split sessions must remain highlighted in sidebar")
	}
}

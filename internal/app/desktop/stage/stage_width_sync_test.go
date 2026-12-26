// stage_width_sync_test.go 回归验证双分屏拖拽同步 ChatPane.StageW 响应式信号及切焦重绑环境开关句柄。
package stage

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestSplitStageDragSyncsPaneStageWReactively(t *testing.T) {
	h := newStageTestHarness(t)
	h.app.MainWindow().LastWinW = 1800
	if !h.stage.OpenSplit("s2") {
		t.Fatal("OpenSplit(s2) should succeed on 1800px")
	}

	mounts := map[string]int{}
	observedLeftW := float32(0)
	observedRightW := float32(0)

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		sz := ui.Untrack(ui.Current().Size().Get)
		h.app.MainWindow().LastWinW = sz.Width

		leftPane := h.app.Pane(pane.PrimaryID)
		rightPane := h.app.Pane(pane.SecondaryID)
		ui.Watch(leftPane.WatchStageW, func(w, _ float32) {
			observedLeftW = w
		})
		ui.Watch(rightPane.WatchStageW, func(w, _ float32) {
			observedRightW = w
		})

		h.stage.BuildStageBody(sz.Width, sz.Height, func(req PaneRenderReq) {
			mounts[req.PaneID]++
			ui.Box().Key("sync-pane-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	}, 1800, 720)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	left := h.app.Pane(pane.PrimaryID)
	right := h.app.Pane(pane.SecondaryID)

	assertNear := func(label string, got, want float32) {
		t.Helper()
		if math.Abs(float64(got-want)) > 2 {
			t.Fatalf("%s: got=%.1f want=%.1f", label, got, want)
		}
	}

	// 初始 1800px 均分，拖拽调整比例使左屏跨 1100 -> 700 -> 1100，验证 StageW 与 WatchStageW 实时联动且零重挂。
	for _, targetLeft := range []float32{1100, 700, 1100} {
		h.stage.Controller().SetShare(targetLeft / 1800)
		h.stage.bumpUI()
		tester.Frame()
		tester.Frame()

		wantRight := float32(1800) - pane.SplitDividerWidth - left.StageW
		assertNear("left.StageW", left.StageW, targetLeft)
		assertNear("observedLeftW", observedLeftW, targetLeft)
		assertNear("right.StageW", right.StageW, wantRight)
		assertNear("observedRightW", observedRightW, wantRight)
	}

	if mounts[pane.PrimaryID] != 1 || mounts[pane.SecondaryID] != 1 {
		t.Fatalf("分屏宽度调整不得重建窗格：mounts=%+v", mounts)
	}
	assertCleanSignals(t, tester)
}

func TestSplitTopRowFocusSwitchRebindsEnvToggleHandle(t *testing.T) {
	h := newStageTestHarness(t)
	h.app.MainWindow().LastWinW = 1200
	if !h.stage.OpenSplit("s2") {
		t.Fatal("OpenSplit(s2) should succeed on 1200px")
	}

	mainWin := h.app.MainWindow()
	envSt := &mainWin.EnvCard

	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.RGB(59, 130, 246), 0.6)
		p.Reduced = true
		theme.Bind(theme.StaticReader(p))
		ui.Column().Key("env-top-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Key("env-top-bar").Style(s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill)).Children(func() {
				h.stage.BuildStageTopRow(1200, 600, 10, 10, func(req StagePaneTopRowReq) {
					cp := h.app.Pane(req.PaneID)
					ui.Row().Key("split-"+req.PaneID+"-top-test").Style(
						s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center), s.Gap(6),
					).Children(func() {
						ui.Text(req.SessionID)
						ui.Spacer().Style(s.MinWidth(4))
						type envToggleKey struct {
							sid     string
							focused bool
						}
						ui.DynamicOn(func() envToggleKey {
							_ = h.app.WatchStageNav()
							return envToggleKey{sid: req.SessionID, focused: h.app.IsActivePane(cp)}
						}, func(k envToggleKey) {
							envview.BuildToggleScoped(locales.In("zh-Hans"), envSt, envview.Host{
								SessionID: k.sid,
								Mode:      envview.ModeOverlay,
							}, nil, "split-"+req.PaneID+"-", k.focused)
						})
						if req.Split && req.OnClose != nil {
							action.IconButton(action.IconSpec{
								Key:        "split-close-" + req.PaneID,
								Icon:       icons.Close,
								Label:      req.CloseTip,
								Size:       28,
								IconSize:   13,
								Radius:     6,
								ShrinkZero: true,
								OnClick:    req.OnClose,
							})
						}
					})
				})
			})
			ui.Row().Key("env-top-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				h.stage.BuildStageBody(1200, 600, func(req PaneRenderReq) {
					ui.Box().Key("env-body-"+req.PaneID).Style(s.Width(s.Fill), s.Height(s.Fill))
				})
			})
		})
	}, 1200, 640)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	// 初始焦点在右屏 s2：ToggleBtn 应绑定在右半区（X > 600）。
	if !envSt.ToggleBtn.Valid() || envSt.ToggleBtn.Bounds().X <= 600 {
		t.Fatalf("初始右屏聚焦时 ToggleBtn 应绑定右屏按钮：valid=%v bounds=%+v", envSt.ToggleBtn.Valid(), envSt.ToggleBtn.Bounds())
	}
	rightToggleRect := envSt.ToggleBtn.Bounds()

	// 切换焦点至左屏 s1：ToggleBtn 应立即重绑到左半区（X < 600），且按下态归属左屏开关。
	if !h.stage.FocusPane(pane.PrimaryID) {
		t.Fatal("FocusPane(primary) should succeed")
	}
	tester.Frame()
	tester.Frame()
	if !envSt.ToggleBtn.Valid() || envSt.ToggleBtn.Bounds().X >= 600 {
		t.Fatalf("切焦至左屏后 ToggleBtn 应立即重绑左屏按钮：valid=%v bounds=%+v", envSt.ToggleBtn.Valid(), envSt.ToggleBtn.Bounds())
	}
	leftToggleRect := envSt.ToggleBtn.Bounds()
	leftCenter := ui.Point{X: leftToggleRect.X + leftToggleRect.W/2, Y: leftToggleRect.Y + leftToggleRect.H/2}
	tester.Press(leftCenter, 0)
	if !envSt.TogglePressedInside {
		t.Fatal("按下新聚焦左屏的环境开关按钮应置位 TogglePressedInside")
	}
	tester.Release(leftCenter)
	tester.Frame()

	// 再切回右屏 s2：ToggleBtn 应重绑回右半区原位置。
	if !h.stage.FocusPane(pane.SecondaryID) {
		t.Fatal("FocusPane(secondary) should succeed")
	}
	tester.Frame()
	tester.Frame()
	if !envSt.ToggleBtn.Valid() || math.Abs(float64(envSt.ToggleBtn.Bounds().X-rightToggleRect.X)) > 2 {
		t.Fatalf("切回右屏后 ToggleBtn 应重绑回右屏按钮：valid=%v got=%+v wantX=%.1f",
			envSt.ToggleBtn.Valid(), envSt.ToggleBtn.Bounds(), rightToggleRect.X)
	}
	assertCleanSignals(t, tester)
}

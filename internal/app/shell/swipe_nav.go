// swipe_nav.go 装配主窗口触控板双指水平历史导航控制器，隔离右侧面板/弹窗/独立页并在对话主舞台边缘渲染跟手指示器。
package shell

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/platform"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// trackpadSwipePrefEnabled 读取系统触控板双指翻页开关，允许同包测试按需覆写以覆盖系统关/开双分支。
var trackpadSwipePrefEnabled = platform.TrackpadSwipeNavigationEnabled

// initMainSwipeNav 在主窗口根作用域创建触控板双指水平历史导航控制器并挂载自动取消监听。
func (a *app) initMainSwipeNav(
	c *ui.Context,
	palRes ui.Reader[theme.Palette],
	vs *shellViewState,
) *anim.SwipeNavController {
	mainWin := a.MainWindow()
	ctrl := anim.NewSwipeNavController(anim.SwipeNavOptions{
		Enabled: func() bool { return trackpadSwipePrefEnabled() },
		CanStartAt: func(x, y float32) bool {
			return a.canStartSwipeNavAt(vs, x, y)
		},
		CanStep: func(delta int) bool {
			if a.hasAnyOverlayOpen() || mainWin.ActivePluginRailPage != "" {
				return false
			}
			return a.CanStepHistory(delta)
		},
		OnNavigate: func(delta int) {
			if a.hasAnyOverlayOpen() || mainWin.ActivePluginRailPage != "" {
				return
			}
			a.sessions.StepHistory(delta)
		},
		Reduced: func() bool {
			return a.ReduceMotion() || palRes.Peek().Reduced
		},
	})

	activeReader := c.WindowActive()
	firstGuard := true
	// 因为 ui.Watch 会在挂载期同步触发一次初始回调，所以使用 firstGuard 跳过首帧，
	// 仅在弹窗打开、切入独立页、面板最大化或窗口失焦时主动中止未完成的横滑手势。
	ui.Watch(func() bool {
		a.watchDomains(kit.DomainOverlays, kit.DomainLayout)
		mainWin.OverlaySignals().WatchAllOverlaySignals()
		ls := vs.layoutMemo.Get()
		g := vs.geomMemo.Get()
		return !activeReader.Get() || a.hasAnyOverlayOpen() || ls.inStandalonePage || g.slide.FullyMaximized
	}, func(blocked, _ bool) {
		if firstGuard {
			firstGuard = false
			return
		}
		if blocked {
			ctrl.Cancel()
		}
	})
	return ctrl
}

func (a *app) canStartSwipeNavAt(vs *shellViewState, x, y float32) bool {
	if a.hasAnyOverlayOpen() {
		return false
	}
	ls := vs.layoutMemo.Peek()
	g := vs.geomMemo.Peek()
	if ls.inStandalonePage || g.slide.FullyMaximized {
		return false
	}
	// 指针位于右侧面板区域（文件/Diff/终端/预览/浏览器）时不截获横滑，保持面板内独立横向滚动体验。
	if !g.slide.SingleStacked && g.geom.CurPanelW > 0.5 && ls.winW > 0 {
		panelLeft := ls.winW - kit.CardInset - g.geom.CurPanelW
		if x >= panelLeft {
			return false
		}
	}
	if g.slide.SingleStacked && ls.panelOpen {
		if g.slide.WantMax {
			return false
		}
		if a.ChatSplit.StageH > 0 && y > ls.topInsetH+a.ChatSplit.StageH {
			return false
		}
	}
	return true
}

func (a *app) buildMainSwipeNavOverlay(vs *shellViewState) {
	if vs == nil || vs.swipeNav == nil {
		return
	}
	vs.swipeNav.BuildOverlay(icons.ArrowLeft, icons.ArrowRight)
}

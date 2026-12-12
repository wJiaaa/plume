// stage.go 实现 StageLayoutContributor 与 StageTopRowContributor：
// macOS 下将双屏标题栏与 20px 居中竖线渲染在窗口顶行，卡片内仅留正文与 1px 分割线（对齐 Electron Chat.tsx）。
package splitview

import (
	"runtime"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	splitdomain "plume/internal/plugin/builtin/splitview"
	"plume/internal/ui/tokens/theme"
)

const (
	splitUnfocusedVeilMax float32 = 0.45
	splitHeaderDimOpacity float32 = 0.6
	splitTopDividerHeight float32 = 20
)

// IsStageActive 报告分屏插件当前是否接管主聊天舞台（含窄屏临时退化保活期，确保不重挂聚焦窗格）。
func (p *Plugin) IsStageActive() bool {
	return p.enabled.Load() && p.ctrl.Active()
}

// ActiveSessionID 返回当前激活窗格绑定的会话 ID。
func (p *Plugin) ActiveSessionID() string {
	if p.app == nil {
		return ""
	}
	return p.app.CurrentID
}

// VisibleSessionIDs 返回当前屏上实际可见的非空会话 ID（窄屏退化单屏时仅返回焦点会话）。
func (p *Plugin) VisibleSessionIDs() []string {
	if !p.enabled.Load() || p.app == nil {
		return nil
	}
	if !p.ctrl.Active() {
		if p.app.CurrentID == "" {
			return nil
		}
		return []string{p.app.CurrentID}
	}
	if !p.isSplitVisibleNow() {
		if p.app.CurrentID == "" {
			return nil
		}
		return []string{p.app.CurrentID}
	}
	return p.ctrl.VisibleSessionIDs(p.app.CurrentID)
}

func (p *Plugin) isSplitVisibleNow() bool {
	if !p.ctrl.Active() || p.app == nil {
		return false
	}
	winW := p.app.Overlays.LastWinW
	if winW <= 0 {
		winW = splitdomain.CompactMaxWidth
	}
	stageW := p.recordedStageW()
	if stageW <= 0 {
		stageW = splitdomain.MinSplitStageWidth
	}
	return p.ctrl.ComputeLayout(p.app.CurrentID, winW, stageW).SplitRendered
}

// IsSplitRendered 报告在给定窗口与舞台宽度下当前帧是否实际并排渲染双屏（未因窄窗退化）。
func (p *Plugin) IsSplitRendered(winW, stageW float32) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil {
		return false
	}
	if winW <= 0 {
		winW = stageW
	}
	return p.ctrl.ComputeLayout(p.app.CurrentID, winW, stageW).SplitRendered
}

func layoutEqual(a, b splitdomain.Layout) bool {
	return a.SplitRendered == b.SplitRendered &&
		a.DividerX == b.DividerX &&
		a.LeftWidth == b.LeftWidth &&
		a.RightWidth == b.RightWidth &&
		a.Share == b.Share &&
		slices.Equal(a.Panes, b.Panes)
}

func slotForSide(lay splitdomain.Layout, side splitdomain.Side) (splitdomain.PaneSlot, bool) {
	for _, sl := range lay.Panes {
		if sl.Side == side {
			return sl, true
		}
	}
	return splitdomain.PaneSlot{}, false
}

func (p *Plugin) reactiveWindowWidth(fallback float32) float32 {
	if c := tryCurrentUI(); c != nil {
		if sz := c.Size().Get(); sz.Width > 0 {
			return sz.Width
		}
	}
	if p.app != nil && p.app.Overlays.LastWinW > 0 {
		return p.app.Overlays.LastWinW
	}
	return fallback
}

// BuildStageBody 接管主聊天舞台布局：渲染稳定键控左右双屏、1px 竖线 + 9px 拖拽热区与非焦点纯色压淡蒙层。
func (p *Plugin) BuildStageBody(
	width, height float32,
	renderPane func(req stateplugins.PaneRenderReq),
) bool {
	if !p.enabled.Load() || !p.ctrl.Active() || p.app == nil || renderPane == nil {
		return false
	}
	p.setRecordedStageW(width)
	p.syncPanesFromController(p.app.CurrentID)

	r := theme.Reader()
	palRed := theme.ReducedOf(r)
	reducedFn := func() bool {
		return palRed() || (p.app != nil && p.app.ReduceMotion())
	}
	readMsgs := p.messagesReader()
	shellCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })
	lineFloatCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineFloat })

	rev := p.ensureRev()
	stageBox := ui.Box().Key("split-stage").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.Background(shellCol),
	)
	stageSize := stageBox.Size()
	layMemo := ui.NewMemoFunc(func() splitdomain.Layout {
		rev.Get()
		ww := p.reactiveWindowWidth(width)
		w := stageSize.Get().Width
		if w <= 0 {
			w = width
		}
		p.setRecordedStageW(w)
		return p.ctrl.ComputeLayout(p.app.CurrentID, ww, w)
	}, layoutEqual)

	showLeft := ui.NewMemo(func() bool {
		_, ok := slotForSide(layMemo.Get(), splitdomain.SideLeft)
		return ok
	})
	showRight := ui.NewMemo(func() bool {
		_, ok := slotForSide(layMemo.Get(), splitdomain.SideRight)
		return ok
	})
	showSplit := ui.NewMemo(func() bool {
		return layMemo.Get().SplitRendered
	})

	stageBox.Children(func() {
		ui.Row().Key("split-row").Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch),
		).Children(func() {
			ui.Show(showLeft, func() {
				p.buildSplitPane(r, readMsgs, splitdomain.SideLeft, layMemo, height, reducedFn, renderPane)
			})
			ui.Show(showSplit, func() {
				ui.Box().Key("split-divider-line").Style(
					s.Width(splitdomain.DividerWidth), s.NoShrink(true), s.Height(s.Fill), s.Background(lineFloatCol),
				)
			})
			ui.Show(showRight, func() {
				p.buildSplitPane(r, readMsgs, splitdomain.SideRight, layMemo, height, reducedFn, renderPane)
			})
		})
		ui.Show(showSplit, func() {
			p.buildDividerHitZone(r, readMsgs, layMemo, func() float32 {
				if w := ui.Untrack(stageSize.Get).Width; w > 0 {
					return w
				}
				return width
			}, reducedFn)
		})
	})
	return true
}

func (p *Plugin) buildSplitPane(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	side splitdomain.Side,
	layMemo *ui.Memo[splitdomain.Layout],
	totalH float32,
	reducedFn func() bool,
	renderPane func(req stateplugins.PaneRenderReq),
) {
	slotMemo := ui.NewMemo(func() splitdomain.PaneSlot {
		sl, _ := slotForSide(layMemo.Get(), side)
		return sl
	})
	initLay := ui.Untrack(layMemo.Get)
	initSlot := ui.Untrack(slotMemo.Get)
	slotID := initSlot.PaneID
	if slotID == "" {
		if side == splitdomain.SideRight {
			slotID = splitdomain.PaneRightID
		} else {
			slotID = splitdomain.PaneLeftID
		}
	}
	paneID := sideToPaneID(side)

	var paneAttrs []s.Attr
	paneAttrs = append(paneAttrs,
		s.Height(s.Fill),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })),
		s.Overflow(s.Clip),
	)
	if side == splitdomain.SideLeft {
		paneAttrs = append(paneAttrs,
			s.Width(func() s.Length {
				lay := layMemo.Get()
				if lay.SplitRendered {
					return s.Px(slotMemo.Get().Width)
				}
				return s.Fill
			}),
			s.Shrink(func() float32 {
				if layMemo.Get().SplitRendered {
					return 0
				}
				return 1
			}),
		)
	} else {
		paneAttrs = append(paneAttrs, s.Grow(1), s.MinWidth(0))
	}
	paneBox := ui.Column().Key("split-pane-" + slotID).Style(paneAttrs...)

	veilProgress := theme.AnimateToOrJump(func() float32 {
		lay := layMemo.Get()
		sl := slotMemo.Get()
		if lay.SplitRendered && !sl.Focused {
			return 1
		}
		return 0
	}, ui.Animation{
		Duration: anim.PlumeDurationBase,
		Ease:     anim.EasePlumeOut,
	}, reducedFn)

	inCardHeaderH := float32(0)
	if runtime.GOOS != "darwin" {
		inCardHeaderH = kit.MainToolbarHeight
	}

	paneBox.Children(func() {
		bodyH := max(float32(0), totalH-inCardHeaderH)
		bodyWrap := ui.Box().Key("split-body-"+slotID).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		)
		bodyWrap.ObserveInput(func(ev ui.InputEvent) {
			lay := ui.Untrack(layMemo.Get)
			sl := ui.Untrack(slotMemo.Get)
			if lay.SplitRendered && !sl.Focused && (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown) {
				p.FocusPane(slotID)
			}
		})

		bodyWrap.Children(func() {
			sessionID := initSlot.SessionID
			renderPane(stateplugins.PaneRenderReq{
				PaneID:    paneID,
				SessionID: sessionID,
				Focused:   initSlot.Focused,
				Split:     initLay.SplitRendered,
				IsChild:   false,
				Width:     initSlot.Width,
				Height:    bodyH,
				HeaderSlot: stateplugins.StageHeaderSlot{
					ShowClose: initLay.SplitRendered,
					CloseTip:  locales.SplitClosePane,
					OnClose: func() {
						p.CloseScreen(ui.Untrack(slotMemo.Get).SessionID)
					},
				},
				OnFocus: func() {
					p.FocusPane(slotID)
				},
			})

			// 非焦点纯色压淡蒙层：macOS 覆满整个分屏卡片身子，Windows/Linux 覆在卡片首行标题栏下方。
			ui.Box().Key("split-veil-"+slotID).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(inCardHeaderH), s.Right(0), s.Bottom(0),
				s.Background(func() s.Color {
					a := theme.Lerp(0, splitUnfocusedVeilMax, veilProgress.Get())
					if a <= 0.002 {
						return s.Transparent
					}
					return r.Get().Shell.Alpha(a)
				}),
			).IgnoreInput(true).AccessHidden(true)
		})
	})
}

func (p *Plugin) resolveSessionTitle(sessionID string, m locales.Messages) string {
	if sessionID == "" {
		return m.TrayNewSessionFallback()
	}
	if p.app != nil {
		if p.shellHost.SessionTitleByID != nil {
			if t := p.shellHost.SessionTitleByID(sessionID); t != "" {
				return t
			}
		}
		if s, ok := p.app.FindSession(sessionID); ok && s.Title != "" {
			return s.Title
		}
	}
	return m.TrayNewSessionFallback()
}

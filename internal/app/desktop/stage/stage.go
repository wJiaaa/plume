// stage.go 实现主聊天舞台的双会话分屏主体渲染、窄屏临时退化保活与非焦点纯色压淡蒙层。
package stage

import (
	"math"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	splitUnfocusedVeilMax float32 = 0.45
	splitHeaderDimOpacity float32 = 0.6
	splitTopDividerHeight float32 = 20
)

// IsStageActive 报告主舞台双会话分屏当前是否处于接管态（含窄屏临时退化保活期，避免重挂聚焦窗格）。
func (c *Controller) IsStageActive() bool {
	return c != nil && c.app != nil && c.app.IsSplitStageActive()
}

// ActiveSessionID 返回当前激活窗格绑定的会话 ID。
func (c *Controller) ActiveSessionID() string {
	if c == nil || c.app == nil {
		return ""
	}
	return c.app.CurrentID
}

// VisibleSessionIDs 返回当前屏上实际可见的非空会话 ID（分屏关闭返回 nil；窄屏退化单屏时仅返回焦点会话）。
func (c *Controller) VisibleSessionIDs() []string {
	if c == nil || c.app == nil || !c.app.IsSplitViewEnabled() {
		return nil
	}
	if !c.app.IsSplitStageActive() {
		if curID := c.app.CurrentID; curID != "" {
			return []string{curID}
		}
		return nil
	}
	return c.app.VisibleStageSessionIDs()
}

// IsSplitRendered 报告在给定窗口与舞台宽度下当前帧是否实际并排渲染双屏（未因窄窗退化）。
func (c *Controller) IsSplitRendered(winW, stageW float32) bool {
	if c == nil || c.app == nil {
		return false
	}
	return c.app.IsSplitStageRendered(winW, stageW)
}

func layoutEqual(a, b pane.SplitLayout) bool {
	return a.SplitRendered == b.SplitRendered &&
		a.DividerX == b.DividerX &&
		a.LeftWidth == b.LeftWidth &&
		a.RightWidth == b.RightWidth &&
		a.Share == b.Share &&
		slices.Equal(a.Panes, b.Panes)
}

func slotForSide(lay pane.SplitLayout, side pane.SplitSide) (pane.SplitPaneSlot, bool) {
	for _, sl := range lay.Panes {
		if sl.Side == side {
			return sl, true
		}
	}
	return pane.SplitPaneSlot{}, false
}

func (c *Controller) reactiveWindowWidth(fallback float32) float32 {
	ctx := ui.Current()
	if sz := ctx.Size().Get(); sz.Width > 0 {
		return sz.Width
	}
	if c.app != nil {
		if mainWin := c.app.MainWindow(); mainWin != nil && mainWin.LastWinW > 0 {
			return mainWin.LastWinW
		}
	}
	return fallback
}

// BuildStageBody 接管主聊天舞台布局：渲染稳定键控左右双屏、1px 竖线 + 9px 拖拽热区与非焦点纯色压淡蒙层。
func (c *Controller) BuildStageBody(
	width, height float32,
	renderPane func(req PaneRenderReq),
) bool {
	// 外层 ui.Show/DynamicOn 已响应式追踪 IsStageActive，此处仅为构建体同步门控防裸读取。
	if !ui.Untrack(c.IsStageActive) || renderPane == nil {
		return false
	}
	c.app.ChatSplit.LastStageW = width
	c.app.SyncSplitPanesFromController(c.app.CurrentID)

	r := theme.Reader()
	palRed := theme.ReducedOf(r)
	reducedFn := func() bool {
		return palRed() || (c.app != nil && c.app.ReduceMotion())
	}
	readMsgs := c.messagesReader()

	rev := c.ensureRev()
	stageBox := ui.Box().Key("split-stage").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.Background(s.Palette.Background),
	)
	stageSize := stageBox.Size()
	layMemo := ui.NewMemoFunc(func() pane.SplitLayout {
		rev.Get()
		_ = c.app.WatchStageNav()
		ww := c.reactiveWindowWidth(width)
		w := stageSize.Get().Width
		if w <= 0 {
			w = width
		}
		c.app.ChatSplit.LastStageW = w
		return c.app.EnsureSplitStage().ComputeLayout(c.app.CurrentID, ww, w)
	}, layoutEqual)

	showLeft := ui.NewMemo(func() bool {
		_, ok := slotForSide(layMemo.Get(), pane.SplitSideLeft)
		return ok
	})
	showRight := ui.NewMemo(func() bool {
		_, ok := slotForSide(layMemo.Get(), pane.SplitSideRight)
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
				c.buildSplitPane(r, readMsgs, pane.SplitSideLeft, layMemo, stageSize, height, reducedFn, renderPane)
			})
			ui.Show(showSplit, func() {
				ui.Box().Key("split-divider-line").Style(
					s.Width(pane.SplitDividerWidth), s.NoShrink(true), s.Height(s.Fill), s.Background(s.Palette.BorderStrong),
				)
			})
			ui.Show(showRight, func() {
				c.buildSplitPane(r, readMsgs, pane.SplitSideRight, layMemo, stageSize, height, reducedFn, renderPane)
			})
		})
		ui.Show(showSplit, func() {
			c.buildDividerHitZone(r, readMsgs, layMemo, func() float32 {
				if w := ui.Untrack(stageSize.Get).Width; w > 0 {
					return w
				}
				return width
			}, reducedFn)
		})
	})
	return true
}

func (c *Controller) buildSplitPane(
	r ui.Reader[theme.Palette],
	readMsgs func() locales.Messages,
	side pane.SplitSide,
	layMemo *ui.Memo[pane.SplitLayout],
	stageSize ui.Reader[ui.Size],
	totalH float32,
	reducedFn func() bool,
	renderPane func(req PaneRenderReq),
) {
	slotMemo := ui.NewMemo(func() pane.SplitPaneSlot {
		sl, _ := slotForSide(layMemo.Get(), side)
		return sl
	})
	initLay := ui.Untrack(layMemo.Get)
	initSlot := ui.Untrack(slotMemo.Get)
	slotID := initSlot.PaneID
	if slotID == "" {
		slotID = side.PaneID()
	}
	paneID := sideToPaneID(side)

	// 拖拽分割线或窗口缩放时把槽位真实宽/高响应式同步回 ChatPane，驱动右侧停靠栏与正文列宽实时联动。
	curCtx := ui.Current()
	firstSlotSync := true
	ui.Watch(func() [2]float32 {
		w := slotMemo.Get().Width
		h := stageSize.Get().Height
		if h <= 0 {
			h = totalH
		}
		return [2]float32{w, h}
	}, func(cur, _ [2]float32) {
		cp := c.app.Pane(paneID)
		if cp == nil {
			firstSlotSync = false
			return
		}
		if firstSlotSync {
			firstSlotSync = false
			// 因为 ui.Watch 首帧同步处于构建体内，同步写既有信号会触发 OwnedWrites，所以初值先落字段、差异延至 Post 对齐。
			if cur[0] > 0 {
				cp.StageW = cur[0]
				if cp.StageWSig != nil && math.Abs(float64(cp.StageWSig.Peek()-cur[0])) > 0.5 && curCtx != nil {
					curCtx.Post(func() {
						if nextW := ui.Untrack(slotMemo.Get).Width; nextW > 0 {
							cp.SetStageW(nextW)
						}
					})
				}
			}
			if cur[1] > 0 {
				cp.StageH = cur[1]
				if cp.StageHSig != nil && math.Abs(float64(cp.StageHSig.Peek()-cur[1])) > 0.5 && curCtx != nil {
					curCtx.Post(func() {
						if nextH := ui.Untrack(stageSize.Get).Height; nextH > 0 {
							cp.SetStageH(nextH)
						}
					})
				}
			}
			return
		}
		if cur[0] > 0 {
			cp.SetStageW(cur[0])
		}
		if cur[1] > 0 {
			cp.SetStageH(cur[1])
		}
	})

	var paneAttrs []s.Attr
	paneAttrs = append(paneAttrs,
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
		s.Overflow(s.Clip),
	)
	if side == pane.SplitSideLeft {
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

	paneBox.Children(func() {
		bodyWrap := ui.Box().Key("split-body-"+slotID).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		)
		bodyWrap.ObserveInput(func(ev ui.InputEvent) {
			lay := ui.Untrack(layMemo.Get)
			sl := ui.Untrack(slotMemo.Get)
			if lay.SplitRendered && !sl.Focused && (ev.Kind == ui.InputPointerDown || ev.Kind == ui.InputKeyDown) {
				c.FocusPane(slotID)
			}
		})

		bodyWrap.Children(func() {
			sessionID := initSlot.SessionID
			renderPane(PaneRenderReq{
				PaneID:    paneID,
				SessionID: sessionID,
				Focused:   initSlot.Focused,
				Split:     initLay.SplitRendered,
				IsChild:   false,
				Width:     initSlot.Width,
				Height:    totalH,
				HeaderSlot: StageHeaderSlot{
					ShowClose: initLay.SplitRendered,
					CloseTip:  locales.SplitClosePane,
					OnClose: func() {
						c.CloseScreen(ui.Untrack(slotMemo.Get).SessionID)
					},
				},
				OnFocus: func() {
					c.FocusPane(slotID)
				},
			})

			// 非焦点纯色压淡蒙层：三端分屏标题均在窗口顶行，蒙层覆满整个分屏卡片内容区。
			ui.Box().Key("split-veil-"+slotID).Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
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

func (c *Controller) resolveSessionTitle(sessionID string, m locales.Messages) string {
	if sessionID == "" {
		return m.TrayNewSessionFallback()
	}
	if c.app != nil {
		if c.host.SessionActions != nil {
			if t := c.host.SessionActions.SessionTitleByID(sessionID); t != "" {
				return t
			}
		}
		if sess, ok := c.app.FindSession(sessionID); ok && sess.Title != "" {
			return sess.Title
		}
	}
	return m.TrayNewSessionFallback()
}

// chat.go 负责对话主窗格装配、对话舞台与停靠区编排及回到底部控制。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chatmd "plume/internal/app/chat/markdown"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

const (
	timeSeparatorPause               = 30 * time.Minute
	bubbleFoldAt                     = 14
	bubbleFoldTo                     = 10
	SelectionDoubleClickWait         = 320 * time.Millisecond
	selectionQuoteGap        float32 = 6
	TranscriptHoldDuration           = 900 * time.Millisecond
)

func (a *view) buildTranscriptMarkdownOpts(cp *pane.ChatPane, pal ui.Reader[theme.Palette], cwd string, initRed bool) *markdown.Options {
	mdOpts := chatmd.OptionsForPane(a.app, a.host.Markdown, cp, pal.Peek(), cwd, 0, chatmd.KindReply)
	mdOpts.Reveal = replyReveal(a.app, initRed)
	cp.EnsureComposer().Md = *mdOpts
	return mdOpts
}

func (a *view) paneInitialWidth(cp *pane.ChatPane, fallback float32) float32 {
	if cp.StageW > 0 {
		return cp.StageW
	}
	if cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() && a.app.ChatSplit.StageW() > 0 {
		return a.app.ChatSplit.StageW()
	}
	if cp.PaneRect.W > 0 {
		return cp.PaneRect.W
	}
	return fallback
}

// buildChatPaneFor 为目标 ChatPane 渲染对话主窗格：全生命周期仅挂载 1 个常驻 Composer 实例，
// 欢迎页居中与对话态底部停靠、以及 ApprovalHostSig 悬浮/内联审批宿主归属均由舞台态派生驱动。
func (a *view) buildChatPaneFor(cp *pane.ChatPane) {
	if cp == nil {
		if cp = a.app.ActivePane(); cp == nil {
			cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		}
	}
	pal := theme.Reader()
	readMsgs := localeMsgsReader()
	isChild := cp.Mode == pane.ModeChild
	isPopout := cp.IsPopout()
	isModalOpen := func() bool {
		if isPopout {
			return a.app.HasPopoutModalOpen(cp.ID)
		}
		return a.host.OverlayState != nil && a.host.OverlayState.HasModalBackdropOpen()
	}
	paneW := ui.NewSignal(a.paneInitialWidth(cp, 0))
	paneH := ui.NewSignal(cp.PaneRect.H)
	dragOver := ui.NewSignal(false)
	paneEl := ui.Column().Key(paneScopedKey(cp, "chat-pane")).Style(
		s.Grow(1),
		s.MinWidth(0),
		s.Height(s.Fill),
		s.Background(s.Palette.Background),
	)
	cp.PaneHandle = paneEl
	if cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() {
		a.setChatPaneHandle(paneEl)
	}
	ui.AfterFrame(func() {
		if !paneEl.Valid() {
			return
		}
		r := paneEl.Bounds()
		cp.PaneRect = r
		if r.W > 0 && math.Abs(float64(r.W-paneW.Peek())) > 0.5 {
			paneW.Set(r.W)
			// 因为外层容器缩窄或分屏拖拽可能仅改变实际排版宽，移除 cp.StageW<=0 倒置守卫并同步回写，避免旧值屏蔽布局反馈。
			if math.Abs(float64(r.W-cp.StageW)) > 0.5 {
				cp.SetStageW(r.W)
			}
		}
		if r.H > 0 && math.Abs(float64(r.H-paneH.Peek())) > 0.5 {
			paneH.Set(r.H)
		}
	})
	paneEl.OnFileDragOver(func(over bool) { dragOver.Set(over && !isModalOpen()) }).OnFileDrop(func(files []string) {
		if dragOver.Set(false); isModalOpen() || len(files) == 0 {
			return
		}
		if !isChild && !isPopout {
			if win := a.app.WindowForPane(cp); win != nil {
				win.SetConfirmTarget(cp.ID, cp.SessionID)
			}
			if a.host.FocusPane != nil {
				a.host.FocusPane(cp)
			}
			cp.EnsureComposer().ComposerSignals().BumpDraft()
		}
		if a.host.AttachFilePaths != nil {
			a.host.AttachFilePaths(cp, files)
		}
	})
	// 舞台模式：0=loading, 1=empty(欢迎页/空态), 2=chat。
	stageMemo := ui.NewMemo(func() uint8 {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		if cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() {
			a.app.EnsurePanes()
		}
		sv := a.app.ViewForPane(cp)
		if sig := a.app.ViewSignal(paneSessionID(cp, sv), sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchRunning()
		}
		switch {
		case (sv != nil && sv.Loading) || (isPopout && sv == nil):
			return 0
		case sv == nil || len(sv.Messages) == 0:
			return 1
		default:
			return 2
		}
	})
	inChatMemo := ui.NewMemo(func() bool { return stageMemo.Get() == 2 })
	centeredMemo := ui.NewMemo(func() bool { return !isChild && !isPopout && stageMemo.Get() == 1 })

	initInChat := ui.Untrack(inChatMemo.Get)
	cp.InitApprovalHost(initInChat, initInChat)
	firstApprovalHostWatch := true
	ui.Watch(inChatMemo.Get, func(inChat, _ bool) {
		if firstApprovalHostWatch {
			firstApprovalHostWatch = false
			return
		}
		if !inChat {
			cp.EnsureFind().Close()
		}
		cp.SetApprovalHost(inChat, inChat)
	})
	ui.OnCleanup(func() {
		if cp.PaneHandle == paneEl {
			cp.ResetApprovalHost()
			cp.InlineRequestHandle = ui.Element{}
		}
	})

	paneEl.Children(func() {
		if !isChild && a.host.BuildBackdropLayer != nil {
			ui.DynamicOn(inChatMemo.Get, func(inChat bool) {
				scope := "new_chat"
				if inChat {
					scope = "in_chat"
				}
				ui.Box().Key(paneScopedKey(cp, "backdrop-host-"+scope)).Style(
					absFillStyles(s.ZIndex(-1))...,
				).IgnoreInput(true).Children(func() {
					a.host.BuildBackdropLayer(scope)
				})
			})
		}
		if !isChild {
			a.buildChatPaneBanners(cp, readMsgs, pal)
		}

		paneStage := ui.Box().Key(paneScopedKey(cp, "chat-stage-row")).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		)
		stageSize := paneStage.Size()
		dockCtx := viewport.BindChatPaneDock(a.chatPaneDockSpec(cp, isChild, isPopout, inChatMemo, paneW, stageSize, pal))

		paneStage.Children(func() {
			hasStageInit := false
			prevStageMode := uint8(0)
			ui.DynamicOn(stageMemo.Get, func(mode uint8) {
				prevMode := prevStageMode
				wasInit := hasStageInit
				hasStageInit, prevStageMode = true, mode
				switch mode {
				case 0:
					a.buildEmptyPanePlaceholder(cp, isPopout, locales.WindowLoadingSession, pal)
				case 1:
					if isChild || isPopout {
						a.buildEmptyPanePlaceholder(cp, isPopout, locales.WindowNoMessages, pal)
					}
				default:
					// 仅从欢迎页切入已有历史会话（paneSessionID 非空）时触发入场微升；
					// 欢迎页直接发送首条消息时草稿尚无正式 ID，保持气泡与布局零位移直出。
					curSID := paneSessionID(cp, a.app.ViewForPane(cp))
					a.buildChatStageContent(cp, dockCtx, wasInit && prevMode == 1 && curSID != "", paneH, pal)
				}
			})
			a.buildPersistentComposerHost(cp, isChild || isPopout, centeredMemo, dockCtx.CurDockWMemo, stageSize)
		})
		ui.Show(dragOver, func() { BuildFileDropOverlay(paneScopedKey(cp, "chat-drop-overlay")) })
	})
}

func (a *view) buildPersistentComposerHost(
	cp *pane.ChatPane,
	alwaysDocked bool,
	centeredMemo *ui.Memo[bool],
	curDockWMemo *ui.Memo[float32],
	stageSize ui.Reader[ui.Size],
) {
	renderComposer := func() {
		curWin := a.app.CurrentWindow()
		prev := curWin.RenderPane
		curWin.RenderPane = cp
		opts := composer.PersistentOptions{}
		if !alwaysDocked {
			opts.Centered = centeredMemo.Get
		}
		composer.BuildComposerPersistentFor(a.app, a.host.Composer, cp, opts)
		curWin.RenderPane = prev
	}
	if alwaysDocked {
		ui.Box().Key(paneScopedKey(cp, "composer-float-host")).Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(func() s.Length { return s.Px(curDockWMemo.Get()) }),
			s.Bottom(0),
			s.ZIndex(28),
		).PassThrough(true).Children(renderComposer)
		return
	}
	chatrun.BuildPersistentComposerStage(a.app, a.host.Running, cp, chatrun.PersistentStageOptions{
		Centered:  centeredMemo,
		DockWidth: curDockWMemo,
		StageSize: stageSize,
	}, renderComposer)
}

func (a *view) buildEmptyPanePlaceholder(cp *pane.ChatPane, isPopout bool, textFn func() string, pal ui.Reader[theme.Palette]) {
	ui.Box().Key(paneScopedKey(cp, "transcript-wrap")).Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if isPopout {
			ui.Box().Style(s.Padding(16, 20)).Children(func() { ui.Text(textFn).Style(s.FontSize(13), s.TextColor(palFaint(pal))) })
		}
	})
}

func (a *view) chatPaneDockSpec(
	cp *pane.ChatPane,
	isChild, isPopout bool,
	inChatMemo *ui.Memo[bool],
	paneW *ui.Signal[float32],
	stageSize ui.Reader[ui.Size],
	pal ui.Reader[theme.Palette],
) viewport.ChatPaneDockSpec {
	return viewport.ChatPaneDockSpec{
		App:                a.app,
		Pane:               cp,
		IsChild:            isChild,
		IsPopout:           isPopout,
		InChatMemo:         inChatMemo,
		PaneW:              paneW,
		StageSize:          stageSize,
		Reduced:            a.reducedReader(pal),
		PaneInitialWidth:   a.paneInitialWidth,
		PaneCWD:            a.paneCWD,
		HasRightDockedPlan: func(sv *state.SessionView) bool { return cards.HasRightDockedPlan(a.app, sv, "") },
	}
}

func (a *view) floatingApprovalOverlaySpec(cp *pane.ChatPane, readDockW func() float32, readRed func() bool) viewport.FloatingApprovalOverlaySpec {
	return viewport.FloatingApprovalOverlaySpec{
		Pane:      cp,
		ReadDockW: readDockW,
		ReadMaxW:  a.app.ChatMaxWidth,
		Reduced:   readRed,
		RenderBanner: func() {
			toolsHost := a.host.Tools
			if toolsHost == nil && a.host.Composer != nil {
				toolsHost = a.host.Composer.Tools
			}
			chattools.BuildApprovalBannerFor(a.app, toolsHost, cp)
		},
	}
}

func (a *view) floatEnvCardSpec(view *state.SessionView, cp *pane.ChatPane, floatingComposer bool, dockHSig, listW *ui.Signal[float32]) viewport.FloatEnvCardSpec {
	return viewport.FloatEnvCardSpec{
		App:                  a.app,
		View:                 view,
		Pane:                 cp,
		FloatingComposer:     floatingComposer,
		DockHSig:             dockHSig,
		ListW:                listW,
		PaneInitialWidth:     a.paneInitialWidth,
		BuildEnvironmentCard: a.host.BuildEnvironmentCard,
	}
}

func (a *view) buildChatStageContent(
	cp *pane.ChatPane,
	dock viewport.ChatPaneDockCtx,
	enterOnMount bool,
	paneH *ui.Signal[float32],
	pal ui.Reader[theme.Palette],
) {
	readRed := a.reducedReader(pal)
	reveal := viewport.SetupReveal(cp, enterOnMount, func() (string, *state.SessionView) {
		sk := dock.SessionMemo.Get()
		return sk.SID, sk.SV
	}, func() []session.Summary { return a.app.Sessions }, readRed)

	ui.Box().Key(paneScopedKey(cp, "transcript-reveal-clip")).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip),
	).Children(func() {
		ui.Box().Key(paneScopedKey(cp, "transcript-reveal-host")).Style(
			s.Width(s.Fill), s.Height(s.Fill),
			reveal.Attr(),
		).Children(func() {
			ui.DynamicOn(dock.SessionMemo.Get, func(sk viewport.StageSessionKey) {
				if sk.SV != nil {
					a.buildTranscriptForWithDock(sk.SV, cp, dock.CurDockWMemo.Get, true)
				}
			})
		})
	})
	ui.Show(dock.DockShownMemo.Get, func() {
		ui.Row().Key(paneScopedKey(cp, "env-dock-shell")).Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(25),
			s.Width(func() s.Length { return s.Px(dock.CurDockWMemo.Get()) }), s.NoShrink(true), s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				if dock.DockRevealMemo.Get() < 0.999 {
					return s.Overflow(s.Clip)
				}
				return s.Attr{}
			}),
		).PassThrough(true).Children(func() {
			ui.Show(dock.DockContentShownMemo.Get, func() {
				ui.Column().Key(paneScopedKey(cp, "env-dock-col")).Style(
					s.Width(dock.EnvState.DockLaneWidth()), s.NoShrink(true), s.Height(s.Fill), s.Padding(12, 14, 12, 0), s.Gap(12),
					ui.LiveOpacity(dock.DockRevealMemo),
					ui.LivePose(func() s.Transform {
						rev := dock.DockRevealMemo.Get()
						if rev >= 0.999 {
							return s.Transform{}
						}
						return s.Transform{X: 8 * (1 - rev)}
					}),
				).PassThrough(true).IgnoreInput(func() bool { return !dock.DockWantMemo.Get() }).Children(func() {
					ui.Show(dock.EnvDockedShownMemo.Get, func() {
						if a.host.BuildEnvironmentCard != nil {
							curWin := a.app.CurrentWindow()
							pPrev := curWin.RenderPane
							curWin.RenderPane = cp
							a.host.BuildEnvironmentCard(ui.Untrack(dock.SessionMemo.Get).SV, ui.Untrack(dock.ReadDockJudgeW))
							curWin.RenderPane = pPrev
						}
					})
					curWin := a.app.CurrentWindow()
					pPrev := curWin.RenderPane
					curWin.RenderPane = cp
					cards.BuildDockedTodoCardForPane(a.app, a.host.Cards, cp, func() *state.SessionView {
						return dock.SessionMemo.Get().SV
					}, func() float32 {
						return max(cp.EnsureStageH().Get(), paneH.Get(), cp.PaneRect.H)
					}, dock.EnvOpenMemo.Get)
					curWin.RenderPane = pPrev
				})
			})
		})
	})
	viewport.BuildFloatingApprovalOverlay(a.floatingApprovalOverlaySpec(cp, dock.CurDockWMemo.Get, readRed))
}

const (
	autoPageMinTriggerPx        float32 = 220
	autoPageAheadViews          float32 = 2 // 离边界还有两屏就载入，新内容在屏幕外搭好
	autoPageLoadingPillDuration         = 360 * time.Millisecond
	autoPageJumpSuppressWindow          = 64 * time.Millisecond
	autoPageSettleCooldown              = 48 * time.Millisecond
)

func autoPageThreshold(viewH, maxY float32) float32 {
	if maxY <= 1 {
		return 0
	}
	return min(max(autoPageMinTriggerPx, viewH*autoPageAheadViews), maxY*0.35)
}

// transcriptAutoPager 负责滚顶/滚底接近边界时按页自动无缝续载历史对话，
// 通过单页落地栅栏防止连续雪崩展开，并在向前翻页时短时驱动顶部居中加载胶囊。
type transcriptAutoPager struct {
	c               *ui.Context
	vp              *statetranscript.TranscriptViewport
	listEl          *ui.ListElement[statetranscript.TranscriptItem, string]
	bumpWindow      func()
	loadingEarlier  *ui.Signal[bool]
	hideTimerCancel func()
	pendingStart    int
	pendingEnd      int
	suppressUntil   time.Time
}

func newTranscriptAutoPager(
	c *ui.Context,
	vp *statetranscript.TranscriptViewport,
	listEl *ui.ListElement[statetranscript.TranscriptItem, string],
	bumpWindow func(),
) *transcriptAutoPager {
	p := &transcriptAutoPager{
		c:              c,
		vp:             vp,
		listEl:         listEl,
		bumpWindow:     bumpWindow,
		loadingEarlier: ui.NewSignal(false),
		pendingStart:   -1,
		pendingEnd:     -1,
	}
	ui.OnCleanup(p.stopTimer)
	return p
}

func (p *transcriptAutoPager) stopTimer() {
	if p.hideTimerCancel != nil {
		p.hideTimerCancel()
		p.hideTimerCancel = nil
	}
}

func (p *transcriptAutoPager) notePendingJumpIfAny() {
	if p == nil || p.vp == nil || p.c == nil {
		return
	}
	if p.vp.PendingJumpMsgID != 0 || p.vp.PendingAnchorKey != "" || p.vp.PendingScrollToEnd {
		p.suppressUntil = p.c.Now().Add(autoPageJumpSuppressWindow)
	}
}

func (p *transcriptAutoPager) afterFrame(rect ui.Rect, scrollSt *ui.ScrollState, snapMemo *ui.Memo[transcriptSnap]) {
	if p == nil || rect.H <= 0 || ui.Untrack(scrollSt.MaxY) > 1 {
		return
	}
	p.maybeFillShortViewport(ui.Untrack(snapMemo.Get))
}

func (p *transcriptAutoPager) onSnapApplied(sn transcriptSnap) {
	if p == nil {
		return
	}
	landed := false
	if p.pendingStart >= 0 && (sn.startRound <= p.pendingStart || sn.startRound == 0) {
		p.pendingStart = -1
		landed = true
	}
	if p.pendingEnd >= 0 && (sn.endRound >= p.pendingEnd || !sn.hasLater) {
		p.pendingEnd = -1
		landed = true
	}
	if landed && p.c != nil {
		p.suppressUntil = p.c.Now().Add(autoPageSettleCooldown)
	}
}

func (p *transcriptAutoPager) flashLoadingEarlier() {
	p.loadingEarlier.Set(true)
	p.stopTimer()
	if p.c == nil {
		return
	}
	p.hideTimerCancel = p.c.After(autoPageLoadingPillDuration, func() {
		p.hideTimerCancel = nil
		p.loadingEarlier.Set(false)
	})
}

func (p *transcriptAutoPager) canAutoPage() bool {
	if p == nil || p.vp == nil || p.listEl == nil || !p.listEl.Valid() {
		return false
	}
	if p.c != nil && !p.suppressUntil.IsZero() && p.c.Now().Before(p.suppressUntil) {
		return false
	}
	return !p.vp.Returning && !p.vp.PendingScrollToEnd && p.vp.PendingJumpMsgID == 0 &&
		p.vp.PendingAnchorKey == "" && !p.vp.TurnAnchor.PendingScroll && !p.vp.TurnAnchor.Gliding
}

func (p *transcriptAutoPager) loadEarlier(sn transcriptSnap, showPill bool) bool {
	if sn.startRound <= 0 || p.pendingStart >= 0 {
		return false
	}
	step := kit.EarlierStepForWeights(sn.roundWeights, sn.startRound)
	if step <= 0 {
		step = min(sn.startRound, kit.DefaultTranscriptWindowTurns)
	}
	p.pendingStart = max(0, sn.startRound-step)
	p.listEl.HoldPlace()
	p.vp.Window.EarlierWithStep(sn.roundWeights, step)
	p.vp.Returning = false
	if showPill {
		p.flashLoadingEarlier()
	}
	if p.bumpWindow != nil {
		if p.c != nil {
			p.c.Post(p.bumpWindow)
		} else {
			p.bumpWindow()
		}
	}
	return true
}

func (p *transcriptAutoPager) loadLater(sn transcriptSnap) bool {
	if !sn.hasLater || p.pendingEnd >= 0 {
		return false
	}
	step := kit.LaterStepForWeights(sn.roundWeights, sn.endRound)
	if step <= 0 {
		step = min(sn.totalRounds-sn.endRound, kit.DefaultTranscriptWindowTurns)
	}
	p.pendingEnd = min(sn.totalRounds, sn.endRound+step)
	p.listEl.HoldPlace()
	p.vp.Window.LaterWithStep(sn.roundWeights, step)
	p.vp.Returning = false
	if p.bumpWindow != nil {
		if p.c != nil {
			p.c.Post(p.bumpWindow)
		} else {
			p.bumpWindow()
		}
	}
	return true
}

// loadAhead 在读者离开底部、停下来看历史时先把更早的一页载好，继续上翻就不会撞到边界。
// 停在底部时不载：回到底部会收回多余旧轮，两边会来回拉扯。
func (p *transcriptAutoPager) loadAhead(sn transcriptSnap) bool {
	return p.canAutoPage() && p.vp.WindowLeftBottom && !ui.Untrack(p.listEl.AtEnd) && p.loadEarlier(sn, false)
}

func (p *transcriptAutoPager) maybeFillShortViewport(sn transcriptSnap) {
	if !p.canAutoPage() || sn.startRound <= 0 || sn.hasLater || len(sn.listItems) == 0 {
		return
	}
	firstVis, lastVis := p.listEl.Visible()
	if firstVis > 0 || lastVis < len(sn.listItems) {
		return
	}
	p.loadEarlier(sn, false)
}

func (p *transcriptAutoPager) onScrollPosition(curY, prevY, maxY float32, sn transcriptSnap) {
	if !p.canAutoPage() {
		return
	}
	viewH := p.listEl.Bounds().H
	thresh := autoPageThreshold(viewH, maxY)
	if sn.startRound > 0 && curY < prevY-0.5 && curY <= thresh {
		p.loadEarlier(sn, curY <= max(autoPageMinTriggerPx, viewH*0.6))
		return
	}
	if sn.hasLater && curY > prevY+0.5 && maxY-curY <= thresh {
		p.loadLater(sn)
	}
}

func (p *transcriptAutoPager) onWheel(ev ui.ScrollEvent, curY, maxY float32, sn transcriptSnap) {
	if !p.canAutoPage() {
		return
	}
	if ev.DY < 0 && sn.startRound > 0 && (curY <= 2 || maxY <= 1) {
		p.loadEarlier(sn, true)
		return
	}
	if ev.DY > 0 && sn.hasLater && (maxY-curY <= 2 || maxY <= 1) {
		p.loadLater(sn)
	}
}

// buildTranscriptLoadingEarlierPill 在滚顶自动续载历史页时于对话区顶部居中短时浮现轻量提示胶囊，零布局位移。
func (a *view) buildTranscriptLoadingEarlierPill(
	cp *pane.ChatPane,
	loadingEarlier *ui.Signal[bool],
	readRed func() bool,
	pal ui.Reader[theme.Palette],
	readDockW func() float32,
) {
	ui.Row().Key(paneScopedKey(cp, "transcript-loading-earlier-wrap")).Style(
		s.Position(s.Absolute),
		s.Left(0),
		s.Right(func() s.Length { return s.Px(viewport.SafeDockWidth(readDockW)) }),
		s.Top(10),
		s.Justify(s.Center),
		s.ZIndex(30),
	).PassThrough(true).Children(func() {
		ui.Show(loadingEarlier.Get, func() {
			ui.Row().Key(paneScopedKey(cp, "transcript-loading-earlier-pill")).Style(
				s.Align(s.Center),
				s.Gap(theme.Space6),
				s.Padding(theme.Space4, theme.Space10),
				s.BorderWidth(1),
				s.Shadow(s.BoxShadow{Y: 6, Blur: 16, Spread: -4, Color: s.RGBA(0, 0, 0, 0.08)}),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RPill), s.Background(cur.Float), s.BorderColor(cur.LineSoft))
				}),
				theme.MotionAttr(anim.BackToLatestTransition()),
			).IgnoreInput(true).Children(func() {
				anim.DrawStatusSpinner(12, palMuted(pal), ui.Untrack(readRed))
				ui.Text(locales.ChatLoadingEarlier).Style(
					s.FontSize(theme.FontCaption),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			})
		})
	})
}

// chat.go 负责对话主窗格装配、对话舞台与停靠区编排及回到底部控制。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chatrun "plume/internal/app/chat/running"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

const (
	backToLatestThreshold    float32 = 160 // 距底超过 160px 才显回到底部按钮
	transcriptBottomInset    float32 = 60  // 32px 按钮 + 16px 底距 + 12px 呼吸净空，避免压住最末交付行
	timeSeparatorPause               = 30 * time.Minute
	questionNavLimit                 = 15
	bubbleFoldAt                     = 14
	bubbleFoldTo                     = 10
	SelectionDoubleClickWait         = 320 * time.Millisecond
	selectionQuoteGap        float32 = 6
	TranscriptHoldDuration           = 900 * time.Millisecond
)

func (a *view) paneInitialWidth(cp *pane.ChatPane, fallback float32) float32 {
	if cp.StageW > 0 {
		return cp.StageW
	}
	if cp.IsPrimary() && !a.app.Composer.Panes.IsSplit() && a.app.ChatSplit.StageW > 0 {
		return a.app.ChatSplit.StageW
	}
	if cp.PaneRect.W > 0 {
		return cp.PaneRect.W
	}
	return fallback
}

// buildChatPaneFor 为目标 ChatPane 渲染对话主窗格：全生命周期仅挂载 1 个常驻 Composer 实例，
// 欢迎页居中与对话态底部停靠、以及 FloatingApprovalHost/InlineRequestHost 归属均由舞台态派生驱动。
func (a *view) buildChatPaneFor(cp *pane.ChatPane) {
	if cp == nil {
		if cp = a.app.ActivePane(); cp == nil {
			cp = pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
		}
	}
	c, pal := ui.Current(), theme.Reader()
	readMsgs := localeMsgsReader(c)
	isChild := cp.Mode == pane.ModeChild
	isPopout := cp.IsPopout()
	isModalOpen := func() bool {
		if isPopout {
			return a.app.HasPopoutModalOpen(cp.ID)
		}
		return a.host.HasModalBackdropOpen != nil && a.host.HasModalBackdropOpen()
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
		if r.W > 0 && cp.StageW <= 0 && math.Abs(float64(r.W-paneW.Peek())) > 0.5 {
			paneW.Set(r.W)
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
		dockCtx := a.bindChatPaneDock(cp, isChild, isPopout, inChatMemo, paneW, stageSize, pal)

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
			a.buildPersistentComposerHost(cp, isChild || isPopout, centeredMemo, dockCtx.curDockWMemo, stageSize)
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

type stageSessionKey struct {
	sv         *state.SessionView
	sid        string
	sessionKey string
}

func (a *view) buildChatStageContent(
	cp *pane.ChatPane,
	dock chatPaneDockCtx,
	enterOnMount bool,
	paneH *ui.Signal[float32],
	pal ui.Reader[theme.Palette],
) {
	if dock.syncEnvForBuild != nil {
		dock.syncEnvForBuild()
	}
	readRed := a.reducedReader(pal)
	reveal := setupTranscriptReveal(cp, enterOnMount, func() (string, *state.SessionView) {
		sk := dock.sessionMemo.Get()
		return sk.sid, sk.sv
	}, func() []session.Summary { return a.app.Sessions }, readRed)

	ui.Box().Key(paneScopedKey(cp, "transcript-reveal-clip")).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip),
	).Children(func() {
		ui.Box().Key(paneScopedKey(cp, "transcript-reveal-host")).Style(
			s.Width(s.Fill), s.Height(s.Fill),
			reveal.Attr(),
		).Children(func() {
			ui.DynamicOn(dock.sessionMemo.Get, func(sk stageSessionKey) {
				if sk.sv != nil {
					a.buildTranscriptForWithDock(sk.sv, cp, dock.curDockWMemo.Get, true)
				}
			})
		})
	})
	ui.Show(dock.dockShownMemo.Get, func() {
		ui.Row().Key(paneScopedKey(cp, "env-dock-shell")).Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.ZIndex(25),
			s.Width(func() s.Length { return s.Px(dock.curDockWMemo.Get()) }), s.NoShrink(true), s.Align(s.Stretch),
			s.Dynamic(func() s.Attr {
				if dock.dockRevealMemo.Get() < 0.999 {
					return s.Overflow(s.Clip)
				}
				return s.Attr{}
			}),
		).PassThrough(true).Children(func() {
			ui.Show(dock.dockContentShownMemo.Get, func() {
				ui.Column().Key(paneScopedKey(cp, "env-dock-col")).Style(
					s.Width(dock.envState.DockLaneWidth()), s.NoShrink(true), s.Height(s.Fill), s.Padding(12, 14, 12, 0), s.Gap(12),
					ui.LiveOpacity(dock.dockRevealMemo),
					ui.LivePose(func() s.Transform {
						rev := dock.dockRevealMemo.Get()
						if rev >= 0.999 {
							return s.Transform{}
						}
						return s.Transform{X: 8 * (1 - rev)}
					}),
				).PassThrough(true).IgnoreInput(func() bool { return !dock.dockWantMemo.Get() }).Children(func() {
					ui.Show(dock.envDockedShownMemo.Get, func() {
						if dock.syncEnvForBuild != nil {
							dock.syncEnvForBuild()
						}
						if a.host.BuildEnvironmentCard != nil {
							curWin := a.app.CurrentWindow()
							pPrev := curWin.RenderPane
							curWin.RenderPane = cp
							a.host.BuildEnvironmentCard(ui.Untrack(dock.sessionMemo.Get).sv, ui.Untrack(dock.readDockJudgeW))
							curWin.RenderPane = pPrev
						}
					})
					curWin := a.app.CurrentWindow()
					pPrev := curWin.RenderPane
					curWin.RenderPane = cp
					cards.BuildDockedTodoCardForPane(a.app, a.host.Cards, cp, func() *state.SessionView {
						return dock.sessionMemo.Get().sv
					}, func() float32 {
						return max(cp.EnsureStageH().Get(), paneH.Get(), cp.PaneRect.H)
					}, dock.envOpenMemo.Get)
					curWin.RenderPane = pPrev
				})
			})
		})
	})
	a.buildFloatingApprovalOverlay(cp, dock.curDockWMemo.Get)
}
func (a *view) returnToBottom(vp *state.TranscriptViewport, now time.Time, reduced bool) {
	if vp == nil {
		return
	}
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	vp.Slack, vp.HoldUntil, vp.SlackHoldUntil = 0, time.Time{}, time.Time{}
	vp.ClearTurnAnchor()
	if reduced || (vp.ListEl != nil && vp.ListEl.AtEnd()) || scrollSt.MaxY()-scrollSt.Y() <= 1 {
		vp.Returning = false
		if vp.ListEl != nil {
			vp.ListEl.ScrollToEnd()
		}
		return
	}
	vp.Returning, vp.ReturnEndAt, vp.ReturnGoal = true, now.Add(anim.ReturnGlideDuration), scrollSt.MaxY()
	scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: anim.ReturnGlideDuration, Ease: anim.EaseOutCubic})
}
func (a *view) syncReturnToBottom(vp *state.TranscriptViewport, now time.Time) {
	if vp == nil || !vp.Returning {
		return
	}
	scrollSt := kit.EnsureScroll(&vp.ScrollState)
	if !scrollSt.Scrolling() {
		if vp.ListEl != nil && (!now.Before(vp.ReturnEndAt) || vp.ListEl.AtEnd()) {
			vp.ListEl.ScrollToEnd()
		}
		vp.Returning = false
		return
	}
	if maxY := scrollSt.MaxY(); math.Abs(float64(maxY-vp.ReturnGoal)) > 1 {
		if rem := vp.ReturnEndAt.Sub(now); rem > 16*time.Millisecond {
			vp.ReturnGoal = maxY
			scrollSt.ScrollTo(0, math.MaxFloat32, ui.Animation{Duration: rem, Ease: anim.EaseOutCubic})
		}
	}
}

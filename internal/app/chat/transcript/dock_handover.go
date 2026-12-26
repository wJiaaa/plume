// dock_handover.go 实现右侧面板与右侧停靠栏（EnvCard / 计划卡）的单调零碰撞交接几何计算：
// 面板开关滑行期间，保证 curPanelW + effectiveDockW 严格单调变化，杜绝双栏叠加挤压与聊天区 V 字折返。
package transcript

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

const (
	dockHandoverIdle   int8 = 0  // 常规独立弹簧态（面板未参与互斥交接）
	dockHandoverReveal int8 = 1  // 关面板揭示右侧停靠栏：前段面板退至 laneW 不露面，后段顺位原位显影
	dockHandoverYield  int8 = -1 // 开面板让位右侧停靠栏：前段原位轻盈淡出，面板过 laneW 后彻底卸载
)

type effectiveDockLayout struct {
	width        float32 // 停靠栏相对 stage 实际额外占用的横向宽度
	reveal       float32 // 纯 GPU 内容显影进度 [0, 1]（驱动 Opacity 与微幅 X 位移）
	shellShown   bool    // 是否需要挂载停靠栏外层占位壳
	contentShown bool    // 是否需要渲染内部 EnvCard / 右侧计划卡内容
}

// computeEffectiveDockLayout 按当前互斥交接模式计算停靠栏额外占位宽与纯 GPU 显影进度。
func computeEffectiveDockLayout(
	mode int8,
	laneW float32,
	dockProg float32,
	dockWant bool,
	ho pane.PanelHandoverState,
) effectiveDockLayout {
	if laneW <= 0 {
		return effectiveDockLayout{}
	}
	if mode == dockHandoverIdle || !ho.Active {
		p := dockProg
		if dockWant && p > 0.995 {
			p = 1
		} else if !dockWant && p < 0.005 {
			p = 0
		}
		w := kit.SplitShellWidth(laneW, p)
		shown := dockWant || w >= 0.5
		return effectiveDockLayout{
			width:        w,
			reveal:       p,
			shellShown:   shown,
			contentShown: shown && p > 0.005,
		}
	}
	// 统一单调公式：常规面板（TargetPanelW >= laneW）时 handoffLaneW == laneW，
	// 窄面板（TargetPanelW < laneW）时随 PanelProgress 线性收敛至 TargetPanelW，
	// 确保任意宽度下 curPanelW + effectiveW == max(curPanelW, handoffLaneW) 严格单调无回弹。
	targetPW := ho.TargetPanelW
	if targetPW <= 0 {
		targetPW = laneW
	}
	handoffLaneW := min(laneW, max(targetPW, laneW*(1-ho.PanelProgress)))
	eff := max(float32(0), handoffLaneW-ho.CurPanelW)
	if eff < 0.5 {
		return effectiveDockLayout{}
	}
	frac := min(float32(1), max(float32(0), eff/laneW))
	if mode == dockHandoverReveal {
		rev := motion.EaseOutStrong(frac)
		return effectiveDockLayout{
			width:        eff,
			reveal:       rev,
			shellShown:   true,
			contentShown: rev > 0.005,
		}
	}
	// mode == dockHandoverYield（开面板让位）：在面板滑过前 65% of laneW 时轻盈淡尽，
	// 随后内容立即卸载以让底部计划卡无双影接力，仅保留空占位宽维持聊天区宽度平稳至面板越过 laneW。
	u := min(float32(1), max(float32(0), (frac-0.35)/0.65))
	rev := u * u
	return effectiveDockLayout{
		width:        eff,
		reveal:       rev,
		shellShown:   true,
		contentShown: rev > 0.005,
	}
}

// bindDockHandoverController 协调右侧停靠栏独立弹簧与主窗口右侧面板的互斥交接状态机。
func bindDockHandoverController(
	initInChat bool,
	initSID string,
	readInChat func() bool,
	readSID func() string,
	ownsEnvMemo, canDockMemo, dockWantMemo *ui.Memo[bool],
	panelHandoverSig *ui.Signal[pane.PanelHandoverState],
	envState *envview.State,
	readRed func() bool,
	dockAnim ui.Animation,
) *ui.Memo[effectiveDockLayout] {
	dockProgress := ui.NewAnimated(boolFloat(ui.Untrack(dockWantMemo.Get)), dockAnim)
	handoverModeSig := ui.NewSignal(dockHandoverIdle)
	type dockWatchKey struct {
		inChat bool
		sid    string
		want   bool
	}
	lastInChat := initInChat
	lastDockSID := initSID
	firstDockWatch := true
	ui.Watch(func() dockWatchKey {
		return dockWatchKey{inChat: readInChat(), sid: readSID(), want: dockWantMemo.Get()}
	}, func(cur, prev dockWatchKey) {
		if firstDockWatch {
			firstDockWatch = false
			return
		}
		switched := cur.sid != lastDockSID || cur.inChat != lastInChat
		lastInChat, lastDockSID = cur.inChat, cur.sid
		reduced := ui.Untrack(readRed)
		owns := ui.Untrack(ownsEnvMemo.Get)
		ho := pane.PanelHandoverState{}
		if panelHandoverSig != nil {
			ho = panelHandoverSig.Peek()
		}
		if !switched && !reduced && owns && ho.Active {
			if cur.want && !prev.want && !ho.PanelOpen && ho.CurPanelW > 0.5 {
				handoverModeSig.Set(dockHandoverReveal)
				dockProgress.Jump(1)
				return
			}
			if !cur.want && prev.want && ho.PanelOpen && (dockProgress.Peek() > 0.005 || handoverModeSig.Peek() != dockHandoverIdle) {
				handoverModeSig.Set(dockHandoverYield)
				return
			}
		}
		handoverModeSig.Set(dockHandoverIdle)
		instant := switched || reduced || !owns || (envState != nil && !ui.Untrack(canDockMemo.Get) && envState.OverlayOpen)
		theme.JumpOrAnimate(dockProgress, boolFloat(cur.want), dockAnim, instant)
	})
	firstHandoverSettle := true
	ui.Watch(func() pane.PanelHandoverState {
		if panelHandoverSig == nil {
			return pane.PanelHandoverState{}
		}
		return panelHandoverSig.Get()
	}, func(ho, _ pane.PanelHandoverState) {
		if firstHandoverSettle {
			firstHandoverSettle = false
			return
		}
		mode := handoverModeSig.Peek()
		if mode == dockHandoverIdle {
			return
		}
		if !ho.Active || ui.Untrack(readRed) {
			handoverModeSig.Set(dockHandoverIdle)
			dockProgress.Jump(boolFloat(ui.Untrack(dockWantMemo.Get)))
			return
		}
		if mode == dockHandoverReveal && !ho.PanelOpen && ho.CurPanelW <= 0.5 && ho.PanelProgress <= 0.001 {
			dockProgress.Jump(1)
			handoverModeSig.Set(dockHandoverIdle)
			return
		}
		if mode == dockHandoverYield && ho.PanelOpen {
			laneW := float32(0)
			if envState != nil {
				laneW = envState.DockLaneWidth()
			}
			eff := computeEffectiveDockLayout(mode, laneW, dockProgress.Peek(), false, ho)
			if !eff.shellShown || ho.PanelProgress >= 0.999 {
				dockProgress.Jump(0)
				handoverModeSig.Set(dockHandoverIdle)
			}
		}
	})
	return ui.NewMemo(func() effectiveDockLayout {
		if !ownsEnvMemo.Get() || envState == nil {
			return effectiveDockLayout{}
		}
		ho := pane.PanelHandoverState{}
		if panelHandoverSig != nil {
			ho = panelHandoverSig.Get()
		}
		return computeEffectiveDockLayout(
			handoverModeSig.Get(),
			envState.DockLaneWidth(),
			dockProgress.Get(),
			dockWantMemo.Get(),
			ho,
		)
	})
}

type chatPaneDockCtx struct {
	envState             *envview.State
	sessionMemo          *ui.Memo[stageSessionKey]
	readDockJudgeW       func() float32
	envOpenMemo          *ui.Memo[bool]
	curDockWMemo         *ui.Memo[float32]
	dockShownMemo        *ui.Memo[bool]
	dockContentShownMemo *ui.Memo[bool]
	dockRevealMemo       *ui.Memo[float32]
	envDockedShownMemo   *ui.Memo[bool]
	dockWantMemo         *ui.Memo[bool]
}

// bindChatPaneDock 在窗格主容器层绑定会话停靠栏交接与主对话列宽派生，
// 使常驻输入框、对话流与右侧停靠栏在任意模式切换首帧即对齐同一宽度事实源。
func (a *view) bindChatPaneDock(
	cp *pane.ChatPane,
	isChild, isPopout bool,
	inChatMemo *ui.Memo[bool],
	paneW *ui.Signal[float32],
	stageSize ui.Reader[ui.Size],
	pal ui.Reader[theme.Palette],
) chatPaneDockCtx {
	c := ui.Current()
	readRed := a.reducedReader(pal)
	stageWSig := cp.EnsureStageW()
	epochSig := cp.EnsureSessionEpoch()
	_, _ = cp.EnsureComposerDockH(), cp.EnsureApprovalFloatH()

	sessionMemo := ui.NewMemo(func() stageSessionKey {
		_, _ = a.app.WatchStageNav(), a.app.WatchViewsRev()
		sv := a.app.ViewForPane(cp)
		sid := paneSessionID(cp, sv)
		if sig := a.app.ViewSignal(sid, sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchRunning()
		}
		sk := ""
		if sv != nil {
			sk = sv.UiKey()
		}
		return stageSessionKey{sv: sv, sid: sid, sessionKey: sk}
	})
	initSess := ui.Untrack(sessionMemo.Get)
	lastStageSID := initSess.sid
	lastSeenEpoch := epochSig.Peek()
	firstSessWatch := true
	ui.Watch(sessionMemo.Get, func(cur, _ stageSessionKey) {
		if firstSessWatch {
			firstSessWatch = false
			return
		}
		if cur.sid != lastStageSID {
			lastStageSID = cur.sid
			if ui.Untrack(inChatMemo.Get) && epochSig.Peek() == lastSeenEpoch {
				cp.BumpSessionEpoch()
			}
			lastSeenEpoch = epochSig.Peek()
		}
	})
	readRawW := func() float32 {
		_ = a.app.WatchStageNav()
		_ = a.app.WatchPanelGeomRev()
		_ = a.app.PanelSignals().WatchFrame()
		_ = stageWSig.Get()
		pw := paneW.Get()
		if cp.StageW > 0 {
			return cp.StageW
		}
		useSplitStageW := cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()
		if useSplitStageW && a.app.ChatSplit.StageW > 0 {
			return a.app.ChatSplit.StageW
		}
		if pw > 0 {
			return pw
		}
		return a.paneInitialWidth(cp, 0)
	}
	envState := a.app.EnvCardStateFor(cp)
	panePlan := a.app.PlanCardStateFor(cp)
	panelHandoverSig := cp.EnsurePanelHandover()
	readDockJudgeW := func() float32 {
		if !isChild && !isPopout && !a.app.Composer.Panes.IsSplit() && panelHandoverSig != nil {
			if ho := panelHandoverSig.Get(); ho.Active && ho.TargetStageW > 0 {
				return ho.TargetStageW
			}
		}
		return readRawW()
	}
	paneOwnsEnvMemo := ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		_ = a.app.PanelSignals().WatchFrame()
		ap := a.app.ActivePane()
		return !isChild && envState != nil && (isPopout || !a.app.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
	})
	ownsEnvMemo := ui.NewMemo(func() bool {
		return inChatMemo.Get() && paneOwnsEnvMemo.Get()
	})
	canDockMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && envState.CanDockWidth(readDockJudgeW()) })
	type widthSyncKey struct {
		owns bool
		w    float32
	}
	firstWidthSync := true
	ui.Watch(func() widthSyncKey {
		return widthSyncKey{owns: ownsEnvMemo.Get(), w: readDockJudgeW()}
	}, func(cur, _ widthSyncKey) {
		if cur.owns {
			if firstWidthSync {
				if _, changed := envState.SyncStageWidthQuiet(cur.w); changed {
					if curCtx := ui.Current(); curCtx != nil {
						curCtx.Post(envState.Touch)
					}
				}
			} else {
				envState.SyncStageWidth(cur.w)
			}
		}
		firstWidthSync = false
	})
	a.app.AgentRuntime.Workflow.EnsureInit()
	envOpenMemo := ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		return canDockMemo.Get() && a.app.Prefs.EnvironmentCardPrefs().Open
	})
	planDockWantMemo := ui.NewMemo(func() bool {
		_, _, _ = a.app.WatchStageNav(), a.app.WatchApprovalsRev(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
		if envState != nil {
			_ = envState.Version()
		}
		sk := sessionMemo.Get()
		if sig := a.app.ViewSignal(sk.sid, sk.sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchTodo()
		}
		planKey := sk.sid
		if planKey == "" {
			planKey = sk.sessionKey
		}
		_ = a.app.AgentRuntime.Workflow.Plans.SessionSignal(planKey).Get()
		return canDockMemo.Get() && sk.sv != nil && cards.HasRightDockedPlan(a.app, sk.sv, "")
	})
	dockWantMemo := ui.NewMemo(func() bool {
		return envOpenMemo.Get() || planDockWantMemo.Get()
	})
	dockAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.04}}
	dockLayoutMemo := bindDockHandoverController(
		ui.Untrack(inChatMemo.Get),
		initSess.sid,
		inChatMemo.Get,
		func() string { return sessionMemo.Get().sid },
		ownsEnvMemo, canDockMemo, dockWantMemo,
		panelHandoverSig, envState, readRed, dockAnim,
	)
	curDockWMemo := ui.NewMemo(func() float32 { return dockLayoutMemo.Get().width })
	dockShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && dockLayoutMemo.Get().shellShown })
	dockContentShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && dockLayoutMemo.Get().contentShown })
	dockRevealMemo := ui.NewMemo(func() float32 { return dockLayoutMemo.Get().reveal })
	envDockedShownMemo := ui.NewMemo(func() bool {
		return ownsEnvMemo.Get() && (envOpenMemo.Get() || (!planDockWantMemo.Get() && dockContentShownMemo.Get()))
	})
	planDockedShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && planDockWantMemo.Get() })

	var panePlanDockGen uint64
	if panePlan != nil {
		// 按窗格独占绑定本窗格 planDockedShownMemo，确保双分屏一侧右停靠计划卡绝不屏蔽另一侧底部计划卡。
		panePlan.InitRightPlanDocked(ui.Untrack(planDockedShownMemo.Get))
		panePlanDockGen = panePlan.BindRightPlanDocked(planDockedShownMemo.Get)
	}

	canReleaseWindowEnv := func() bool {
		if isPopout || !a.app.Composer.Panes.IsSplit() {
			return true
		}
		ap := a.app.ActivePane()
		return ap == nil || ap.ID == cp.ID
	}
	boundEnvDock := false
	// 因为外层 ui.Watch 在同轮响应式刷新中晚于内层 ui.DynamicOn/ui.Show 执行，
	// 窗格获得窗口环境归属时直接将 envDockedShownMemo / planDockedShownMemo 绑定为实时真源，
	// 使 BuildEnvironmentCard 在欢迎页切入对话或重开环境卡的首帧即零延迟读到最新停靠态。
	if envState != nil && ui.Untrack(paneOwnsEnvMemo.Get) {
		if ui.Untrack(ownsEnvMemo.Get) && initSess.sid != "" {
			envState.ResetForSession(initSess.sid, a.paneCWD(cp, initSess.sv))
		}
		envState.DockedActive = ui.Untrack(envDockedShownMemo.Get)
		envState.BindDockedActive(envDockedShownMemo.Get)
		envState.InitRightPlanDocked(ui.Untrack(planDockedShownMemo.Get))
		envState.BindRightPlanDocked(planDockedShownMemo.Get)
		boundEnvDock = true
	}
	firstOwnsWatch := true
	ui.Watch(func() [2]bool {
		return [2]bool{paneOwnsEnvMemo.Get(), ownsEnvMemo.Get()}
	}, func(cur, prev [2]bool) {
		if firstOwnsWatch {
			firstOwnsWatch = false
			return
		}
		if envState == nil {
			return
		}
		paneOwns, owns := cur[0], cur[1]
		prevPaneOwns, prevOwns := prev[0], prev[1]
		if paneOwns && !prevPaneOwns {
			envState.BindDockedActive(envDockedShownMemo.Get)
			envState.BindRightPlanDocked(planDockedShownMemo.Get)
			if panePlan != nil {
				envState.SetComposerPlanAlive(panePlan.PeekComposerPlanAlive())
				envState.SetRightPlanAlive(panePlan.PeekRightPlanAlive())
			}
			boundEnvDock = true
		}
		if owns && (!prevOwns || !prevPaneOwns) {
			sk := sessionMemo.Peek()
			if sk.sid != "" {
				envState.ResetForSession(sk.sid, a.paneCWD(cp, sk.sv))
			}
			envState.DockedActive = ui.Untrack(envDockedShownMemo.Get)
			envState.SetRightPlanDocked(ui.Untrack(planDockedShownMemo.Get))
			return
		}
		if !paneOwns && prevPaneOwns && boundEnvDock {
			boundEnvDock = false
			if canReleaseWindowEnv() {
				envState.DockedActive = false
				envState.BindDockedActive(nil)
				envState.BindRightPlanDocked(nil)
				envState.SetRightPlanDocked(false)
				envState.SetComposerPlanAlive(false)
				envState.SetRightPlanAlive(false)
			}
			return
		}
		if paneOwns && !owns && prevOwns {
			envState.DockedActive = false
			envState.SetRightPlanDocked(false)
		}
	})
	ui.OnCleanup(func() {
		if panePlan != nil {
			panePlan.UnbindRightPlanDocked(panePlanDockGen)
		}
		if envState != nil && boundEnvDock && canReleaseWindowEnv() {
			envState.BindDockedActive(nil)
			envState.BindRightPlanDocked(nil)
		}
	})

	type dockFlagKey struct {
		sid   string
		shown bool
	}
	// 挂载期已对齐初值，跳过 ui.Watch 首帧同步回调避免重复写入。
	firstDockedWatch := true
	ui.Watch(func() dockFlagKey {
		return dockFlagKey{sid: sessionMemo.Get().sid, shown: envDockedShownMemo.Get()}
	}, func(cur, _ dockFlagKey) {
		if firstDockedWatch {
			firstDockedWatch = false
			return
		}
		if envState != nil && ui.Untrack(ownsEnvMemo.Get) {
			if cur.sid != "" {
				envState.ResetForSession(cur.sid, a.paneCWD(cp, sessionMemo.Peek().sv))
			}
			envState.DockedActive = cur.shown
		}
	})
	firstRightPlanWatch := true
	ui.Watch(func() dockFlagKey {
		return dockFlagKey{sid: sessionMemo.Get().sid, shown: planDockedShownMemo.Get()}
	}, func(cur, _ dockFlagKey) {
		if firstRightPlanWatch {
			firstRightPlanWatch = false
			return
		}
		if panePlan != nil {
			panePlan.SetRightPlanDocked(cur.shown)
		}
		if envState != nil && ui.Untrack(ownsEnvMemo.Get) {
			if cur.sid != "" {
				envState.ResetForSession(cur.sid, a.paneCWD(cp, sessionMemo.Peek().sv))
			}
			// 同步推送响应式信号（非 Post 延后 1 帧），杜绝底部与右侧计划卡同帧双影。
			envState.SetRightPlanDocked(cur.shown)
		}
	})

	mainColTargetMemo := ui.NewMemo(func() float32 {
		rawW := readRawW()
		if rawW <= 0 {
			rawW = stageSize.Get().Width
		}
		if rawW <= 0 {
			return 0
		}
		return max(float32(0), rawW-curDockWMemo.Get())
	})
	initMainW := ui.Untrack(mainColTargetMemo.Get)
	if cp.MainColWidthSig == nil && initMainW > 0 {
		cp.MainColWidthSig = ui.NewSignal(initMainW)
	} else {
		cp.EnsureMainColWidth()
	}
	firstMainColWatch := true
	ui.Watch(mainColTargetMemo.Get, func(w, _ float32) {
		if firstMainColWatch {
			firstMainColWatch = false
			if w > 0 && math.Abs(float64(w-cp.EnsureMainColWidth().Peek())) > 0.5 {
				c.Post(func() {
					if next := ui.Untrack(mainColTargetMemo.Get); next > 0 {
						cp.SetMainColWidth(next)
					}
				})
			}
			return
		}
		if w > 0 {
			cp.SetMainColWidth(w)
		}
	})

	return chatPaneDockCtx{
		envState:             envState,
		sessionMemo:          sessionMemo,
		readDockJudgeW:       readDockJudgeW,
		envOpenMemo:          envOpenMemo,
		curDockWMemo:         curDockWMemo,
		dockShownMemo:        dockShownMemo,
		dockContentShownMemo: dockContentShownMemo,
		dockRevealMemo:       dockRevealMemo,
		envDockedShownMemo:   envDockedShownMemo,
		dockWantMemo:         dockWantMemo,
	}
}

func (a *view) buildTranscriptFloatEnvCard(view *state.SessionView, cp *pane.ChatPane, floatingComposer bool, dockHSig, listW *ui.Signal[float32]) {
	envState := a.app.EnvCardStateFor(cp)
	ui.Box().Key(paneScopedKey(cp, "transcript-float-cards")).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
		floatingDockBottom(floatingComposer, dockHSig, 0, 0), s.ZIndex(25),
	).PassThrough(true).Children(func() {
		ui.DynamicOn(func() [3]bool {
			_ = a.app.WatchStageNav()
			if envState != nil {
				_ = envState.Version()
			}
			ap := a.app.ActivePane()
			owns := envState != nil && (cp.IsPopout() || !a.app.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
			return [3]bool{owns, owns && envState.IsDockedActive(), owns && envState.OverlayOpen}
		}, func(st [3]bool) {
			if st[1] {
				return
			}
			curWin := a.app.CurrentWindow()
			prev := curWin.RenderPane
			curWin.RenderPane = cp
			if st[0] && a.host.BuildEnvironmentCard != nil {
				w := a.paneInitialWidth(cp, 0)
				if w <= 0 {
					w = listW.Peek()
				}
				a.host.BuildEnvironmentCard(view, w)
			}
			curWin.RenderPane = prev
		})
	})
}

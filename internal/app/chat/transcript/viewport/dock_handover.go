// dock_handover.go 实现右侧面板与右侧停靠栏（EnvCard / 计划卡）的单调零碰撞交接几何计算与窗格列宽同步。
package viewport

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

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

// StageSessionKey 汇总对话舞台当前挂载会话的视图指针、会话 ID 与稳定渲染键。
type StageSessionKey struct {
	SV         *state.SessionView
	SID        string
	SessionKey string
}

// EffectiveDockLayout 描述右侧停靠栏在当前交接帧的占位宽与纯 GPU 显影状态。
type EffectiveDockLayout struct {
	Width        float32
	Reveal       float32
	ShellShown   bool
	ContentShown bool
}

// ComputeEffectiveDockLayout 按当前互斥交接模式计算停靠栏额外占位宽与纯 GPU 显影进度。
func ComputeEffectiveDockLayout(
	mode int8,
	laneW float32,
	dockProg float32,
	dockWant bool,
	ho pane.PanelHandoverState,
) EffectiveDockLayout {
	if laneW <= 0 {
		return EffectiveDockLayout{}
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
		return EffectiveDockLayout{
			Width:        w,
			Reveal:       p,
			ShellShown:   shown,
			ContentShown: shown && p > 0.005,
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
		return EffectiveDockLayout{}
	}
	frac := min(float32(1), max(float32(0), eff/laneW))
	if mode == dockHandoverReveal {
		rev := motion.EaseOutStrong(frac)
		return EffectiveDockLayout{
			Width:        eff,
			Reveal:       rev,
			ShellShown:   true,
			ContentShown: rev > 0.005,
		}
	}
	// mode == dockHandoverYield（开面板让位）：在面板滑过前 65% of laneW 时轻盈淡尽，
	// 随后内容立即卸载以让底部计划卡无双影接力，仅保留空占位宽维持聊天区宽度平稳至面板越过 laneW。
	u := min(float32(1), max(float32(0), (frac-0.35)/0.65))
	rev := u * u
	return EffectiveDockLayout{
		Width:        eff,
		Reveal:       rev,
		ShellShown:   true,
		ContentShown: rev > 0.005,
	}
}

type dockWatchKey struct {
	inChat bool
	sid    string
	want   bool
}

func applyDockWantTransition(
	cur, prev dockWatchKey,
	switched bool,
	ownsEnvMemo, canDockMemo *ui.Memo[bool],
	panelHandoverSig *ui.Signal[pane.PanelHandoverState],
	envState *envview.State,
	readRed func() bool,
	dockAnim ui.Animation,
	dockProgress *ui.Animated,
	handoverModeSig *ui.Signal[int8],
) {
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
}

func settleDockHandover(
	ho pane.PanelHandoverState,
	dockWantMemo *ui.Memo[bool],
	envState *envview.State,
	readRed func() bool,
	dockProgress *ui.Animated,
	handoverModeSig *ui.Signal[int8],
) {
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
		eff := ComputeEffectiveDockLayout(mode, laneW, dockProgress.Peek(), false, ho)
		if !eff.ShellShown || ho.PanelProgress >= 0.999 {
			dockProgress.Jump(0)
			handoverModeSig.Set(dockHandoverIdle)
		}
	}
}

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
) *ui.Memo[EffectiveDockLayout] {
	dockProgress := ui.NewAnimated(boolFloat(ui.Untrack(dockWantMemo.Get)), dockAnim)
	handoverModeSig := ui.NewSignal(dockHandoverIdle)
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
		lastInChat = cur.inChat
		lastDockSID = cur.sid
		applyDockWantTransition(cur, prev, switched, ownsEnvMemo, canDockMemo, panelHandoverSig, envState, readRed, dockAnim, dockProgress, handoverModeSig)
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
		settleDockHandover(ho, dockWantMemo, envState, readRed, dockProgress, handoverModeSig)
	})
	return ui.NewMemo(func() EffectiveDockLayout {
		if !ownsEnvMemo.Get() || envState == nil {
			return EffectiveDockLayout{}
		}
		ho := pane.PanelHandoverState{}
		if panelHandoverSig != nil {
			ho = panelHandoverSig.Get()
		}
		return ComputeEffectiveDockLayout(
			handoverModeSig.Get(),
			envState.DockLaneWidth(),
			dockProgress.Get(),
			dockWantMemo.Get(),
			ho,
		)
	})
}

// ChatPaneDockCtx 暴露窗格级停靠栏交接派生信号与当前会话摘要，供舞台与输入框共用同一宽度真源。
type ChatPaneDockCtx struct {
	EnvState             *envview.State
	SessionMemo          *ui.Memo[StageSessionKey]
	ReadDockJudgeW       func() float32
	EnvOpenMemo          *ui.Memo[bool]
	CurDockWMemo         *ui.Memo[float32]
	DockShownMemo        *ui.Memo[bool]
	DockContentShownMemo *ui.Memo[bool]
	DockRevealMemo       *ui.Memo[float32]
	EnvDockedShownMemo   *ui.Memo[bool]
	DockWantMemo         *ui.Memo[bool]
}

// ChatPaneDockSpec 描述窗格停靠栏交接绑定所需的应用状态、尺寸信号与业务域窄回调。
type ChatPaneDockSpec struct {
	App                *state.App
	Pane               *pane.ChatPane
	IsChild            bool
	IsPopout           bool
	InChatMemo         *ui.Memo[bool]
	PaneW              *ui.Signal[float32]
	StageSize          ui.Reader[ui.Size]
	Reduced            func() bool
	PaneInitialWidth   func(*pane.ChatPane, float32) float32
	PaneCWD            func(*pane.ChatPane, *state.SessionView) string
	HasRightDockedPlan func(*state.SessionView) bool
}

func bindStageSessionMemo(app *state.App, cp *pane.ChatPane, inChatMemo *ui.Memo[bool]) (*ui.Memo[StageSessionKey], StageSessionKey) {
	epochSig := cp.EnsureSessionEpoch()
	sessionMemo := ui.NewMemo(func() StageSessionKey {
		_, _ = app.WatchStageNav(), app.WatchViewsRev()
		sv := app.ViewForPane(cp)
		sid := paneSessionID(cp, sv)
		if sig := app.ViewSignal(sid, sv); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchRunning()
		}
		sk := ""
		if sv != nil {
			sk = sv.UiKey()
		}
		return StageSessionKey{SV: sv, SID: sid, SessionKey: sk}
	})
	initSess := ui.Untrack(sessionMemo.Get)
	lastStageSID := initSess.SID
	lastSeenEpoch := epochSig.Peek()
	firstSessWatch := true
	ui.Watch(sessionMemo.Get, func(cur, _ StageSessionKey) {
		if firstSessWatch {
			firstSessWatch = false
			return
		}
		if cur.SID != lastStageSID {
			lastStageSID = cur.SID
			if ui.Untrack(inChatMemo.Get) && epochSig.Peek() == lastSeenEpoch {
				cp.BumpSessionEpoch()
			}
			lastSeenEpoch = epochSig.Peek()
		}
	})
	return sessionMemo, initSess
}

func bindDockWidthAndOwnership(
	spec ChatPaneDockSpec,
	envState *envview.State,
	panelHandoverSig *ui.Signal[pane.PanelHandoverState],
) (readRawW, readDockJudgeW func() float32, paneOwnsEnvMemo, ownsEnvMemo, canDockMemo *ui.Memo[bool]) {
	app := spec.App
	cp := spec.Pane
	stageWSig := cp.EnsureStageW()
	readRawW = func() float32 {
		_ = app.WatchStageNav()
		_ = app.WatchPanelGeomRev()
		_ = app.PanelSignals().WatchFrame()
		_ = stageWSig.Get()
		pw := spec.PaneW.Get()
		if cp.StageW > 0 {
			return cp.StageW
		}
		useSplitStageW := cp.IsPrimary() && !app.Composer.Panes.IsSplit()
		if useSplitStageW && app.ChatSplit.StageW() > 0 {
			return app.ChatSplit.StageW()
		}
		if pw > 0 {
			return pw
		}
		return spec.PaneInitialWidth(cp, 0)
	}
	readDockJudgeW = func() float32 {
		if !spec.IsChild && !spec.IsPopout && !app.Composer.Panes.IsSplit() && panelHandoverSig != nil {
			if ho := panelHandoverSig.Get(); ho.Active && ho.TargetStageW > 0 {
				return ho.TargetStageW
			}
		}
		return readRawW()
	}
	paneOwnsEnvMemo = ui.NewMemo(func() bool {
		_ = app.WatchStageNav()
		_ = app.PanelSignals().WatchFrame()
		ap := app.ActivePane()
		return !spec.IsChild && envState != nil && (spec.IsPopout || !app.Composer.Panes.IsSplit() || ap == nil || ap.ID == cp.ID)
	})
	ownsEnvMemo = ui.NewMemo(func() bool {
		return spec.InChatMemo.Get() && paneOwnsEnvMemo.Get()
	})
	canDockMemo = ui.NewMemo(func() bool {
		return ownsEnvMemo.Get() && envState.CanDockWidth(readDockJudgeW())
	})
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
					ui.Current().Post(envState.Touch)
				}
			} else {
				envState.SyncStageWidth(cur.w)
			}
		}
		firstWidthSync = false
	})
	return readRawW, readDockJudgeW, paneOwnsEnvMemo, ownsEnvMemo, canDockMemo
}

func applyEnvDockOwnershipTransition(
	spec ChatPaneDockSpec,
	envState *envview.State,
	panePlan *pane.PlanCardState,
	sessionMemo *ui.Memo[StageSessionKey],
	envDockedShownMemo, planDockedShownMemo *ui.Memo[bool],
	canReleaseWindowEnv func() bool,
	boundEnvDock *bool,
	cur, prev [2]bool,
) {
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
		*boundEnvDock = true
	}
	if owns && (!prevOwns || !prevPaneOwns) {
		sk := sessionMemo.Peek()
		if sk.SID != "" {
			envState.ResetForSession(sk.SID, spec.PaneCWD(spec.Pane, sk.SV))
		}
		envState.SetDockedActive(ui.Untrack(envDockedShownMemo.Get))
		envState.SetRightPlanDocked(ui.Untrack(planDockedShownMemo.Get))
		return
	}
	if !paneOwns && prevPaneOwns && *boundEnvDock {
		*boundEnvDock = false
		if canReleaseWindowEnv() {
			envState.BindDockedActive(nil)
			envState.SetDockedActive(false)
			envState.BindRightPlanDocked(nil)
			envState.SetRightPlanDocked(false)
			envState.SetComposerPlanAlive(false)
			envState.SetRightPlanAlive(false)
		}
		return
	}
	if paneOwns && !owns && prevOwns {
		envState.SetDockedActive(false)
		envState.SetRightPlanDocked(false)
	}
}

func bindEnvDockOwnershipSync(
	spec ChatPaneDockSpec,
	envState *envview.State,
	panePlan *pane.PlanCardState,
	sessionMemo *ui.Memo[StageSessionKey],
	initSess StageSessionKey,
	paneOwnsEnvMemo, ownsEnvMemo, envDockedShownMemo, planDockedShownMemo *ui.Memo[bool],
) {
	app := spec.App
	cp := spec.Pane
	var panePlanDockGen uint64
	if panePlan != nil {
		// 按窗格独占绑定本窗格 planDockedShownMemo，确保双分屏一侧右停靠计划卡绝不屏蔽另一侧底部计划卡。
		panePlan.InitRightPlanDocked(ui.Untrack(planDockedShownMemo.Get))
		panePlanDockGen = panePlan.BindRightPlanDocked(planDockedShownMemo.Get)
	}
	canReleaseWindowEnv := func() bool {
		if spec.IsPopout || !app.Composer.Panes.IsSplit() {
			return true
		}
		ap := app.ActivePane()
		return ap == nil || ap.ID == cp.ID
	}
	boundEnvDock := false
	// 因为外层 ui.Watch 在同轮响应式刷新中晚于内层 ui.DynamicOn/ui.Show 执行，
	// 窗格获得窗口环境归属时直接将 envDockedShownMemo / planDockedShownMemo 绑定为实时真源，
	// 使 BuildEnvironmentCard 在欢迎页切入对话或重开环境卡的首帧即零延迟读到最新停靠态。
	if envState != nil && ui.Untrack(paneOwnsEnvMemo.Get) {
		if ui.Untrack(ownsEnvMemo.Get) && initSess.SID != "" {
			envState.ResetForSession(initSess.SID, spec.PaneCWD(cp, initSess.SV))
		}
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
		applyEnvDockOwnershipTransition(spec, envState, panePlan, sessionMemo, envDockedShownMemo, planDockedShownMemo, canReleaseWindowEnv, &boundEnvDock, cur, prev)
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
}

func bindDockFlagSync(
	spec ChatPaneDockSpec,
	envState *envview.State,
	panePlan *pane.PlanCardState,
	sessionMemo *ui.Memo[StageSessionKey],
	ownsEnvMemo, envDockedShownMemo, planDockedShownMemo *ui.Memo[bool],
) {
	type dockFlagKey struct {
		sid   string
		shown bool
	}
	cp := spec.Pane
	// 挂载期已对齐初值，跳过 ui.Watch 首帧同步回调避免重复写入。
	firstDockedWatch := true
	ui.Watch(func() dockFlagKey {
		return dockFlagKey{sid: sessionMemo.Get().SID, shown: envDockedShownMemo.Get()}
	}, func(cur, _ dockFlagKey) {
		if firstDockedWatch {
			firstDockedWatch = false
			return
		}
		if envState != nil && ui.Untrack(ownsEnvMemo.Get) {
			if cur.sid != "" {
				envState.ResetForSession(cur.sid, spec.PaneCWD(cp, sessionMemo.Peek().SV))
			}
			envState.SetDockedActive(cur.shown)
		}
	})
	firstRightPlanWatch := true
	ui.Watch(func() dockFlagKey {
		return dockFlagKey{sid: sessionMemo.Get().SID, shown: planDockedShownMemo.Get()}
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
				envState.ResetForSession(cur.sid, spec.PaneCWD(cp, sessionMemo.Peek().SV))
			}
			// 同步推送响应式信号（非 Post 延后 1 帧），杜绝底部与右侧计划卡同帧双影。
			envState.SetRightPlanDocked(cur.shown)
		}
	})
}

func bindMainColWidthSync(
	c *ui.Context,
	cp *pane.ChatPane,
	readRawW func() float32,
	stageSize ui.Reader[ui.Size],
	curDockWMemo *ui.Memo[float32],
) {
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
}

// BindChatPaneDock 在窗格主容器层绑定会话停靠栏交接与主对话列宽派生，
// 使常驻输入框、对话流与右侧停靠栏在任意模式切换首帧即对齐同一宽度事实源。
func BindChatPaneDock(spec ChatPaneDockSpec) ChatPaneDockCtx {
	c := ui.Current()
	app := spec.App
	cp := spec.Pane
	_, _ = cp.EnsureComposerDockH(), cp.EnsureApprovalFloatH()

	sessionMemo, initSess := bindStageSessionMemo(app, cp, spec.InChatMemo)
	envState := app.EnvCardStateFor(cp)
	panePlan := app.PlanCardStateFor(cp)
	panelHandoverSig := cp.EnsurePanelHandover()
	readRawW, readDockJudgeW, paneOwnsEnvMemo, ownsEnvMemo, canDockMemo := bindDockWidthAndOwnership(spec, envState, panelHandoverSig)

	app.AgentRuntime.Workflow.EnsureInit()
	envOpenMemo := ui.NewMemo(func() bool {
		_ = app.WatchStageNav()
		return canDockMemo.Get() && app.Prefs.EnvironmentCardPrefs().Open
	})
	planDockWantMemo := ui.NewMemo(func() bool {
		_, _, _ = app.WatchStageNav(), app.WatchApprovalsRev(), app.AgentRuntime.Workflow.WatchPlanModeRev()
		if envState != nil {
			_ = envState.Version()
		}
		sk := sessionMemo.Get()
		if sig := app.ViewSignal(sk.SID, sk.SV); sig != nil {
			_, _ = sig.WatchMessages(), sig.WatchTodo()
		}
		planKey := sk.SID
		if planKey == "" {
			planKey = sk.SessionKey
		}
		_ = app.AgentRuntime.Workflow.Plans.SessionSignal(planKey).Get()
		return canDockMemo.Get() && sk.SV != nil && spec.HasRightDockedPlan != nil && spec.HasRightDockedPlan(sk.SV)
	})
	dockWantMemo := ui.NewMemo(func() bool {
		return envOpenMemo.Get() || planDockWantMemo.Get()
	})
	dockAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.04}}
	dockLayoutMemo := bindDockHandoverController(
		ui.Untrack(spec.InChatMemo.Get),
		initSess.SID,
		spec.InChatMemo.Get,
		func() string { return sessionMemo.Get().SID },
		ownsEnvMemo, canDockMemo, dockWantMemo,
		panelHandoverSig, envState, spec.Reduced, dockAnim,
	)
	curDockWMemo := ui.NewMemo(func() float32 { return dockLayoutMemo.Get().Width })
	dockShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && dockLayoutMemo.Get().ShellShown })
	dockContentShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && dockLayoutMemo.Get().ContentShown })
	dockRevealMemo := ui.NewMemo(func() float32 { return dockLayoutMemo.Get().Reveal })
	envDockedShownMemo := ui.NewMemo(func() bool {
		return ownsEnvMemo.Get() && (envOpenMemo.Get() || (!planDockWantMemo.Get() && dockContentShownMemo.Get()))
	})
	planDockedShownMemo := ui.NewMemo(func() bool { return ownsEnvMemo.Get() && planDockWantMemo.Get() })

	bindEnvDockOwnershipSync(spec, envState, panePlan, sessionMemo, initSess, paneOwnsEnvMemo, ownsEnvMemo, envDockedShownMemo, planDockedShownMemo)
	bindDockFlagSync(spec, envState, panePlan, sessionMemo, ownsEnvMemo, envDockedShownMemo, planDockedShownMemo)
	bindMainColWidthSync(c, cp, readRawW, spec.StageSize, curDockWMemo)

	return ChatPaneDockCtx{
		EnvState:             envState,
		SessionMemo:          sessionMemo,
		ReadDockJudgeW:       readDockJudgeW,
		EnvOpenMemo:          envOpenMemo,
		CurDockWMemo:         curDockWMemo,
		DockShownMemo:        dockShownMemo,
		DockContentShownMemo: dockContentShownMemo,
		DockRevealMemo:       dockRevealMemo,
		EnvDockedShownMemo:   envDockedShownMemo,
		DockWantMemo:         dockWantMemo,
	}
}
